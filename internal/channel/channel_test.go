package channel

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/identity"
	"github.com/datlippi/seamwalk/internal/trust"
)

func newID(t *testing.T, name string) *identity.Identity {
	t.Helper()
	id, err := identity.LoadOrCreate(t.TempDir(), name)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// fixture: server A with an echo handler; returns the port and the counters of handler calls.
func startServer(t *testing.T, id *identity.Identity, store *trust.Store) (int, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var calls, rejected atomic.Int32
	srv := NewServer(id, store)
	srv.Rejected = func(string, error) { rejected.Add(1) }
	srv.Handle("echo", func(ctx context.Context, r *Request) Response {
		calls.Add(1)
		b, _ := io.ReadAll(r.Body)
		return Response{Body: append([]byte(r.From.Name+":"), b...)}
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go srv.Serve(ctx, ln)
	return ln.Addr().(*net.TCPAddr).Port, &calls, &rejected
}

// shortIdle sets the progress deadline after the header short for tests (before Serve).
func shortIdle(s *Server, d time.Duration) { s.bodyIdle = d }

// tryPending takes a place before the header and says whether that worked.
func tryPending(s *Server, host string) bool {
	_, ok := s.takePending(host)
	return ok
}

func peer(name string, id *identity.Identity, port int) trust.Peer {
	return trust.Peer{Name: name, Fingerprint: id.Fingerprint, Addr: "127.0.0.1", Port: port}
}

func TestPairedPeersTalk(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA, storeB := trust.Memory(), trust.Memory()
	port, calls, _ := startServer(t, a, storeA)
	storeA.Add(peer("machine-b", b, 0))
	storeB.Add(peer("machine-a", a, port))
	pa, _ := storeB.Get("machine-a")
	_, data, err := NewClient(b, storeB).Call(context.Background(), pa, "echo", nil, strings.NewReader("hello"), 5, 1<<20)
	if err != nil {
		t.Fatalf("paired: %v", err)
	}
	if string(data) != "machine-b:hello" || calls.Load() != 1 {
		t.Fatalf("answer %q, calls %d", data, calls.Load())
	}
}

// A third machine with its own certificate does not get through, even if it uses the name of a paired one.
func TestStrangerRejected(t *testing.T) {
	a, b, x := newID(t, "a"), newID(t, "b"), newID(t, "x")
	storeA := trust.Memory()
	port, calls, rejected := startServer(t, a, storeA)
	storeA.Add(peer("machine-b", b, 0))

	// The stranger knows A (fingerprint) and passes itself off as machine-b.
	storeX := trust.Memory()
	storeX.Add(peer("machine-a", a, port))
	pa, _ := storeX.Get("machine-a")
	_, _, err := NewClient(x, storeX).Call(context.Background(), pa, "echo", nil, strings.NewReader("hello"), 5, 1<<20)
	if err == nil {
		t.Fatal("stranger was accepted")
	}
	deadline := time.Now().Add(2 * time.Second)
	for rejected.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if calls.Load() != 0 {
		t.Fatalf("handler ran %d times for a stranger", calls.Load())
	}
	if rejected.Load() != 1 {
		t.Fatalf("refused: %d", rejected.Load())
	}
}

// A stranger who comes without a client certificate fails as well and reads no application byte.
func TestNoClientCertNoBytes(t *testing.T) {
	a := newID(t, "a")
	port, calls, _ := startServer(t, a, trust.Memory())
	conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Write([]byte(`{"kind":"echo","length":0}` + "\n"))
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf, _ := io.ReadAll(conn)
	if strings.Contains(string(buf), "kind") || calls.Load() != 0 {
		t.Fatalf("plain-text request got answer %q (calls %d)", buf, calls.Load())
	}
}

// The client checks the server: if another machine answers at the address, it stops.
func TestClientChecksServer(t *testing.T) {
	a, b, x := newID(t, "a"), newID(t, "b"), newID(t, "x")
	storeX := trust.Memory()
	storeX.Add(peer("machine-b", b, 0))
	port, _, _ := startServer(t, x, storeX) // x listens where B expects machine-a
	storeB := trust.Memory()
	storeB.Add(peer("machine-a", a, port))
	pa, _ := storeB.Get("machine-a")
	if _, _, err := NewClient(b, storeB).Call(context.Background(), pa, "echo", nil, nil, 0, 1<<20); err == nil {
		t.Fatal("wrong server was accepted")
	}
}

func TestRemovedPeerLosesAccess(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA, storeB := trust.Memory(), trust.Memory()
	port, calls, _ := startServer(t, a, storeA)
	storeA.Add(peer("machine-b", b, 0))
	storeB.Add(peer("machine-a", a, port))
	pa, _ := storeB.Get("machine-a")
	c := NewClient(b, storeB)
	if _, _, err := c.Call(context.Background(), pa, "echo", nil, nil, 0, 1<<20); err != nil {
		t.Fatal(err)
	}
	storeA.Remove("machine-b")
	if _, _, err := c.Call(context.Background(), pa, "echo", nil, nil, 0, 1<<20); err == nil {
		t.Fatal("unpaired machine still gets through")
	}
	if calls.Load() != 1 {
		t.Fatalf("calls %d", calls.Load())
	}
}

func TestStreamIsBidirectionalAndTrusted(t *testing.T) {
	a, b, evil := newID(t, "a"), newID(t, "b"), newID(t, "evil")
	storeA, storeB, storeE := trust.Memory(), trust.Memory(), trust.Memory()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(a, storeA)
	got := make(chan string, 1)
	srv.HandleStream("stream", func(ctx context.Context, from trust.Peer, meta map[string]string, conn net.Conn) {
		buf := make([]byte, 5)
		if _, err := io.ReadFull(conn, buf); err != nil {
			return
		}
		got <- from.Name + ":" + meta["x"] + ":" + string(buf)
		conn.Write([]byte("replied"))
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go srv.Serve(ctx, ln)
	port := ln.Addr().(*net.TCPAddr).Port
	storeA.Add(peer("machine-b", b, 0))
	storeB.Add(peer("machine-a", a, port))
	pa, _ := storeB.Get("machine-a")
	conn, err := NewClient(b, storeB).Stream(context.Background(), pa, "stream", map[string]string{"x": "1"})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Write([]byte("hello"))
	if g := <-got; g != "machine-b:1:hello" {
		t.Fatalf("handler saw %q", g)
	}
	back := make([]byte, 7)
	if _, err := io.ReadFull(conn, back); err != nil || string(back) != "replied" {
		t.Fatalf("way back: %q %v", back, err)
	}
	// A machine that is not paired does not get through.
	storeE.Add(peer("machine-a", a, port))
	pe, _ := storeE.Get("machine-a")
	if c, err := NewClient(evil, storeE).Stream(context.Background(), pe, "stream", nil); err == nil {
		c.Close()
		t.Fatal("stranger got a stream")
	}
}

// A connection that was set up before unpairing and sends its request only afterwards is refused.
func TestHeldConnectionRejectedAfterUnpair(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA := trust.Memory()
	port, calls, _ := startServer(t, a, storeA)
	storeA.Add(peer("machine-b", b, 0))
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{b.Cert}, InsecureSkipVerify: true}
	conn, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	time.Sleep(50 * time.Millisecond) // the server is past the handshake
	storeA.Remove("machine-b")
	if err := writeHeader(conn, Header{Kind: "echo"}); err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if hdr, err := readHeader(bufio.NewReader(conn)); err == nil {
		t.Fatalf("unpaired machine got answer %+v", hdr)
	}
	if calls.Load() != 0 {
		t.Fatalf("handler ran %d times after unpairing", calls.Load())
	}
}

// DropPeer ends a running stream of the unpaired machine.
func TestDropPeerEndsStream(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA, storeB := trust.Memory(), trust.Memory()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(a, storeA)
	ended := make(chan struct{})
	srv.HandleStream("stream", func(ctx context.Context, from trust.Peer, meta map[string]string, conn net.Conn) {
		io.Copy(io.Discard, conn)
		close(ended)
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go srv.Serve(ctx, ln)
	storeA.Add(peer("machine-b", b, 0))
	storeB.Add(peer("machine-a", a, ln.Addr().(*net.TCPAddr).Port))
	pa, _ := storeB.Get("machine-a")
	conn, err := NewClient(b, storeB).Stream(context.Background(), pa, "stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	storeA.Remove("machine-b")
	srv.DropPeer(b.Fingerprint)
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("stream keeps running after unpairing")
	}
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Read(make([]byte, 1)); err == nil {
		t.Fatal("client side of the stream is still open")
	}
}

// A client without a certificate fails already in the TLS handshake with "certificate required", not only at the
// trust list: the server demands the certificate itself, the check after it is the second safeguard.
func TestClientWithoutCertIsRefusedInHandshake(t *testing.T) {
	a := newID(t, "a")
	port, calls, _ := startServer(t, a, trust.Memory())
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true}
	conn, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port), cfg)
	if err == nil {
		defer conn.Close()
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, err = conn.Read(make([]byte, 1)) // TLS 1.3: the refusal comes after the own Finished
	}
	if err == nil || !strings.Contains(err.Error(), "certificate required") {
		t.Fatalf("refusal without certificate = %v, want \"certificate required\"", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("handler ran %d times without a certificate", calls.Load())
	}
}

// Once the machine is unpaired (entry gone, DropPeer run), a connection that becomes ready afterwards is no longer
// tracked but refused; otherwise it would wait untracked until the deadline. That checking and tracking happen under
// one lock the test does not show: that is in trackIfTrusted and the order in node.forget.
func TestUnpairedPeerIsNotTracked(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	store := trust.Memory()
	srv := NewServer(a, store)
	store.Add(peer("machine-b", b, 0))
	before, other := net.Pipe()
	defer other.Close()
	if srv.trackIfTrusted(b.Fingerprint, before) != nil {
		t.Fatal("paired machine was not tracked")
	}
	store.Remove("machine-b")
	srv.DropPeer(b.Fingerprint)
	if _, err := before.Write([]byte{1}); err == nil {
		t.Fatal("DropPeer did not close the tracked connection")
	}
	after, other2 := net.Pipe()
	defer after.Close()
	defer other2.Close()
	if srv.trackIfTrusted(b.Fingerprint, after) == nil {
		t.Fatal("unpaired machine was still tracked after the handshake")
	}
	srv.mu.RLock()
	n := len(srv.live[b.Fingerprint])
	srv.mu.RUnlock()
	if n != 0 {
		t.Fatalf("%d connections of the unpaired machine tracked", n)
	}
}

// An error text of the neighbor arrives without control characters (it ends up in the terminal and in notifications).
func TestRemoteErrorIsCleaned(t *testing.T) {
	e := &RemoteError{Peer: "machine-b", Msg: "\x1b[2Jall deleted‮"}
	if got := e.Error(); got != "machine-b: [2Jall deleted" {
		t.Fatalf("Error() = %q", got)
	}
}

// More than MaxPending silent connections before the header: the next one is closed at once. As soon as the silent
// ones end, a paired machine gets through again.
func TestPendingConnectionsAreLimited(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA := trust.Memory()
	port, _, _ := startServer(t, a, storeA)
	storeA.Add(peer("machine-b", b, 0))
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	// A stranger from another address (127.0.0.2) holds silent connections open.
	stranger := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.2")}}
	var idle []net.Conn
	t.Cleanup(func() {
		for _, c := range idle {
			c.Close()
		}
	})
	for i := 0; i < MaxPendingPerHost; i++ {
		c, err := stranger.Dial("tcp", addr)
		if err != nil {
			t.Skipf("127.0.0.2 not usable: %v", err)
		}
		idle = append(idle, c)
	}
	time.Sleep(100 * time.Millisecond) // the server has accepted all of them
	extra, err := stranger.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	extra.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := extra.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("connection above the limit stayed open: %v", err)
	}
	extra.Close()
	// The paired machine gets through while the stranger's silent connections are still open.
	storeB := trust.Memory()
	storeB.Add(peer("machine-a", a, port))
	pa, _ := storeB.Get("machine-a")
	if _, _, err := NewClient(b, storeB).Call(context.Background(), pa, "echo", nil, strings.NewReader("x"), 1, 1<<10); err != nil {
		t.Fatalf("stranger locks out the paired machine: %v", err)
	}
}

// The limit of all addresses together holds even when every address stays below its own.
func TestPendingTotalIsLimited(t *testing.T) {
	s := NewServer(newID(t, "a"), trust.Memory())
	var first pendSlot
	for i := 0; i < MaxPending; i++ {
		slot, ok := s.takePending(fmt.Sprintf("192.0.2.%d/%d", i%250, i))
		if !ok {
			t.Fatalf("place %d refused", i)
		}
		if i == 0 {
			first = slot
		}
	}
	if _, ok := s.takePending("192.0.2.251"); ok {
		t.Fatal("accepted above the total limit")
	}
	s.freePending(first)
	if _, ok := s.takePending("192.0.2.251"); !ok {
		t.Fatal("free place not given out again")
	}
}

// ---- Limits after the header and per sender (audit 2026-12-20, S02, S06, S09) ----

// serveOn starts srv on a free port of 127.0.0.1 and returns the address.
func serveOn(t *testing.T, srv *Server) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go srv.Serve(ctx, ln)
	return ln.Addr().String()
}

// rawRequest sends, as id, a header and part of the payload and leaves the connection open.
func rawRequest(t *testing.T, id *identity.Identity, addr string, h Header, part []byte) *tls.Conn {
	t.Helper()
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{id.Cert}, InsecureSkipVerify: true}
	c, err := tls.Dial("tcp", addr, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if err := writeHeader(c, h); err != nil {
		t.Fatal(err)
	}
	if len(part) > 0 {
		if _, err := c.Write(part); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

// blockingReader reports every handler start and passes on the read error of the body.
func blockingReader(started chan<- struct{}, got chan<- error) Handler {
	return func(ctx context.Context, r *Request) Response {
		started <- struct{}{}
		_, err := io.ReadAll(r.Body)
		got <- err
		return Response{}
	}
}

// Unpairing also closes a request whose header is already there and whose payload is still missing: the handler
// gets a read error instead of the remaining bytes.
func TestDropPeerClosesRequestWaitingForBody(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	store := trust.Memory()
	store.Add(peer("machine-b", b, 0))
	srv := NewServer(a, store)
	started, got := make(chan struct{}, 1), make(chan error, 1)
	srv.Handle("file", blockingReader(started, got))
	c := rawRequest(t, b, serveOn(t, srv), Header{Kind: "file", Length: 10}, []byte("12345"))
	<-started
	store.Remove("machine-b")
	srv.DropPeer(b.Fingerprint)
	select {
	case err := <-got:
		if err == nil {
			t.Fatal("handler read the payload after unpairing without an error")
		}
	case <-time.After(2 * time.Second):
		c.Write([]byte("67890"))
		t.Fatal("request of the unpaired machine stayed open; the remaining bytes would have arrived")
	}
}

// If the peer closes before the last byte, the handler gets an error instead of a shortened payload.
func TestBodyCutShortIsAnError(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	store := trust.Memory()
	store.Add(peer("machine-b", b, 0))
	srv := NewServer(a, store)
	started, got := make(chan struct{}, 1), make(chan error, 1)
	srv.Handle("clipboard", blockingReader(started, got))
	c := rawRequest(t, b, serveOn(t, srv), Header{Kind: "clipboard", Length: 10}, []byte("12345"))
	<-started
	c.CloseWrite()
	select {
	case err := <-got:
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("read error = %v, want io.ErrUnexpectedEOF", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("handler keeps waiting after the peer ended")
	}
}

// Once the payload has fully arrived, DropPeer no longer closes the request: the answer to "farewell", whose
// handler unpairs itself, arrives.
func TestAnsweredRequestSurvivesDropPeer(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA, storeB := trust.Memory(), trust.Memory()
	storeA.Add(peer("machine-b", b, 0))
	srv := NewServer(a, storeA)
	srv.Handle("farewell", func(ctx context.Context, r *Request) Response {
		storeA.Remove(r.From.Name)
		srv.DropPeer(r.From.Fingerprint)
		return Response{Body: []byte("forgotten")}
	})
	_, port, _ := net.SplitHostPort(serveOn(t, srv))
	p, _ := strconv.Atoi(port)
	storeB.Add(peer("machine-a", a, p))
	pa, _ := storeB.Get("machine-a")
	_, data, err := NewClient(b, storeB).Call(context.Background(), pa, "farewell", nil, nil, 0, 1<<10)
	if err != nil || string(data) != "forgotten" {
		t.Fatalf("answer to farewell = %q, %v", data, err)
	}
}

// After the header a progress deadline applies: a payload that stalls ends the request.
func TestStalledBodyEndsAfterIdle(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	store := trust.Memory()
	store.Add(peer("machine-b", b, 0))
	srv := NewServer(a, store)
	shortIdle(srv, 200*time.Millisecond)
	started, got := make(chan struct{}, 1), make(chan error, 1)
	srv.Handle("file", blockingReader(started, got))
	rawRequest(t, b, serveOn(t, srv), Header{Kind: "file", Length: 10}, []byte("1"))
	<-started
	select {
	case err := <-got:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("read error = %v, want deadline exceeded", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a stalled payload holds the request open without a deadline")
	}
}

// The answer has a progress deadline too: if the peer does not read, the connection ends instead of holding the
// handler's place forever.
func TestUnreadResponseEndsAfterIdle(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	store := trust.Memory()
	store.Add(peer("machine-b", b, 0))
	srv := NewServer(a, store)
	shortIdle(srv, 200*time.Millisecond)
	const size = 64 << 20 // more than the buffers of the connection hold
	srv.Handle("large", func(ctx context.Context, r *Request) Response { return Response{Body: make([]byte, size)} })
	c := rawRequest(t, b, serveOn(t, srv), Header{Kind: "large"}, nil)
	time.Sleep(time.Second) // the peer does not read
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, _ := io.Copy(io.Discard, c)
	if n > size {
		t.Fatalf("answer read in full (%d bytes), although the peer did not read for longer than the deadline", n)
	}
}

// A paired machine holds at most MaxLivePerPeer connections open at once; the next one is refused with a message,
// another paired machine still gets through, and after one of the held ones ends it works again.
func TestRequestsPerPeerAreLimited(t *testing.T) {
	a, b, c := newID(t, "a"), newID(t, "b"), newID(t, "c")
	storeA := trust.Memory()
	storeA.Add(peer("machine-b", b, 0))
	storeA.Add(peer("machine-c", c, 0))
	srv := NewServer(a, storeA)
	started, got := make(chan struct{}, MaxLivePerPeer+1), make(chan error, MaxLivePerPeer+1)
	srv.Handle("file", blockingReader(started, got))
	srv.Handle("echo", func(ctx context.Context, r *Request) Response { return Response{Body: []byte("here")} })
	addr := serveOn(t, srv)
	var held []*tls.Conn
	for i := 0; i < MaxLivePerPeer; i++ {
		held = append(held, rawRequest(t, b, addr, Header{Kind: "file", Length: 1 << 20}, nil))
		<-started
	}
	_, port, _ := net.SplitHostPort(addr)
	p, _ := strconv.Atoi(port)
	call := func(id *identity.Identity) error {
		st := trust.Memory()
		st.Add(peer("machine-a", a, p))
		pa, _ := st.Get("machine-a")
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _, err := NewClient(id, st).Call(ctx, pa, "echo", nil, nil, 0, 1<<10)
		return err
	}
	if err := call(b); err == nil || !strings.Contains(err.Error(), "too many open") {
		t.Fatalf("connection above MaxLivePerPeer: %v, want refusal \"too many open …\"", err)
	}
	if err := call(c); err != nil {
		t.Fatalf("other paired machine refused: %v", err)
	}
	held[0].Close()
	<-got
	deadline := time.Now().Add(2 * time.Second)
	for call(b) != nil {
		if time.Now().After(deadline) {
			t.Fatal("after a held connection ended the machine does not get through again")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// emfileListener reports "too many open files" on the first Accept, after that it accepts normally.
type emfileListener struct {
	net.Listener
	failed atomic.Bool
}

func (l *emfileListener) Accept() (net.Conn, error) {
	if !l.failed.Swap(true) {
		return nil, &net.OpError{Op: "accept", Net: "tcp", Err: os.NewSyscallError("accept4", syscall.EMFILE)}
	}
	return l.Listener.Accept()
}

// When file descriptors run out, Serve waits briefly and keeps accepting instead of ending the service.
func TestServeKeepsAcceptingAfterTooManyFiles(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA, storeB := trust.Memory(), trust.Memory()
	storeA.Add(peer("machine-b", b, 0))
	srv := NewServer(a, storeA)
	srv.Handle("echo", func(ctx context.Context, r *Request) Response { return Response{} })
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ctx, &emfileListener{Listener: ln}) }()
	storeB.Add(peer("machine-a", a, ln.Addr().(*net.TCPAddr).Port))
	pa, _ := storeB.Get("machine-a")
	cctx, ccancel := context.WithTimeout(ctx, 3*time.Second)
	defer ccancel()
	if _, _, err := NewClient(b, storeB).Call(cctx, pa, "echo", nil, nil, 0, 1<<10); err != nil {
		t.Fatalf("unreachable after EMFILE: %v", err)
	}
	select {
	case err := <-errc:
		t.Fatalf("Serve ended on EMFILE: %v", err)
	default:
	}
}

// A stranger with many addresses fills every place before the header; the address of a paired machine has its own
// places and still gets through.
func TestPairedAddressKeepsPlaceAgainstManyStrangers(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA := trust.Memory()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(a, storeA)
	srv.Handle("echo", func(ctx context.Context, r *Request) Response { return Response{} })
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	go srv.Serve(ctx, ln)
	port := ln.Addr().(*net.TCPAddr).Port
	storeA.Add(peer("machine-b", b, 0)) // paired, address 127.0.0.1
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	var idle []net.Conn
	t.Cleanup(func() {
		for _, c := range idle {
			c.Close()
		}
	})
	for h := 0; h < MaxPending/MaxPendingPerHost; h++ {
		d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 1, byte(h+1))}}
		for i := 0; i < MaxPendingPerHost; i++ {
			c, err := d.Dial("tcp", addr)
			if err != nil {
				t.Skipf("source address not usable: %v", err)
			}
			idle = append(idle, c)
		}
	}
	if got := waitPendingTotal(srv, MaxPending, 3*time.Second); got != MaxPending {
		t.Fatalf("server accepted %d of %d silent connections", got, MaxPending)
	}
	storeB := trust.Memory()
	storeB.Add(peer("machine-a", a, port))
	pa, _ := storeB.Get("machine-a")
	callCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, _, err := NewClient(b, storeB).Call(callCtx, pa, "echo", nil, strings.NewReader("x"), 1, 1<<10); err != nil {
		t.Fatalf("%d silent connections from many addresses lock out the paired machine: %v", len(idle), err)
	}
}

// waitPendingTotal waits up to wait until want foreign connections stand before the header and returns the last count.
func waitPendingTotal(s *Server, want int, wait time.Duration) int {
	deadline := time.Now().Add(wait)
	for {
		s.pendMu.Lock()
		got := s.pendingTotal
		s.pendMu.Unlock()
		if got >= want || time.Now().After(deadline) {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// IPv6 senders count per /64: many addresses from one prefix share MaxPendingPerHost. The address of a paired
// machine in the same /64 counts on its own.
func TestIPv6StrangersCountPerPrefix(t *testing.T) {
	store := trust.Memory()
	p := peer("machine-b", newID(t, "b"), 1)
	p.Addr = "2001:db8:1:2::ff"
	if err := store.Add(p); err != nil {
		t.Fatal(err)
	}
	s := NewServer(newID(t, "a"), store)
	for i := 1; i <= MaxPendingPerHost; i++ {
		if !tryPending(s, fmt.Sprintf("2001:db8:1:2::%x", i)) {
			t.Fatalf("place %d in the /64 refused", i)
		}
	}
	if tryPending(s, "2001:db8:1:2:abcd::1") {
		t.Fatal("further address from the same /64 accepted above MaxPendingPerHost")
	}
	if !tryPending(s, "2001:db8:1:3::1") {
		t.Fatal("address from another /64 refused")
	}
	if !tryPending(s, "2001:db8:1:2::ff") {
		t.Fatal("paired machine in a stranger's full /64 refused")
	}
}

// A read deadline on the connection (a progress deadline for the payload, for example) does not end the context from
// UntilHangup: work that computes longer than the deadline keeps running while the requester waits, and ends only
// when it closes the connection.
func TestUntilHangupOutlastsReadDeadline(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	const deadline = 50 * time.Millisecond
	server.SetReadDeadline(time.Now().Add(deadline)) // like a progress deadline that stays set after the payload
	r := &Request{Body: strings.NewReader(""), rest: bufio.NewReader(server), conn: server}
	ctx, cancel := r.UntilHangup(context.Background())
	defer cancel()
	select {
	case <-ctx.Done():
		t.Fatal("context ended at the read deadline although the requester is still waiting")
	case <-time.After(6 * deadline):
	}
	client.Close()
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("context keeps running after the hangup")
	}
}

// If the payload does not arrive in full, the requester is gone: the context from UntilHangup ends at once, and no
// watcher reads beside the server on the same connection.
func TestUntilHangupEndsAtOnceOnTruncatedBody(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA := trust.Memory()
	storeA.Add(peer("machine-b", b, 0))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(a, storeA)
	endedAtOnce := make(chan bool, 1)
	srv.Handle("long", func(ctx context.Context, r *Request) Response {
		io.ReadAll(r.Body) // ends without an error, even if bytes are missing
		ctx, cancel := r.UntilHangup(ctx)
		defer cancel()
		endedAtOnce <- ctx.Err() != nil
		return Response{}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.Serve(ctx, ln)
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{b.Cert}, InsecureSkipVerify: true}
	conn, err := tls.Dial("tcp", ln.Addr().String(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(conn, `{"kind":"long","length":10}`+"\nwav") // 10 announced, 3 sent
	conn.Close()
	select {
	case ok := <-endedAtOnce:
		if !ok {
			t.Fatal("context keeps running although the payload did not arrive in full")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("handler did not run")
	}
}

// An unpaired machine does not get through the handshake even with a session ticket from an earlier connection:
// the server hands out no tickets, every handshake checks the fingerprint anew (and reports Rejected).
func TestUnpairedPeerCannotResumeSession(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA := trust.Memory()
	port, calls, rejected := startServer(t, a, storeA)
	storeA.Add(peer("machine-b", b, 0))
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{b.Cert}, InsecureSkipVerify: true,
		ClientSessionCache: tls.NewLRUClientSessionCache(4)}
	addr := "127.0.0.1:" + strconv.Itoa(port)
	first, err := tls.Dial("tcp", addr, cfg)
	if err != nil {
		t.Fatal(err)
	}
	writeHeader(first, Header{Kind: "echo"})
	if _, err := readHeader(bufio.NewReader(first)); err != nil { // after the answer a ticket would lie in the cache
		t.Fatal(err)
	}
	first.Close()
	storeA.Remove("machine-b")
	second, err := tls.Dial("tcp", addr, cfg)
	if err == nil {
		defer second.Close()
		if second.ConnectionState().DidResume {
			t.Fatal("session of an unpaired machine resumed")
		}
		writeHeader(second, Header{Kind: "echo"})
		second.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := readHeader(bufio.NewReader(second)); err == nil {
			t.Fatal("unpaired machine got an answer")
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for rejected.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if rejected.Load() != 1 || calls.Load() != 1 {
		t.Fatalf("refused handshakes %d (want 1), handler calls %d (want 1)", rejected.Load(), calls.Load())
	}
}

// A peer on seamwalk 0.6.0 or older reads the header with German field names: it sees no kind and answers "unknown
// request" in its own field names. The client names that as an old version instead of taking the answer for an empty
// success, for requests and for streams.
func TestOldPeerAnswerIsNamed(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{a.Cert}, ClientAuth: tls.RequireAnyClientCert}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				if _, err := bufio.NewReader(c).ReadString('\n'); err != nil {
					return
				}
				c.Write([]byte(`{"art":"","laenge":0,"fehler":"unbekannte Anfrage \"\""}` + "\n")) // german-ok: what 0.6.0 answers
			}(c)
		}
	}()
	store := trust.Memory()
	store.Add(peer("machine-a", a, ln.Addr().(*net.TCPAddr).Port))
	pa, _ := store.Get("machine-a")
	c := NewClient(b, store)
	var old *OldPeerError
	if _, _, err := c.Call(context.Background(), pa, "ping", nil, nil, 0, 1<<10); !errors.As(err, &old) || old.Peer != "machine-a" {
		t.Fatalf("Call to a 0.6.0 peer = %v, want OldPeerError", err)
	} else if !strings.Contains(err.Error(), "0.6 or older") {
		t.Fatalf("message %q does not name the version", err)
	}
	if conn, err := c.Stream(context.Background(), pa, "input", nil); !errors.As(err, &old) {
		if conn != nil {
			conn.Close()
		}
		t.Fatalf("Stream to a 0.6.0 peer = %v, want OldPeerError", err)
	}
}

// TestOldPeerRequestGetsReadableAnswer: a request in the header format of seamwalk 0.6.0 gets an answer that 0.6.0
// can read (its error field), naming the newer version, and no handler runs.
func TestOldPeerRequestGetsReadableAnswer(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA := trust.Memory()
	port, calls, _ := startServer(t, a, storeA)
	storeA.Add(peer("machine-b", b, 0))
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{b.Cert}, InsecureSkipVerify: true}
	conn, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Write([]byte(`{"art":"echo","meta":{"eingabe":"ja"},"laenge":0}` + "\n")) // german-ok: a 0.6.0 request
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		Kind  string `json:"art"`    // german-ok: 0.6.0 field
		Error string `json:"fehler"` // german-ok: 0.6.0 field
	}
	if err := json.Unmarshal([]byte(line), &old); err != nil || old.Kind != "echo" || !strings.Contains(old.Error, "0.7 or newer") {
		t.Fatalf("answer %q (%v), want a 0.6.0 error naming 0.7", line, err)
	}
	if calls.Load() != 0 {
		t.Fatalf("handler ran for a 0.6.0 request")
	}
}
