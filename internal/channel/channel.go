// Package channel is the own channel between paired machines: TLS 1.3 with mutual checking of the certificate
// fingerprints against the trust list.
//
// Every request is a connection of its own: a header (JSON line with kind, sender details and length), then exactly
// length bytes of payload; the answer has the same form. Whoever computes for long takes the context from
// Request.UntilHangup: it ends when the requester closes the connection, not at a read deadline. A peer whose
// fingerprint is not in the trust list fails already in the TLS handshake and gets not a single application byte.
// Session tickets are off on both sides: on a resumption Go did not check the certificate again, so an unpaired
// machine would get through the handshake.
//
// The trust list is asked twice: after the handshake and once more when the header has arrived. Up to the header a
// deadline applies, after it a progress deadline (BodyIdle) for every read of the payload and every chunk of the
// answer. The server tracks open streams and requests per fingerprint, at most MaxLivePerPeer at once; DropPeer
// closes streams and every request whose payload has not fully arrived, so an unpaired machine cannot deliver
// anything more. Whatever still takes effect after that, the handler checks against the trust list once more itself.
// The first question and the tracking happen under the same lock as DropPeer (trackIfTrusted), so no connection
// slips through between the two.
//
// Places before the header (pending) count per sender: IPv4 per address, IPv6 per /64. Addresses of paired machines
// count per full address and not toward the total limit, so a stranger with many addresses does not lock them out.
//
// seamwalk 0.6.0 and older name the header fields in German. A 0.7 client recognizes their answer (no kind, no
// error) and names the cause with OldPeerError instead of taking it for an empty success.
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

// Limits of the channel. BodyIdle is the progress deadline after the header: at most this long may a read of the
// payload or a chunk of the answer wait for the peer. MaxLivePerPeer is the number of connections a paired machine
// may hold open at once (before the header, requests and streams together).
const (
	MaxHeader      = 64 << 10
	DialTimeout    = 5 * time.Second
	BodyIdle       = 30 * time.Second
	MaxLivePerPeer = 16
)

// writeChunk is the largest chunk of an answer that one progress deadline covers.
const writeChunk = 64 << 10

// Errors when tracking a connection (trackIfTrusted).
var (
	errNotTrusted = errors.New("no longer paired")
	errTooMany    = errors.New("too many open connections from this machine")
)

// ErrUnknownPeer means: certificate not in the trust list.
var ErrUnknownPeer = errors.New("unknown machine, not paired")

// OldPeerError means: the peer answered with the header of seamwalk 0.6.0 or older (German field names), so it does
// not understand this version's requests.
type OldPeerError struct {
	Peer string
}

func (e *OldPeerError) Error() string {
	return e.Peer + " runs seamwalk 0.6 or older – update seamwalk on both machines"
}

// Header is the header of a request or answer.
type Header struct {
	Kind   string            `json:"kind"`
	Meta   map[string]string `json:"meta,omitempty"`
	Length int64             `json:"length"`
	Error  string            `json:"error,omitempty"`
	// oldKind is the request kind of a seamwalk 0.6.0 (or older) header, which names its fields differently.
	oldKind string
}

// header0_6 holds the field names of seamwalk 0.6.0 and older, only to recognize such a peer.
type header0_6 struct {
	Kind  string `json:"art"`    // german-ok: field name of seamwalk 0.6.0
	Error string `json:"fehler"` // german-ok: field name of seamwalk 0.6.0
}

// writeHeader0_6 answers a 0.6.0 peer with an error it can read.
func writeHeader0_6(w io.Writer, kind, msg string) error {
	b, err := json.Marshal(header0_6{Kind: kind, Error: msg})
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

// Request is an incoming request; Body delivers exactly Header.Length bytes.
type Request struct {
	Header
	From trust.Peer
	// RemoteHost is the sender IP of this connection (without port).
	RemoteHost string
	Body       io.Reader
	rest       io.Reader // the connection behind the payload (for UntilHangup), nil without a connection
	conn       net.Conn  // the same connection, so UntilHangup can clear a read deadline; nil without a connection
}

// UntilHangup returns a context that ends as soon as the requester closes the connection, sends more than announced
// or ctx ends. So a long piece of work (a transcription, for example) ends with the connection it runs for. Unread
// payload is discarded first; there is one watcher per request, a second call ends only with ctx or cancel. The
// watcher reads until the server closes the connection after the answer.
//
// A read deadline on the connection (a progress deadline for the payload, for example) does not apply to the
// watcher: UntilHangup clears it after the payload is read. Otherwise every piece of work that computes longer than
// the deadline would break off, although the requester is still waiting for the answer.
//
// If the payload did not arrive in full, the requester is already gone: the context ends at once, and there is no
// watcher, because serveConn then still reads on the connection itself.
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
		conn.SetReadDeadline(time.Time{}) // a deadline for the payload does not apply to waiting for the hangup
	}
	go func() {
		var b [1]byte
		rest.Read(b[:]) // EOF, error or one byte too many: the requester no longer waits for this answer
		cancel()
	}()
	return ctx, cancel
}

