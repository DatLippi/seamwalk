// Package channel ist der eigene Kanal zwischen gekoppelten Rechnern: TLS 1.3 mit gegenseitiger Prüfung der
// Zertifikats-Fingerabdrücke gegen die Vertrauensliste.
//
// Jede Anfrage ist eine eigene Verbindung: ein Kopf (JSON-Zeile mit Art, Absender-Angaben und Länge), danach
// genau Länge Bytes Nutzdaten; die Antwort hat dieselbe Form. Wer lange rechnet, nimmt den Kontext aus
// Request.UntilHangup: er endet, wenn der Anfragende die Verbindung schließt, nicht an einer Lesefrist. Eine
// Gegenstelle, deren Fingerabdruck nicht in der Vertrauensliste steht, scheitert schon im TLS-Handschlag und bekommt
// kein einziges Anwendungs-Byte.
//
// Die Vertrauensliste wird zweimal gefragt: nach dem Handschlag und noch einmal, wenn der Kopf angekommen ist. Bis
// zum Kopf gilt eine Frist. Offene Ströme und wartende Verbindungen führt der Server je Fingerabdruck; DropPeer
// schließt sie, damit ein entkoppelter Rechner nichts weiter tun kann. Die erste Frage und das Führen geschehen
// unter derselben Sperre wie DropPeer (trackIfTrusted), so rutscht keine Verbindung zwischen beiden hindurch.
package channel

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/datlippi/seamwalk/internal/identity"
	"github.com/datlippi/seamwalk/internal/trust"
	"github.com/datlippi/seamwalk/internal/ui"
)

// Grenzen des Kanals.
const (
	MaxHeader   = 64 << 10
	DialTimeout = 5 * time.Second
)

// ErrUnknownPeer heißt: Zertifikat nicht in der Vertrauensliste.
var ErrUnknownPeer = errors.New("unbekannter Rechner, nicht gekoppelt")

// Header ist der Kopf einer Anfrage oder Antwort.
type Header struct {
	Kind   string            `json:"art"`
	Meta   map[string]string `json:"meta,omitempty"`
	Length int64             `json:"laenge"`
	Error  string            `json:"fehler,omitempty"`
}

// Request ist eine eingehende Anfrage; Body liefert genau Header.Length Bytes.
type Request struct {
	Header
	From trust.Peer
	// RemoteHost ist die Absender-IP dieser Verbindung (ohne Port).
	RemoteHost string
	Body       io.Reader
	rest       io.Reader // die Verbindung hinter den Nutzdaten (für UntilHangup), nil ohne Verbindung
	conn       net.Conn  // dieselbe Verbindung, damit UntilHangup eine Lesefrist löschen kann; nil ohne Verbindung
}

// UntilHangup liefert einen Kontext, der endet, sobald der Anfragende die Verbindung schließt, mehr schickt als
// angekündigt oder ctx endet. So endet eine lange Arbeit (etwa eine Transkription) mit der Verbindung, für die sie
// läuft. Nicht gelesene Nutzdaten werden vorher verworfen; je Anfrage gibt es einen Wächter, ein zweiter Aufruf
// endet nur mit ctx oder cancel. Der Wächter liest, bis der Server die Verbindung nach der Antwort schließt.
//
// Eine Lesefrist auf der Verbindung (etwa eine Fortschrittsfrist für die Nutzdaten) gilt für den Wächter nicht:
// UntilHangup löscht sie, nachdem die Nutzdaten gelesen sind. Sonst bräche jede Arbeit, die länger rechnet als die
// Frist, ab, obwohl der Anfragende noch auf die Antwort wartet.
//
// Kamen die Nutzdaten nicht vollständig an, ist der Anfragende schon weg: Der Kontext endet sofort, und es gibt
// keinen Wächter, denn serveConn liest dann selbst noch auf der Verbindung.
func (r *Request) UntilHangup(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	rest, conn := r.rest, r.conn
	if rest == nil {
		return ctx, cancel
	}
	r.rest = nil
	io.Copy(io.Discard, r.Body)
	if b, ok := r.Body.(*bodyLeft); ok && b.left > 0 {
		cancel()
		return ctx, cancel
	}
	if conn != nil {
		conn.SetReadDeadline(time.Time{}) // eine Frist für die Nutzdaten gilt nicht für das Warten auf das Auflegen
	}
	go func() {
		var b [1]byte
		rest.Read(b[:]) // EOF, Fehler oder ein Byte zu viel: der Anfragende wartet nicht mehr auf diese Antwort
		cancel()
	}()
	return ctx, cancel
}

