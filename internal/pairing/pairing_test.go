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
	helloA = testHello("rechner-a")
	helloB = testHello("rechner-b")
)

// testHello baut das Hello eines Rechners mit frischem Zertifikat (für den Besitznachweis).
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

// bare ist das Hello, wie die Gegenseite es sieht (ohne das eigene Zertifikat samt Schlüssel).
func bare(h Hello) Hello {
	h.Cert = nil
	return h
}

// serve startet einen wartenden Rechner und liefert Adresse und Ergebnis-Kanal.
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
		t.Fatalf("B sieht %+v, will %+v", got.Peer, helloA)
	}
	if err := <-errc; err != nil {
		t.Fatalf("Serve: %v", err)
	}
	r := <-resc
	if r.Peer != bare(helloB) || r.RemoteAddr != "127.0.0.1" {
		t.Fatalf("A sieht %+v von %s", r.Peer, r.RemoteAddr)
	}
	if s.State() != Paired {
		t.Fatalf("Zustand %v", s.State())
	}
	// Nach dem Erfolg ist der Port frei: Die Oberfläche zeigt gleich den nächsten Code auf demselben Port.
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("Port nach dem Koppeln noch belegt: %v", err)
	}
	ln.Close()
}

func TestWrongCodeRejectedAndCounted(t *testing.T) {
	s := NewSessionWithCode("481207", nil)
	addr, _, _ := serve(t, s)
	_, err := Join(context.Background(), addr, "481208", helloB)
	if !errors.Is(err, ErrWrongCode) {
		t.Fatalf("falscher Code: %v", err)
	}
	if s.Failures() != 1 || s.State() != Waiting {
		t.Fatalf("Fehlversuche %d, Zustand %v", s.Failures(), s.State())
	}
	// Danach klappt der richtige Code noch.
	if _, err := Join(context.Background(), addr, "481207", helloB); err != nil {
		t.Fatalf("richtiger Code nach Fehlversuch: %v", err)
	}
}

func TestThreeFailuresLock(t *testing.T) {
	s := NewSessionWithCode("481207", nil)
	addr, errc, _ := serve(t, s)
	for i := 0; i < 2; i++ {
		if _, err := Join(context.Background(), addr, "000000", helloB); !errors.Is(err, ErrWrongCode) {
			t.Fatalf("Versuch %d: %v", i+1, err)
		}
	}
	if _, err := Join(context.Background(), addr, "000000", helloB); !errors.Is(err, ErrLocked) {
		t.Fatalf("dritter Fehlversuch: %v", err)
	}
	if err := <-errc; !errors.Is(err, ErrLocked) {
		t.Fatalf("Serve endet mit %v", err)
	}
	// Auch der richtige Code hilft jetzt nicht mehr.
	if _, err := s.Begin(); !errors.Is(err, ErrLocked) {
		t.Fatalf("Begin nach Sperre: %v", err)
	}
}

func TestExpiredCodeRejected(t *testing.T) {
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	s := NewSessionWithCode("481207", c.now)
	c.add(CodeLifetime + time.Second)
	if _, err := s.Begin(); !errors.Is(err, ErrExpired) {
		t.Fatalf("abgelaufen: %v", err)
	}
	if st := s.Finish(true); st != Expired {
		t.Fatalf("Erfolg nach Ablauf zählt: %v", st)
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
		t.Fatalf("abgelaufener Code übers Netz: %v", err)
	}
}

func TestCodeSingleUse(t *testing.T) {
	s := NewSessionWithCode("481207", nil)
	if _, err := s.Begin(); err != nil {
		t.Fatal(err)
	}
	if s.Finish(true) != Paired {
		t.Fatal("erste Kopplung")
	}
	if _, err := s.Begin(); !errors.Is(err, ErrUsed) {
		t.Fatalf("zweite Kopplung mit demselben Code: %v", err)
	}
	if s.Finish(true) != Paired || s.Failures() != 0 {
		t.Fatal("Zustand nach Wiederverwendung verändert")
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
		t.Fatalf("nur %d verschiedene Codes aus 200", len(seen))
	}
}

