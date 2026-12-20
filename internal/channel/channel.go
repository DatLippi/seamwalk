// Package channel ist der eigene Kanal zwischen gekoppelten Rechnern: TLS 1.3 mit gegenseitiger Prüfung der
// Zertifikats-Fingerabdrücke gegen die Vertrauensliste.
//
// Jede Anfrage ist eine eigene Verbindung: ein Kopf (JSON-Zeile mit Art, Absender-Angaben und Länge), danach
// genau Länge Bytes Nutzdaten; die Antwort hat dieselbe Form. Wer lange rechnet, nimmt den Kontext aus
// Request.UntilHangup: er endet, wenn der Anfragende die Verbindung schließt, nicht an einer Lesefrist. Eine
// Gegenstelle, deren Fingerabdruck nicht in der Vertrauensliste steht, scheitert schon im TLS-Handschlag und bekommt
// kein einziges Anwendungs-Byte. Sitzungs-Tickets sind auf beiden Seiten aus: Bei einer Wiederaufnahme prüfte Go das
// Zertifikat nicht noch einmal, ein entkoppelter Rechner käme so durch den Handschlag.
//
// Die Vertrauensliste wird zweimal gefragt: nach dem Handschlag und noch einmal, wenn der Kopf angekommen ist. Bis
// zum Kopf gilt eine Frist, danach eine Fortschrittsfrist (BodyIdle) für jedes Lesen der Nutzdaten und jedes Stück
// der Antwort. Offene Ströme und Anfragen führt der Server je Fingerabdruck, höchstens MaxLivePerPeer zugleich;
// DropPeer schließt Ströme und jede Anfrage, deren Nutzdaten noch nicht ganz da sind, damit ein entkoppelter
// Rechner nichts weiter liefern kann. Was danach noch wirkt, prüft der Handler selbst noch einmal gegen die
// Vertrauensliste. Die erste Frage und das Führen geschehen unter derselben Sperre wie DropPeer (trackIfTrusted),
// so rutscht keine Verbindung zwischen beiden hindurch.
//
// Plätze vor dem Kopf (pending) zählen je Absender: IPv4 je Adresse, IPv6 je /64. Adressen gekoppelter Rechner
// zählen je voller Adresse und nicht zur Gesamtgrenze, so dass ein Fremder mit vielen Adressen sie nicht aussperrt.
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

// Grenzen des Kanals. BodyIdle ist die Fortschrittsfrist nach dem Kopf: so lange darf ein Lesen der Nutzdaten oder
// ein Stück der Antwort höchstens auf die Gegenstelle warten. MaxLivePerPeer ist die Zahl der Verbindungen, die ein
// gekoppelter Rechner zugleich offen halten darf (vor dem Kopf, Anfragen und Ströme zusammen).
const (
	MaxHeader      = 64 << 10
	DialTimeout    = 5 * time.Second
	BodyIdle       = 30 * time.Second
	MaxLivePerPeer = 16
)

// writeChunk ist das größte Stück einer Antwort, für das eine Fortschrittsfrist gilt.
const writeChunk = 64 << 10

// Fehler beim Führen einer Verbindung (trackIfTrusted).
var (
	errNotTrusted = errors.New("nicht mehr gekoppelt")
	errTooMany    = errors.New("zu viele offene Verbindungen von diesem Rechner")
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
	// live führt je Fingerabdruck alle Verbindungen ab dem Handschlag bis zu ihrem Ende; der Wert sagt, ob DropPeer
	// sie schließt (true, solange noch Nutzdaten fehlen, und bei Strömen). Die Zahl der Einträge ist die Grenze
	// MaxLivePerPeer.
	live     map[string]map[net.Conn]bool
	bodyIdle time.Duration // BodyIdle; Tests setzen sie vor Serve kürzer
	// Rejected wird bei jedem abgewiesenen Handschlag aufgerufen (darf nil sein).
	Rejected func(remote string, err error)
	// pending zählt Verbindungen, die noch im Handschlag oder vor dem Kopf stehen, je Absender (pendingKey). Dort ist
	// noch nicht klar, ob ein gekoppelter Rechner spricht. Die Grenze gilt je Absender, damit ein Fremder mit stummen
	// Verbindungen nur sich selbst aussperrt und nicht die gekoppelten Rechner; pendingTotal zählt nur Absender, die
	// keine Adresse eines gekoppelten Rechners sind.
	pendMu       sync.Mutex
	pending      map[string]int
	pendingTotal int
}