// bodyLeft zählt, wie viele Bytes der Nutzdaten noch fehlen (für UntilHangup).
type bodyLeft struct {
	r    io.Reader
	left int64
}

func (b *bodyLeft) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.left -= int64(n)
	return n, err
}

// Response ist die Antwort eines Handlers.
type Response struct {
	Meta map[string]string
	Body []byte
	Err  error
}

// Handler beantwortet Anfragen einer Art.
type Handler func(ctx context.Context, r *Request) Response

// StreamHandler bedient eine dauerhafte, beidseitige Verbindung (zum Beispiel Mausereignisse). Nach der Rückkehr
// wird die Verbindung geschlossen. conn liest und schreibt Bytes ab dem Ende des Kopfes.
type StreamHandler func(ctx context.Context, from trust.Peer, meta map[string]string, conn net.Conn)

// Server nimmt Anfragen gekoppelter Rechner an.
type Server struct {
	id       *identity.Identity
	store    *trust.Store
	mu       sync.RWMutex
	handlers map[string]Handler
	streams  map[string]StreamHandler
	live     map[string]map[net.Conn]struct{} // wartende Verbindungen und laufende Ströme je Fingerabdruck
	// Rejected wird bei jedem abgewiesenen Handschlag aufgerufen (darf nil sein).
	Rejected func(remote string, err error)
	// pending zählt Verbindungen, die noch im Handschlag oder vor dem Kopf stehen, je Absender-Adresse. Dort ist noch
	// nicht klar, ob ein gekoppelter Rechner spricht. Die Grenze gilt je Adresse, damit ein Fremder mit stummen
	// Verbindungen nur sich selbst aussperrt und nicht die gekoppelten Rechner.
	pendMu       sync.Mutex
	pending      map[string]int
	pendingTotal int
}

// MaxPendingPerHost ist die Zahl gleichzeitiger Verbindungen vor dem Kopf von einer Adresse; MaxPending die aller
// Adressen zusammen. Jede weitere wird sofort geschlossen.
const (
	MaxPendingPerHost = 8
	MaxPending        = 512
)

// NewServer baut einen Server; Handler werden mit Handle angemeldet.
func NewServer(id *identity.Identity, store *trust.Store) *Server {
	return &Server{id: id, store: store, handlers: map[string]Handler{}, streams: map[string]StreamHandler{}, live: map[string]map[net.Conn]struct{}{}, pending: map[string]int{}}
}

// Handle meldet einen Handler für eine Art an.
func (s *Server) Handle(kind string, h Handler) {
	s.mu.Lock()
	s.handlers[kind] = h
	s.mu.Unlock()
}

// HandleStream meldet einen Strom-Handler für eine Art an.
func (s *Server) HandleStream(kind string, h StreamHandler) {
	s.mu.Lock()
	s.streams[kind] = h
	s.mu.Unlock()
}

func verifyAgainst(store *trust.Store, want string) func([][]byte, [][]*x509.Certificate) error {
	return func(raw [][]byte, _ [][]*x509.Certificate) error {
		if len(raw) == 0 {
			return ErrUnknownPeer
		}
		fp := identity.Fingerprint(raw[0])
		if want != "" {
			if fp != want {
				return fmt.Errorf("%w: Fingerabdruck passt nicht", ErrUnknownPeer)
			}
			return nil
		}
		if _, ok := store.ByFingerprint(fp); !ok {
			return ErrUnknownPeer
		}
		return nil
	}
}

func (s *Server) tlsConfig() *tls.Config {
	return &tls.Config{
		MinVersion:            tls.VersionTLS13,
		Certificates:          []tls.Certificate{s.id.Cert},
		ClientAuth:            tls.RequireAnyClientCert,
		VerifyPeerCertificate: verifyAgainst(s.store, ""),
	}
}

