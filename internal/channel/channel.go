// Package channel ist der eigene Kanal zwischen gekoppelten Rechnern: TLS 1.3 mit gegenseitiger Prüfung der
// Zertifikats-Fingerabdrücke gegen die Vertrauensliste.
//
// Jede Anfrage ist eine eigene Verbindung: ein Kopf (JSON-Zeile mit Art, Absender-Angaben und Länge), danach
// genau Länge Bytes Nutzdaten; die Antwort hat dieselbe Form. Eine Gegenstelle, deren Fingerabdruck nicht in der
// Vertrauensliste steht, scheitert schon im TLS-Handschlag und bekommt kein einziges Anwendungs-Byte.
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

	"github.com/lippistudio/seamwalk/internal/identity"
	"github.com/lippistudio/seamwalk/internal/trust"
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
	// Rejected wird bei jedem abgewiesenen Handschlag aufgerufen (darf nil sein).
	Rejected func(remote string, err error)
}

// NewServer baut einen Server; Handler werden mit Handle angemeldet.
func NewServer(id *identity.Identity, store *trust.Store) *Server {
	return &Server{id: id, store: store, handlers: map[string]Handler{}, streams: map[string]StreamHandler{}}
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
		go s.serveConn(ctx, tls.Server(raw, cfg))
	}
}

func (s *Server) serveConn(ctx context.Context, conn *tls.Conn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(DialTimeout))
	if err := conn.HandshakeContext(ctx); err != nil {
		if s.Rejected != nil {
			s.Rejected(conn.RemoteAddr().String(), err)
		}
		return
	}
	peer, ok := s.store.ByFingerprint(identity.Fingerprint(conn.ConnectionState().PeerCertificates[0].Raw))
	if !ok { // Vertrauensliste hat sich seit dem Handschlag geändert
		return
	}
	conn.SetDeadline(time.Time{})
	if tc, ok := conn.NetConn().(*net.TCPConn); ok {
		tc.SetNoDelay(true)
	}
	br := bufio.NewReader(conn)
	hdr, err := readHeader(br)
	if err != nil {
		return
	}
	s.mu.RLock()
	h := s.handlers[hdr.Kind]
	sh := s.streams[hdr.Kind]
	s.mu.RUnlock()
	if sh != nil {
		// Bestätigung, danach gehört die Verbindung dem Handler; bereits gelesene Bytes bleiben im Puffer.
		if writeHeader(conn, Header{Kind: hdr.Kind}) != nil {
			return
		}
		sh(ctx, peer, hdr.Meta, &bufConn{Conn: conn, r: br})
		return
	}
	body := io.LimitReader(br, hdr.Length)
	var resp Response
	if h == nil {
		resp.Err = fmt.Errorf("unbekannte Anfrage %q", hdr.Kind)
	} else {
		host, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
		resp = h(ctx, &Request{Header: hdr, From: peer, RemoteHost: host, Body: body})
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
		return hdr, nil, fmt.Errorf("%s: %s", p.Name, hdr.Error)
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
		return nil, fmt.Errorf("%s: %s", p.Name, hdr.Error)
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