// MaxPendingPerHost ist die Zahl gleichzeitiger Verbindungen vor dem Kopf von einem Absender (IPv4-Adresse,
// IPv6-/64, Adresse eines gekoppelten Rechners); MaxPending die aller fremden Absender zusammen. Jede weitere wird
// sofort geschlossen.
const (
	MaxPendingPerHost = 8
	MaxPending        = 512
)

// NewServer baut einen Server; Handler werden mit Handle angemeldet.
func NewServer(id *identity.Identity, store *trust.Store) *Server {
	return &Server{id: id, store: store, handlers: map[string]Handler{}, streams: map[string]StreamHandler{}, live: map[string]map[net.Conn]bool{}, bodyIdle: BodyIdle, pending: map[string]int{}}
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
		// Keine Wiederaufnahme: Jeder Handschlag prüft den Fingerabdruck gegen die Vertrauensliste von heute.
		SessionTicketsDisabled: true,
	}
}

// clientConfig ist die TLS-Einstellung für eine Verbindung zu einem Nachbarn mit Fingerabdruck want.
func (c *Client) clientConfig(want string) *tls.Config {
	return &tls.Config{
		MinVersion:             tls.VersionTLS13,
		Certificates:           []tls.Certificate{c.id.Cert},
		InsecureSkipVerify:     true, // geprüft wird der Fingerabdruck, nicht eine Zertifizierungsstelle
		VerifyPeerCertificate:  verifyAgainst(c.store, want),
		SessionTicketsDisabled: true, // jeder Handschlag prüft den Fingerabdruck neu
	}
}

// trackIfTrusted führt c unter dem Fingerabdruck fp, wenn der Rechner noch in der Vertrauensliste steht und weniger
// als MaxLivePerPeer Verbindungen offen hat; sonst errNotTrusted oder errTooMany. Prüfen und Eintragen geschehen
// unter s.mu: Entkoppeln entfernt erst den Eintrag und ruft dann DropPeer, das dieselbe Sperre nimmt. Eine
// Verbindung ist also entweder abgewiesen oder wird von DropPeer geschlossen; eine Lücke, in der ein entkoppelter
// Rechner ungeführt wartet, gibt es nicht.
func (s *Server) trackIfTrusted(fp string, c net.Conn) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.store.ByFingerprint(fp); !ok {
		return errNotTrusted
	}
	if len(s.live[fp]) >= MaxLivePerPeer {
		return errTooMany
	}
	if s.live[fp] == nil {
		s.live[fp] = map[net.Conn]bool{}
	}
	s.live[fp][c] = true
	return nil
}

// settle sagt: die Nutzdaten von c sind ganz da. Ab hier schließt DropPeer die Verbindung nicht mehr, damit die
// Antwort (etwa auf „abmelden“, dessen Handler selbst entkoppelt) ankommt; sie zählt weiter zu MaxLivePerPeer.
func (s *Server) settle(fp string, c net.Conn) {
	s.mu.Lock()
	if _, ok := s.live[fp][c]; ok {
		s.live[fp][c] = false
	}
	s.mu.Unlock()
}

func (s *Server) untrack(fp string, c net.Conn) {
	s.mu.Lock()
	delete(s.live[fp], c)
	if len(s.live[fp]) == 0 {
		delete(s.live, fp)
	}
	s.mu.Unlock()
}

// DropPeer schließt alle wartenden Verbindungen, laufenden Ströme und Anfragen, deren Nutzdaten noch nicht ganz da
// sind, des Rechners mit Fingerabdruck fp (nach dem Entkoppeln). Anfragen mit vollständigen Nutzdaten laufen zu
// Ende; ihre Handler prüfen vor jeder Wirkung selbst, ob der Absender noch gekoppelt ist.
func (s *Server) DropPeer(fp string) {
	s.mu.Lock()
	conns := s.live[fp]
	delete(s.live, fp)
	s.mu.Unlock()
	for c, closable := range conns {
		if closable {
			c.Close()
		}
	}
}

// Serve beantwortet Verbindungen auf ln, bis ctx endet.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	cfg := s.tlsConfig()
	var backoff time.Duration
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
			if acceptCanWait(err) { // keine Deskriptoren frei: kurz warten, bis Verbindungen enden, dann weiter
				backoff = min(max(2*backoff, 5*time.Millisecond), time.Second)
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(backoff):
				}
				continue
			}
			return err
		}
		backoff = 0
		host := remoteHost(raw.RemoteAddr())
		slot, ok := s.takePending(host)
		if !ok { // zu viele offene Handschläge: nicht annehmen
			raw.Close()
			continue
		}
		go s.serveConn(ctx, tls.Server(raw, cfg), slot)
	}
}