// Probe verbraucht keinen Versuch und wird nicht als Versuch gemeldet; danach koppelt der richtige Code.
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
		t.Fatalf("nach Probe: %v", err)
	}
	if s.Failures() != 0 {
		t.Fatalf("Probe zählt als Fehlversuch: %d", s.Failures())
	}
	mu.Lock()
	defer mu.Unlock()
	if attempts != 0 {
		t.Fatalf("Probe als Versuch gemeldet: %d", attempts)
	}
}

// Wer den richtigen Code kennt, aber keinen Namen oder Fingerabdruck schickt, wird nicht gekoppelt.
func TestEmptyHelloRejected(t *testing.T) {
	for _, h := range []Hello{{}, {Name: "x"}, {Fingerprint: "bb"}} {
		s := NewSessionWithCode("481207", nil)
		addr, _, _ := serve(t, s)
		if _, err := Join(context.Background(), addr, "481207", h); !errors.Is(err, ErrWrongCode) {
			t.Fatalf("leeres Hello %+v: %v", h, err)
		}
		if s.State() == Paired {
			t.Fatalf("leeres Hello %+v hat gekoppelt", h)
		}
	}
}

func TestProbeUnreachable(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	if err := Probe(context.Background(), addr); err == nil {
		t.Fatal("geschlossener Port gilt als erreichbar")
	}
}

// serveCheck wie serve, aber mit Prüfung auf dem wartenden Rechner; meldet jeden Versuch.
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
	addr, errc, attempts := serveCheck(t, s, func(h Hello) error { return errors.New("Name schon vergeben") })
	joinerChecked := false
	_, err := JoinCheck(context.Background(), addr, "481207", helloB, func(Hello) error { joinerChecked = true; return nil })
	var rj *Rejected
	if !errors.As(err, &rj) || rj.Reason != "Name schon vergeben" {
		t.Fatalf("Beitretender: %v", err)
	}
	if joinerChecked {
		t.Fatal("Beitretender hat trotz Ablehnung geprüft (und hätte gespeichert)")
	}
	if a := <-attempts; !errors.As(a, &rj) {
		t.Fatalf("wartende Seite meldet %v", a)
	}
	if s.State() != Waiting || s.Failures() != 0 {
		t.Fatalf("Ablehnung darf weder Code noch Versuch kosten: %v, %d", s.State(), s.Failures())
	}
	select {
	case err := <-errc:
		t.Fatalf("Serve endete: %v", err)
	default:
	}
}

func TestJoinerRejectsWaitingSideStoresNothing(t *testing.T) {
	s := NewSessionWithCode("481207", nil)
	addr, errc, attempts := serveCheck(t, s, nil)
	_, err := JoinCheck(context.Background(), addr, "481207", helloB, func(h Hello) error {
		if h.Name != helloA.Name {
			t.Errorf("Beitretender sieht %q", h.Name)
		}
		return errors.New("gleicher Name wie dieser Rechner")
	})
	var rj *Rejected
	if !errors.As(err, &rj) {
		t.Fatalf("Beitretender: %v", err)
	}
	a := <-attempts
	if !errors.As(a, &rj) || rj.By != helloB.Name || rj.Reason != "gleicher Name wie dieser Rechner" {
		t.Fatalf("wartende Seite meldet %v", a)
	}
	if s.State() != Waiting || s.Failures() != 0 {
		t.Fatalf("Zustand %v, Fehlversuche %d", s.State(), s.Failures())
	}
	// Mit passendem Namen klappt es danach mit demselben Code.
	if _, err := JoinCheck(context.Background(), addr, "481207", helloB, func(Hello) error { return nil }); err != nil {
		t.Fatalf("zweiter Anlauf: %v", err)
	}
	if err := <-errc; err != nil {
		t.Fatalf("Serve: %v", err)
	}
}

// Den Grund einer Ablehnung schreibt der andere Rechner; er kommt ohne Steuerzeichen in Meldung und Terminal.
func TestRejectedReasonIsCleaned(t *testing.T) {
	got := (&Rejected{By: "rechner-b", Reason: "nein\x1b[2J\u202eweg"}).Error()
	if got != "rechner-b lehnt ab: nein[2Jweg" {
		t.Fatalf("%q", got)
	}
}
