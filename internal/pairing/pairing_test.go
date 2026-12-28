package pairing

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/identity"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

var (
	helloA = testHello("machine-a")
	helloB = testHello("machine-b")
)

// testHello builds the hello of a machine with a fresh certificate (for the proof of key).
func testHello(name string) Hello {
	certPEM, keyPEM, err := identity.Generate(name)
	if err != nil {
		panic(err)
	}
	c, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		panic(err)
	}
	return Hello{Name: name, Fingerprint: identity.Fingerprint(c.Certificate[0]), Port: 4243, Cert: &c}
}

// bare is the hello as the other side sees it (without the own certificate and key).
func bare(h Hello) Hello {
	h.Cert = nil
	return h
}

// serve starts a waiter and returns its address and result channel.
func serve(t *testing.T, s *Session) (string, chan error, chan *Result) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	errc := make(chan error, 1)
	resc := make(chan *Result, 1)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		r, err := Serve(ctx, ln, s, helloA, nil)
		errc <- err
		resc <- r
	}()
	return ln.Addr().String(), errc, resc
}

func TestRightCodePairs(t *testing.T) {
	s := NewSessionWithCode("481207", nil)
	addr, errc, resc := serve(t, s)
	got, err := Join(context.Background(), addr, "481207", helloB)
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	if got.Peer != bare(helloA) {
		t.Fatalf("B sees %+v, want %+v", got.Peer, helloA)
	}
	if err := <-errc; err != nil {
		t.Fatalf("Serve: %v", err)
	}
	r := <-resc
	if r.Peer != bare(helloB) || r.RemoteAddr != "127.0.0.1" {
		t.Fatalf("A sees %+v from %s", r.Peer, r.RemoteAddr)
	}
	if s.State() != Paired {
		t.Fatalf("state %v", s.State())
	}
	// After the success the port is free: the interface shows the next code on the same port right away.
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("port still taken after pairing: %v", err)
	}
	ln.Close()
}

func TestWrongCodeRejectedAndCounted(t *testing.T) {
	s := NewSessionWithCode("481207", nil)
	addr, _, _ := serve(t, s)
	_, err := Join(context.Background(), addr, "481208", helloB)
	if !errors.Is(err, ErrWrongCode) {
		t.Fatalf("wrong code: %v", err)
	}
	if s.Failures() != 1 || s.State() != Waiting {
		t.Fatalf("failed guesses %d, state %v", s.Failures(), s.State())
	}
	// After that the right code still works.
	if _, err := Join(context.Background(), addr, "481207", helloB); err != nil {
		t.Fatalf("right code after a failed guess: %v", err)
	}
}

func TestThreeFailuresLock(t *testing.T) {
	s := NewSessionWithCode("481207", nil)
	addr, errc, _ := serve(t, s)
	for i := 0; i < 2; i++ {
		if _, err := Join(context.Background(), addr, "000000", helloB); !errors.Is(err, ErrWrongCode) {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	if _, err := Join(context.Background(), addr, "000000", helloB); !errors.Is(err, ErrLocked) {
		t.Fatalf("third failed guess: %v", err)
	}
	if err := <-errc; !errors.Is(err, ErrLocked) {
		t.Fatalf("Serve ends with %v", err)
	}
	// Even the right code no longer helps now.
	if _, err := s.Begin(); !errors.Is(err, ErrLocked) {
		t.Fatalf("Begin after the lock: %v", err)
	}
}

func TestExpiredCodeRejected(t *testing.T) {
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	s := NewSessionWithCode("481207", c.now)
	c.add(CodeLifetime + time.Second)
	if _, err := s.Begin(); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired: %v", err)
	}
	if st := s.Finish(true); st != Expired {
		t.Fatalf("success after expiry counts: %v", st)
	}
}

func TestExpiredOverNetwork(t *testing.T) {
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	s := NewSessionWithCode("481207", c.now)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	c.add(CodeLifetime + time.Second)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		msgA, _ := readFrame(conn)
		serveOne(context.Background(), conn, msgA, s, helloA, nil)
		conn.Close()
	}()
	if _, err := Join(context.Background(), ln.Addr().String(), "481207", helloB); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired code over the network: %v", err)
	}
}

func TestCodeSingleUse(t *testing.T) {
	s := NewSessionWithCode("481207", nil)
	if _, err := s.Begin(); err != nil {
		t.Fatal(err)
	}
	if s.Finish(true) != Paired {
		t.Fatal("first pairing")
	}
	if _, err := s.Begin(); !errors.Is(err, ErrUsed) {
		t.Fatalf("second pairing with the same code: %v", err)
	}
	if s.Finish(true) != Paired || s.Failures() != 0 {
		t.Fatal("state changed after reuse")
	}
}