// bodyLeft counts how many bytes of the payload are still missing (for UntilHangup).
type bodyLeft struct {
	r    io.Reader
	left int64
}

func (b *bodyLeft) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.left -= int64(n)
	return n, err
}

// Response is the answer of a handler.
type Response struct {
	Meta map[string]string
	Body []byte
	Err  error
}

// Handler answers requests of one kind.
type Handler func(ctx context.Context, r *Request) Response

// StreamHandler serves a lasting connection in both directions (mouse events, for example). After it returns, the
// connection is closed. conn reads and writes bytes from the end of the header on.
type StreamHandler func(ctx context.Context, from trust.Peer, meta map[string]string, conn net.Conn)

// Server takes requests from paired machines.
type Server struct {
	id       *identity.Identity
	store    *trust.Store
	mu       sync.RWMutex
	handlers map[string]Handler
	streams  map[string]StreamHandler
	// live tracks per fingerprint every connection from the handshake to its end; the value says whether DropPeer
	// closes it (true while payload is still missing, and for streams). The number of entries is the limit
	// MaxLivePerPeer.
	live     map[string]map[net.Conn]bool
	bodyIdle time.Duration // BodyIdle; tests set it shorter before Serve
	// Rejected is called on every refused handshake (may be nil).
	Rejected func(remote string, err error)
	// pending counts connections still in the handshake or before the header, per sender (pendingKey). There it is
	// not yet clear whether a paired machine is speaking. The limit applies per sender, so a stranger with silent
	// connections only locks out itself and not the paired machines; pendingTotal counts only senders that are not
	// the address of a paired machine.
	pendMu       sync.Mutex
	pending      map[string]int
	pendingTotal int
}

// MaxPendingPerHost is the number of simultaneous connections before the header from one sender (IPv4 address,
// IPv6 /64, address of a paired machine); MaxPending that of all foreign senders together. Every further one is
// closed at once.
const (
	MaxPendingPerHost = 8
	MaxPending        = 512
)

// NewServer builds a server; handlers are registered with Handle.
func NewServer(id *identity.Identity, store *trust.Store) *Server {
	return &Server{id: id, store: store, handlers: map[string]Handler{}, streams: map[string]StreamHandler{}, live: map[string]map[net.Conn]bool{}, bodyIdle: BodyIdle, pending: map[string]int{}}
}

// Handle registers a handler for one kind.
func (s *Server) Handle(kind string, h Handler) {
	s.mu.Lock()
	s.handlers[kind] = h
	s.mu.Unlock()
}

// HandleStream registers a stream handler for one kind.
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
				return fmt.Errorf("%w: fingerprint does not match", ErrUnknownPeer)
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
		// No resumption: every handshake checks the fingerprint against today's trust list.
		SessionTicketsDisabled: true,
	}
}

// clientConfig is the TLS setting for a connection to a neighbor with fingerprint want.
func (c *Client) clientConfig(want string) *tls.Config {
	return &tls.Config{
		MinVersion:             tls.VersionTLS13,
		Certificates:           []tls.Certificate{c.id.Cert},
		InsecureSkipVerify:     true, // what is checked is the fingerprint, not a certificate authority
		VerifyPeerCertificate:  verifyAgainst(c.store, want),
		SessionTicketsDisabled: true, // every handshake checks the fingerprint anew
	}
}

// trackIfTrusted tracks c under the fingerprint fp if the machine is still in the trust list and has fewer than
// MaxLivePerPeer connections open; otherwise errNotTrusted or errTooMany. Checking and entering happen under s.mu:
// unpairing first removes the entry and then calls DropPeer, which takes the same lock. So a connection is either
// refused or closed by DropPeer; there is no gap in which an unpaired machine waits untracked.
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