// trackIfTrusted führt c unter dem Fingerabdruck fp, wenn der Rechner noch in der Vertrauensliste steht, und meldet,
// ob das geschah. Prüfen und Eintragen geschehen unter s.mu: Entkoppeln entfernt erst den Eintrag und ruft dann
// DropPeer, das dieselbe Sperre nimmt. Eine Verbindung ist also entweder abgewiesen oder wird von DropPeer
// geschlossen; eine Lücke, in der ein entkoppelter Rechner ungeführt wartet, gibt es nicht.
func (s *Server) trackIfTrusted(fp string, c net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.store.ByFingerprint(fp); !ok {
		return false
	}
	if s.live[fp] == nil {
		s.live[fp] = map[net.Conn]struct{}{}
	}
	s.live[fp][c] = struct{}{}
	return true
}

func (s *Server) untrack(fp string, c net.Conn) {
	s.mu.Lock()
	delete(s.live[fp], c)
	if len(s.live[fp]) == 0 {
		delete(s.live, fp)
	}
	s.mu.Unlock()
}

// DropPeer schließt alle wartenden Verbindungen und laufenden Ströme des Rechners mit Fingerabdruck fp (nach dem
// Entkoppeln). Anfragen, die schon beantwortet werden, laufen zu Ende.
func (s *Server) DropPeer(fp string) {
	s.mu.Lock()
	conns := s.live[fp]
	delete(s.live, fp)
	s.mu.Unlock()
	for c := range conns {
		c.Close()
	}
}

// Serve beantwortet Verbindungen auf ln, bis ctx endet.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	cfg := s.tlsConfig()
	for {
		raw, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return err
		}
		host := remoteHost(raw.RemoteAddr())
		if !s.takePending(host) { // zu viele offene Handschläge: nicht annehmen
			raw.Close()
			continue
		}
		go s.serveConn(ctx, tls.Server(raw, cfg), host)
	}
}

func remoteHost(a net.Addr) string {
	if ta, ok := a.(*net.TCPAddr); ok {
		return ta.IP.String()
	}
	h, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return a.String()
	}
	return h
}

// takePending reserviert einen Platz vor dem Kopf für host; false, wenn host oder alle zusammen voll sind.
func (s *Server) takePending(host string) bool {
	s.pendMu.Lock()
	defer s.pendMu.Unlock()
	if s.pending[host] >= MaxPendingPerHost || s.pendingTotal >= MaxPending {
		return false
	}
	s.pending[host]++
	s.pendingTotal++
	return true
}

func (s *Server) freePending(host string) {
	s.pendMu.Lock()
	defer s.pendMu.Unlock()
	if s.pending[host]--; s.pending[host] <= 0 {
		delete(s.pending, host)
	}
	s.pendingTotal--
}