func TestRandomCodeShape(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		c, err := RandomCode()
		if err != nil {
			t.Fatal(err)
		}
		if len(c) != CodeDigits {
			t.Fatalf("Code %q", c)
		}
		for _, r := range c {
			if r < '0' || r > '9' {
				t.Fatalf("Code %q", c)
			}
		}
		seen[c] = true
	}
	if len(seen) < 190 {
		t.Fatalf("only %d different codes out of 200", len(seen))
	}
}

// Probe uses up no attempt and is not reported as one; after it the right code pairs.
func TestProbeIsNotAnAttempt(t *testing.T) {
	s := NewSessionWithCode("481207", nil)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	attempts := 0
	go Serve(ctx, ln, s, helloA, func(string, error) { mu.Lock(); attempts++; mu.Unlock() })
	addr := ln.Addr().String()
	for i := 0; i < 5; i++ {
		if err := Probe(context.Background(), addr); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Join(context.Background(), addr, "481207", helloB); err != nil {
		t.Fatalf("after Probe: %v", err)
	}
	if s.Failures() != 0 {
		t.Fatalf("Probe counts as a failed guess: %d", s.Failures())
	}
	mu.Lock()
	defer mu.Unlock()
	if attempts != 0 {
		t.Fatalf("Probe reported as an attempt: %d", attempts)
	}
}

// Whoever knows the right code but sends no name or fingerprint is not paired.
func TestEmptyHelloRejected(t *testing.T) {
	for _, h := range []Hello{{}, {Name: "x"}, {Fingerprint: "bb"}} {
		s := NewSessionWithCode("481207", nil)
		addr, _, _ := serve(t, s)
		if _, err := Join(context.Background(), addr, "481207", h); !errors.Is(err, ErrWrongCode) {
			t.Fatalf("empty hello %+v: %v", h, err)
		}
		if s.State() == Paired {
			t.Fatalf("empty hello %+v paired", h)
		}
	}
}

func TestProbeUnreachable(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	if err := Probe(context.Background(), addr); err == nil {
		t.Fatal("closed port counts as reachable")
	}
}

// serveCheck is like serve, but with a check on the waiter; reports every attempt.
func serveCheck(t *testing.T, s *Session, check func(Hello) error) (string, chan error, chan error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	errc := make(chan error, 1)
	attempts := make(chan error, 8)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		_, err := ServeCheck(ctx, ln, s, helloA, check, func(_ string, err error) { attempts <- err })
		errc <- err
	}()
	return ln.Addr().String(), errc, attempts
}

func TestWaitingSideRejectsNothingStored(t *testing.T) {
	s := NewSessionWithCode("481207", nil)
	addr, errc, attempts := serveCheck(t, s, func(h Hello) error { return errors.New("name already taken") })
	joinerChecked := false
	_, err := JoinCheck(context.Background(), addr, "481207", helloB, func(Hello) error { joinerChecked = true; return nil })
	var rj *Rejected
	if !errors.As(err, &rj) || rj.Reason != "name already taken" {
		t.Fatalf("joiner: %v", err)
	}
	if joinerChecked {
		t.Fatal("joiner checked despite the refusal (and would have stored)")
	}
	if a := <-attempts; !errors.As(a, &rj) {
		t.Fatalf("waiter reports %v", a)
	}
	if s.State() != Waiting || s.Failures() != 0 {
		t.Fatalf("a refusal may cost neither code nor attempt: %v, %d", s.State(), s.Failures())
	}
	select {
	case err := <-errc:
		t.Fatalf("Serve ended: %v", err)
	default:
	}
}

func TestJoinerRejectsWaitingSideStoresNothing(t *testing.T) {
	s := NewSessionWithCode("481207", nil)
	addr, errc, attempts := serveCheck(t, s, nil)
	_, err := JoinCheck(context.Background(), addr, "481207", helloB, func(h Hello) error {
		if h.Name != helloA.Name {
			t.Errorf("joiner sees %q", h.Name)
		}
		return errors.New("same name as this machine")
	})
	var rj *Rejected
	if !errors.As(err, &rj) {
		t.Fatalf("joiner: %v", err)
	}
	a := <-attempts
	if !errors.As(a, &rj) || rj.By != helloB.Name || rj.Reason != "same name as this machine" {
		t.Fatalf("waiter reports %v", a)
	}
	if s.State() != Waiting || s.Failures() != 0 {
		t.Fatalf("state %v, failed guesses %d", s.State(), s.Failures())
	}
	// With a fitting name it works afterwards with the same code.
	if _, err := JoinCheck(context.Background(), addr, "481207", helloB, func(Hello) error { return nil }); err != nil {
		t.Fatalf("second attempt: %v", err)
	}
	if err := <-errc; err != nil {
		t.Fatalf("Serve: %v", err)
	}
}

// The other machine writes the reason of a refusal; it reaches notification and terminal without control characters.
func TestRejectedReasonIsCleaned(t *testing.T) {
	got := (&Rejected{By: "machine-b", Reason: "no\x1b[2J\u202egone"}).Error()
	if got != "machine-b refuses: no[2Jgone" {
		t.Fatalf("%q", got)
	}
}