// acceptCanWait sagt, ob ein Fehler von Accept vorübergeht: Prozess oder System haben keine Dateideskriptoren frei.
// Der Dienst endet daran nicht, sonst beendete ein Nachbar, der viele Verbindungen hält, ihn ganz.
func acceptCanWait(err error) bool {
	return errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE)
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

// pendSlot ist ein belegter Platz vor dem Kopf: unter welchem Schlüssel er zählt und ob er zur Gesamtgrenze zählt.
type pendSlot struct {
	key     string
	counted bool
}

// pendingKey ist der Schlüssel, unter dem ein fremder Absender zählt: IPv4 je Adresse, IPv6 je /64 (ein Rechner im
// LAN bekommt sein ganzes /64 und kann sich darin beliebig viele Adressen geben). Andere Angaben bleiben, wie sie sind.
func pendingKey(host string) string {
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() != nil {
		return host
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

// pairedAddr sagt, ob host die Adresse eines gekoppelten Rechners ist (trust.Peer.Addr, aus seinem Ping gelernt).
func (s *Server) pairedAddr(host string) bool {
	ip := net.ParseIP(host)
	for _, p := range s.store.List() {
		if p.Addr == host || ip != nil && ip.Equal(net.ParseIP(p.Addr)) {
			return true
		}
	}
	return false
}

// takePending reserviert einen Platz vor dem Kopf für host; false, wenn sein Schlüssel oder alle fremden Absender
// zusammen voll sind. Die Adresse eines gekoppelten Rechners zählt je voller Adresse (nicht im /64 eines Fremden im
// selben LAN) und nicht zur Gesamtgrenze.
func (s *Server) takePending(host string) (pendSlot, bool) {
	slot := pendSlot{key: pendingKey(host), counted: true}
	if s.pairedAddr(host) {
		slot = pendSlot{key: "gekoppelt " + host}
	}
	s.pendMu.Lock()
	defer s.pendMu.Unlock()
	if s.pending[slot.key] >= MaxPendingPerHost || slot.counted && s.pendingTotal >= MaxPending {
		return pendSlot{}, false
	}
	s.pending[slot.key]++
	if slot.counted {
		s.pendingTotal++
	}
	return slot, true
}

func (s *Server) freePending(slot pendSlot) {
	s.pendMu.Lock()
	defer s.pendMu.Unlock()
	if s.pending[slot.key]--; s.pending[slot.key] <= 0 {
		delete(s.pending, slot.key)
	}
	if slot.counted {
		s.pendingTotal--
	}
}

func (s *Server) serveConn(ctx context.Context, conn *tls.Conn, slot pendSlot) {
	defer conn.Close()
	var once sync.Once
	free := func() { once.Do(func() { s.freePending(slot) }) }
	defer free()
	conn.SetDeadline(time.Now().Add(DialTimeout))
	if err := conn.HandshakeContext(ctx); err != nil {
		if s.Rejected != nil {
			s.Rejected(conn.RemoteAddr().String(), err)
		}
		return
	}
	fp := identity.Fingerprint(conn.ConnectionState().PeerCertificates[0].Raw)
	if err := s.trackIfTrusted(fp, conn); err != nil { // entkoppelt seit dem Handschlag, oder zu viele offen
		if errors.Is(err, errTooMany) {
			writeHeader(conn, Header{Error: err.Error()})
		}
		return
	}
	defer s.untrack(fp, conn) // geführt bis zum Ende, damit MaxLivePerPeer alles zählt und DropPeer schließen kann
	if tc, ok := conn.NetConn().(*net.TCPConn); ok {
		tc.SetNoDelay(true)
	}
	// Die Frist gilt weiter, bis der Kopf da ist: Eine leere Verbindung auf Vorrat gibt es nicht.
	br := bufio.NewReader(conn)
	hdr, err := readHeader(br)
	if err != nil {
		return
	}
	conn.SetDeadline(time.Time{})
	free() // ab hier spricht ein gekoppelter Rechner; sein Platz vor dem Kopf ist frei
	// Noch einmal fragen: Zwischen Handschlag und Kopf kann der Rechner entkoppelt worden sein.
	peer, ok := s.store.ByFingerprint(fp)
	if !ok {
		return
	}
	s.mu.RLock()
	h := s.handlers[hdr.Kind]
	sh := s.streams[hdr.Kind]
	s.mu.RUnlock()
	if sh != nil {
		// Bestätigung, danach gehört die Verbindung dem Handler; bereits gelesene Bytes bleiben im Puffer. Der Strom
		// bleibt bis zu seinem Ende schließbar.
		if writeHeader(conn, Header{Kind: hdr.Kind}) != nil {
			return
		}
		sh(ctx, peer, hdr.Meta, &bufConn{Conn: conn, r: br})
		return
	}
	body := &payload{r: io.LimitReader(br, hdr.Length), left: hdr.Length, conn: conn, idle: s.bodyIdle,
		done: func() { s.settle(fp, conn) }}
	if hdr.Length == 0 {
		body.done()
	}
	var resp Response
	if h == nil {
		resp.Err = fmt.Errorf("unbekannte Anfrage %q", hdr.Kind)
	} else {
		host, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
		resp = h(ctx, &Request{Header: hdr, From: peer, RemoteHost: host, Body: &bodyLeft{r: body, left: hdr.Length}, rest: br, conn: conn})
	}
	if _, err := io.Copy(io.Discard, body); err != nil {
		return // Nutzdaten kamen nicht (mehr): keine Antwort
	}
	out := Header{Kind: hdr.Kind, Meta: resp.Meta, Length: int64(len(resp.Body))}
	if resp.Err != nil {
		out.Error = resp.Err.Error()
		out.Length = 0
		resp.Body = nil
	}
	head, _ := json.Marshal(out)
	if writeWithin(conn, append(head, '\n'), s.bodyIdle) == nil {
		writeWithin(conn, resp.Body, s.bodyIdle)
	}
}

// payload liest die Nutzdaten einer Anfrage mit Fortschrittsfrist: jedes Lesen darf höchstens idle warten. Ist das
// letzte Byte gelesen, ruft es done (einmal).
type payload struct {
	r    io.Reader
	left int64
	conn net.Conn
	idle time.Duration
	done func()
	once sync.Once
}

func (p *payload) Read(b []byte) (int, error) {
	if p.left <= 0 {
		p.once.Do(p.done)
		return 0, io.EOF
	}
	p.conn.SetReadDeadline(time.Now().Add(p.idle))
	n, err := p.r.Read(b)
	p.left -= int64(n)
	if p.left <= 0 {
		p.once.Do(p.done)
	}
	if err == io.EOF && p.left > 0 {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

// writeWithin schreibt b in Stücken von writeChunk; jedes Stück darf höchstens idle auf die Gegenstelle warten.
func writeWithin(c net.Conn, b []byte, idle time.Duration) error {
	for len(b) > 0 {
		k := min(len(b), writeChunk)
		c.SetWriteDeadline(time.Now().Add(idle))
		if _, err := c.Write(b[:k]); err != nil {
			return err
		}
		b = b[k:]
	}
	return nil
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
	return c.call(ctx, p, p.Addr, kind, meta, body, length, maxResp)
}

// CallAt ist Call, aber an die Adresse addr statt an die gespeicherte (Port und Fingerabdruck wie gespeichert). So
// prüft der Dienst einen Fund im Netz, bevor er ihn speichert: Nur der echte Rechner kommt durch den Handschlag.
func (c *Client) CallAt(ctx context.Context, peer trust.Peer, addr, kind string, meta map[string]string, body io.Reader, length int64, maxResp int64) (Header, []byte, error) {
	p, ok := c.store.Get(peer.Name)
	if !ok || p.Fingerprint != peer.Fingerprint {
		return Header{}, nil, fmt.Errorf("%w: %s", ErrUnknownPeer, peer.Name)
	}
	return c.call(ctx, p, addr, kind, meta, body, length, maxResp)
}

func (c *Client) call(ctx context.Context, p trust.Peer, host, kind string, meta map[string]string, body io.Reader, length int64, maxResp int64) (Header, []byte, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(p.Port))
	dctx, cancel := context.WithTimeout(ctx, DialTimeout)
	defer cancel()
	d := tls.Dialer{Config: c.clientConfig(p.Fingerprint)}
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
	dctx, cancel := context.WithTimeout(ctx, DialTimeout)
	defer cancel()
	nc, err := (&tls.Dialer{Config: c.clientConfig(p.Fingerprint)}).DialContext(dctx, "tcp", addr)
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