func (s *Server) serveConn(ctx context.Context, conn *tls.Conn, host string) {
	defer conn.Close()
	var once sync.Once
	free := func() { once.Do(func() { s.freePending(host) }) }
	defer free()
	conn.SetDeadline(time.Now().Add(DialTimeout))
	if err := conn.HandshakeContext(ctx); err != nil {
		if s.Rejected != nil {
			s.Rejected(conn.RemoteAddr().String(), err)
		}
		return
	}
	fp := identity.Fingerprint(conn.ConnectionState().PeerCertificates[0].Raw)
	if !s.trackIfTrusted(fp, conn) { // Vertrauensliste hat sich seit dem Handschlag geändert
		return
	}
	if tc, ok := conn.NetConn().(*net.TCPConn); ok {
		tc.SetNoDelay(true)
	}
	// Die Frist gilt weiter, bis der Kopf da ist: Eine leere Verbindung auf Vorrat gibt es nicht.
	br := bufio.NewReader(conn)
	hdr, err := readHeader(br)
	if err != nil {
		s.untrack(fp, conn)
		return
	}
	conn.SetDeadline(time.Time{})
	free() // ab hier spricht ein gekoppelter Rechner; sein Platz vor dem Kopf ist frei
	// Noch einmal fragen: Zwischen Handschlag und Kopf kann der Rechner entkoppelt worden sein.
	peer, ok := s.store.ByFingerprint(fp)
	if !ok {
		s.untrack(fp, conn)
		return
	}
	s.mu.RLock()
	h := s.handlers[hdr.Kind]
	sh := s.streams[hdr.Kind]
	s.mu.RUnlock()
	if sh != nil {
		// Bestätigung, danach gehört die Verbindung dem Handler; bereits gelesene Bytes bleiben im Puffer.
		defer s.untrack(fp, conn) // der Strom bleibt geführt, damit DropPeer ihn schließen kann
		if writeHeader(conn, Header{Kind: hdr.Kind}) != nil {
			return
		}
		sh(ctx, peer, hdr.Meta, &bufConn{Conn: conn, r: br})
		return
	}
	s.untrack(fp, conn)
	body := io.LimitReader(br, hdr.Length)
	var resp Response
	if h == nil {
		resp.Err = fmt.Errorf("unbekannte Anfrage %q", hdr.Kind)
	} else {
		host, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
		resp = h(ctx, &Request{Header: hdr, From: peer, RemoteHost: host, Body: &bodyLeft{r: body, left: hdr.Length}, rest: br, conn: conn})
	}
	io.Copy(io.Discard, body)
	out := Header{Kind: hdr.Kind, Meta: resp.Meta, Length: int64(len(resp.Body))}
	if resp.Err != nil {
		out.Error = resp.Err.Error()
		out.Length = 0
		resp.Body = nil
	}
	writeHeader(conn, out)
	conn.Write(resp.Body)
}

// bufConn liest über den Puffer, der schon Bytes nach dem Kopf enthalten kann.
type bufConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufConn) Read(p []byte) (int, error) { return b.r.Read(p) }

// Client schickt Anfragen an gekoppelte Rechner.
type Client struct {
	id    *identity.Identity
	store *trust.Store
}

// NewClient baut einen Client.
func NewClient(id *identity.Identity, store *trust.Store) *Client {
	return &Client{id: id, store: store}
}

// Call schickt eine Anfrage an peer und liefert Kopf und Nutzdaten der Antwort. body darf nil sein; length muss
// dann 0 sein. Antworten über maxResp Bytes werden abgewiesen.
func (c *Client) Call(ctx context.Context, peer trust.Peer, kind string, meta map[string]string, body io.Reader, length int64, maxResp int64) (Header, []byte, error) {
	p, ok := c.store.Get(peer.Name)
	if !ok || p.Fingerprint != peer.Fingerprint {
		return Header{}, nil, fmt.Errorf("%w: %s", ErrUnknownPeer, peer.Name)
	}
	addr := net.JoinHostPort(p.Addr, strconv.Itoa(p.Port))
	cfg := &tls.Config{
		MinVersion:            tls.VersionTLS13,
		Certificates:          []tls.Certificate{c.id.Cert},
		InsecureSkipVerify:    true, // geprüft wird der Fingerabdruck, nicht eine Zertifizierungsstelle
		VerifyPeerCertificate: verifyAgainst(c.store, p.Fingerprint),
	}
	dctx, cancel := context.WithTimeout(ctx, DialTimeout)
	defer cancel()
	d := tls.Dialer{Config: cfg}
	nc, err := d.DialContext(dctx, "tcp", addr)
	if err != nil {
		return Header{}, nil, fmt.Errorf("%s (%s) nicht erreichbar: %s", p.Name, addr, dialReason(err))
	}
	conn := nc.(*tls.Conn)
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	if err := writeHeader(conn, Header{Kind: kind, Meta: meta, Length: length}); err != nil {
		return Header{}, nil, err
	}
	if body != nil && length > 0 {
		if n, err := io.CopyN(conn, body, length); err != nil {
			return Header{}, nil, fmt.Errorf("senden nach %d von %d Bytes abgebrochen: %w", n, length, err)
		}
	}
	br := bufio.NewReader(conn)
	hdr, err := readHeader(br)
	if err != nil {
		return Header{}, nil, fmt.Errorf("keine Antwort von %s: %s", p.Name, dialReason(err))
	}
	if hdr.Error != "" {
		return hdr, nil, &RemoteError{Peer: p.Name, Msg: hdr.Error}
	}
	if hdr.Length > maxResp {
		return hdr, nil, fmt.Errorf("Antwort von %s zu groß (%d Bytes)", p.Name, hdr.Length)
	}
	data := make([]byte, hdr.Length)
	if _, err := io.ReadFull(br, data); err != nil {
		return hdr, nil, err
	}
	return hdr, data, nil
}