// settle says: the payload of c has fully arrived. From here on DropPeer no longer closes the connection, so the
// answer (to "farewell", for example, whose handler unpairs itself) arrives; it still counts toward MaxLivePerPeer.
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

// DropPeer closes all waiting connections, running streams and requests whose payload has not fully arrived, of the
// machine with fingerprint fp (after unpairing). Requests with complete payload run to the end; their handlers check
// themselves before every effect whether the sender is still paired.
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

// Serve answers connections on ln until ctx ends.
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
			if acceptCanWait(err) { // no descriptors free: wait briefly until connections end, then go on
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
		if !ok { // too many open handshakes: do not accept
			raw.Close()
			continue
		}
		go s.serveConn(ctx, tls.Server(raw, cfg), slot)
	}
}

// acceptCanWait says whether an error from Accept passes: the process or the system has no file descriptors free.
// The service does not end on it, otherwise a neighbor that holds many connections would end it entirely.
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

// pendSlot is a taken place before the header: the key it counts under and whether it counts toward the total limit.
type pendSlot struct {
	key     string
	counted bool
}

// pendingKey is the key a foreign sender counts under: IPv4 per address, IPv6 per /64 (a machine in the LAN gets
// its whole /64 and can give itself any number of addresses in it). Other values stay as they are.
func pendingKey(host string) string {
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() != nil {
		return host
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

// pairedAddr says whether host is the address of a paired machine (trust.Peer.Addr, learned from its ping).
func (s *Server) pairedAddr(host string) bool {
	ip := net.ParseIP(host)
	for _, p := range s.store.List() {
		if p.Addr == host || ip != nil && ip.Equal(net.ParseIP(p.Addr)) {
			return true
		}
	}
	return false
}

// takePending reserves a place before the header for host; false if its key or all foreign senders together are
// full. The address of a paired machine counts per full address (not in the /64 of a stranger in the same LAN) and
// not toward the total limit.
func (s *Server) takePending(host string) (pendSlot, bool) {
	slot := pendSlot{key: pendingKey(host), counted: true}
	if s.pairedAddr(host) {
		slot = pendSlot{key: "paired " + host}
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
	if err := s.trackIfTrusted(fp, conn); err != nil { // unpaired since the handshake, or too many open
		if errors.Is(err, errTooMany) {
			writeHeader(conn, Header{Error: err.Error()})
		}
		return
	}
	defer s.untrack(fp, conn) // tracked to the end, so MaxLivePerPeer counts everything and DropPeer can close it
	if tc, ok := conn.NetConn().(*net.TCPConn); ok {
		tc.SetNoDelay(true)
	}
	// The deadline keeps applying until the header is there: there is no empty connection held in reserve.
	br := bufio.NewReader(conn)
	hdr, err := readHeader(br)
	if err != nil {
		return
	}
	if hdr.oldKind != "" {
		// A machine with seamwalk 0.6.0 or older: answer in its header format, so it shows why nothing works.
		writeHeader0_6(conn, hdr.oldKind, "the other machine runs seamwalk 0.7 or newer – update seamwalk on this machine too")
		return
	}
	conn.SetDeadline(time.Time{})
	free() // from here on a paired machine is speaking; its place before the header is free
	// Ask once more: between handshake and header the machine may have been unpaired.
	peer, ok := s.store.ByFingerprint(fp)
	if !ok {
		return
	}
	s.mu.RLock()
	h := s.handlers[hdr.Kind]
	sh := s.streams[hdr.Kind]
	s.mu.RUnlock()
	if sh != nil {
		// Confirmation, after that the connection belongs to the handler; bytes already read stay in the buffer. The
		// stream stays closable until its end.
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
		resp.Err = fmt.Errorf("unknown request %q", hdr.Kind)
	} else {
		host, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
		resp = h(ctx, &Request{Header: hdr, From: peer, RemoteHost: host, Body: &bodyLeft{r: body, left: hdr.Length}, rest: br, conn: conn})
	}
	if _, err := io.Copy(io.Discard, body); err != nil {
		return // payload did not arrive (any more): no answer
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

// payload reads the payload of a request with a progress deadline: every read may wait at most idle. Once the last
// byte is read, it calls done (once).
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

// writeWithin writes b in chunks of writeChunk; every chunk may wait at most idle for the peer.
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

// bufConn reads through the buffer, which may already hold bytes after the header.
type bufConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufConn) Read(p []byte) (int, error) { return b.r.Read(p) }

// Client sends requests to paired machines.
type Client struct {
	id    *identity.Identity
	store *trust.Store
}

// NewClient builds a client.
func NewClient(id *identity.Identity, store *trust.Store) *Client {
	return &Client{id: id, store: store}
}

// Call sends a request to peer and returns header and payload of the answer. body may be nil; length must then be
// 0. Answers above maxResp bytes are refused.
func (c *Client) Call(ctx context.Context, peer trust.Peer, kind string, meta map[string]string, body io.Reader, length int64, maxResp int64) (Header, []byte, error) {
	p, ok := c.store.Get(peer.Name)
	if !ok || p.Fingerprint != peer.Fingerprint {
		return Header{}, nil, fmt.Errorf("%w: %s", ErrUnknownPeer, peer.Name)
	}
	return c.call(ctx, p, p.Addr, kind, meta, body, length, maxResp)
}

// CallAt is Call, but to the address addr instead of the stored one (port and fingerprint as stored). So the
// service checks a find in the network before it stores it: only the real machine gets through the handshake.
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
		return Header{}, nil, fmt.Errorf("cannot reach %s (%s): %s", p.Name, addr, dialReason(err))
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
			return Header{}, nil, fmt.Errorf("sending stopped after %d of %d bytes: %w", n, length, err)
		}
	}
	br := bufio.NewReader(conn)
	hdr, err := readHeader(br)
	if err != nil {
		return Header{}, nil, fmt.Errorf("no answer from %s: %s", p.Name, dialReason(err))
	}
	if hdr.Error != "" {
		return hdr, nil, &RemoteError{Peer: p.Name, Msg: hdr.Error}
	}
	if hdr.Kind == "" { // every answer of this version names its kind; 0.6.0 and older call the field differently
		return hdr, nil, &OldPeerError{Peer: p.Name}
	}
	if hdr.Length > maxResp {
		return hdr, nil, fmt.Errorf("answer from %s too large (%d bytes)", p.Name, hdr.Length)
	}
	data := make([]byte, hdr.Length)
	if _, err := io.ReadFull(br, data); err != nil {
		return hdr, nil, err
	}
	return hdr, data, nil
}

// Stream opens a lasting connection to peer, waits for the confirmation and returns it. The caller closes it. ctx
// applies only to setting it up.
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
		return nil, fmt.Errorf("cannot reach %s (%s): %s", p.Name, addr, dialReason(err))
	}
	conn := nc.(*tls.Conn)
	if tc, ok := conn.NetConn().(*net.TCPConn); ok {
		tc.SetNoDelay(true) // send small events at once, do not collect them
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
		return nil, fmt.Errorf("no answer from %s: %s", p.Name, dialReason(err))
	}
	if hdr.Error != "" {
		conn.Close()
		return nil, &RemoteError{Peer: p.Name, Msg: hdr.Error}
	}
	if hdr.Kind == "" {
		conn.Close()
		return nil, &OldPeerError{Peer: p.Name}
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
			return Header{}, errors.New("header too large")
		}
		if !isPrefix {
			break
		}
	}
	var h Header
	if err := json.Unmarshal(line, &h); err != nil {
		return Header{}, err
	}
	if h.Kind == "" {
		var o header0_6
		if json.Unmarshal(line, &o) == nil {
			h.oldKind = o.Kind
		}
	}
	if h.Length < 0 {
		return Header{}, errors.New("negative length")
	}
	return h, nil
}

// dialReason turns a connection error into a plain sentence.
func dialReason(err error) string {
	var ne net.Error
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return "the seamwalk service is not running there"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return "no answer (machine off or firewall?)"
	case strings.Contains(err.Error(), "bad certificate"), strings.Contains(err.Error(), "certificate required"):
		return "this machine is not paired there (any more) – pair again (the machine that forgot joins with `seamwalk pair ADDRESS`)"
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return "machine not on the network"
	}
	return err.Error()
}

// RemoteError is an answer in which the neighbor refused the request (it was reachable and answered).
type RemoteError struct {
	Peer, Msg string
}

func (e *RemoteError) Error() string { return e.Peer + ": " + ui.Clean(e.Msg) }