// Stream öffnet eine dauerhafte Verbindung zu peer, wartet auf die Bestätigung und gibt sie zurück. Der Aufrufer
// schließt sie. ctx gilt nur für den Aufbau.
func (c *Client) Stream(ctx context.Context, peer trust.Peer, kind string, meta map[string]string) (net.Conn, error) {
	p, ok := c.store.Get(peer.Name)
	if !ok || p.Fingerprint != peer.Fingerprint {
		return nil, fmt.Errorf("%w: %s", ErrUnknownPeer, peer.Name)
	}
	addr := net.JoinHostPort(p.Addr, strconv.Itoa(p.Port))
	cfg := &tls.Config{
		MinVersion:            tls.VersionTLS13,
		Certificates:          []tls.Certificate{c.id.Cert},
		InsecureSkipVerify:    true,
		VerifyPeerCertificate: verifyAgainst(c.store, p.Fingerprint),
	}
	dctx, cancel := context.WithTimeout(ctx, DialTimeout)
	defer cancel()
	nc, err := (&tls.Dialer{Config: cfg}).DialContext(dctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("%s (%s) nicht erreichbar: %s", p.Name, addr, dialReason(err))
	}
	conn := nc.(*tls.Conn)
	if tc, ok := conn.NetConn().(*net.TCPConn); ok {
		tc.SetNoDelay(true) // kleine Ereignisse sofort senden, nicht sammeln
	}
	conn.SetDeadline(time.Now().Add(DialTimeout))
	if err := writeHeader(conn, Header{Kind: kind, Meta: meta}); err != nil {
		conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	hdr, err := readHeader(br)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("keine Antwort von %s: %s", p.Name, dialReason(err))
	}
	if hdr.Error != "" {
		conn.Close()
		return nil, &RemoteError{Peer: p.Name, Msg: hdr.Error}
	}
	conn.SetDeadline(time.Time{})
	return &bufConn{Conn: conn, r: br}, nil
}

func writeHeader(w io.Writer, h Header) error {
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

func readHeader(br *bufio.Reader) (Header, error) {
	var line []byte
	for {
		chunk, isPrefix, err := br.ReadLine()
		if err != nil {
			return Header{}, err
		}
		line = append(line, chunk...)
		if len(line) > MaxHeader {
			return Header{}, errors.New("Kopf zu groß")
		}
		if !isPrefix {
			break
		}
	}
	var h Header
	if err := json.Unmarshal(line, &h); err != nil {
		return Header{}, err
	}
	if h.Length < 0 {
		return Header{}, errors.New("negative Länge")
	}
	return h, nil
}

// dialReason macht aus einem Verbindungsfehler einen deutschen Satz.
func dialReason(err error) string {
	var ne net.Error
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return "dort läuft der seamwalk-Dienst nicht"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return "keine Antwort (Rechner aus oder Firewall?)"
	case strings.Contains(err.Error(), "bad certificate"), strings.Contains(err.Error(), "certificate required"):
		return "dort ist dieser Rechner nicht (mehr) gekoppelt – neu koppeln (der Rechner, der vergessen hat, tritt mit `seamwalk koppeln ADRESSE` bei)"
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return "Rechner nicht im Netz"
	}
	return err.Error()
}

// RemoteError ist eine Antwort, in der der Nachbar die Anfrage abgelehnt hat (er war erreichbar und hat geantwortet).
type RemoteError struct {
	Peer, Msg string
}

func (e *RemoteError) Error() string { return e.Peer + ": " + ui.Clean(e.Msg) }
