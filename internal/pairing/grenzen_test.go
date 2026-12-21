package pairing

// Grenzen des wartenden Rechners gegen Fremde und Code-Kenner (Sicherheitsaudit 2026-12-20, S20, S21, S27, S28,
// S39): Abbrechen beendet einen laufenden Versuch, Müll und stumme Verbindungen sperren und blockieren nichts, die
// Meldungen bleiben wenige, Ablehnungen sind begrenzt, fremde Ablehnungsgründe kommen gesäubert an.

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/cpace"
)

type served struct {
	addr string
	res  chan *Result
	err  chan error
}

// serveWith startet ServeCheck auf 127.0.0.1 mit eigenem ctx, Prüfung und Meldungen.
func serveWith(t *testing.T, ctx context.Context, s *Session, check func(Hello) error, onAttempt func(string, error)) served {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sv := served{addr: ln.Addr().String(), res: make(chan *Result, 1), err: make(chan error, 1)}
	go func() {
		r, err := ServeCheck(ctx, ln, s, helloA, check, onAttempt)
		sv.res <- r
		sv.err <- err
	}()
	return sv
}

// dialFrom verbindet von einer anderen Loopback-Adresse aus (ein zweiter Absender auf demselben Rechner).
func dialFrom(t *testing.T, from, addr string) net.Conn {
	t.Helper()
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(from)}, Timeout: DialTimeout}
	c, err := d.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// S21: „Abbrechen“ (Strg+C, Knopf in der Oberfläche) während eines laufenden Versuchs beendet ihn; keine Seite
// koppelt.
func TestCancelEndsRunningAttempt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	inCheck := make(chan struct{})
	var once sync.Once
	check := func(Hello) error {
		once.Do(func() { close(inCheck) })
		<-ctx.Done() // der Mensch bricht ab, während der Versuch läuft
		return nil
	}
	sv := serveWith(t, ctx, s, check, nil)
	joined := make(chan error, 1)
	go func() {
		_, err := Join(context.Background(), sv.addr, "481207", helloB)
		joined <- err
	}()
	<-inCheck
	cancel()
	res, err := <-sv.res, <-sv.err
	if res != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("nach Abbrechen: Ergebnis %v, Fehler %v", res, err)
	}
	if jerr := <-joined; jerr == nil {
		t.Fatal("Beitretender koppelte nach dem Abbrechen")
	}
	if s.State() == Paired {
		t.Fatal("Code nach dem Abbrechen verbraucht")
	}
}

// S27: Müll als erste Nachricht rät keinen Code. Drei solche Verbindungen sperren die Sitzung nicht; der richtige
// Code koppelt danach.
func TestGarbageFramesDoNotLock(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	sv := serveWith(t, ctx, s, nil, nil)
	for i := 0; i < 3; i++ {
		c, err := net.Dial("tcp", sv.addr)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeFrame(c, make([]byte, 10)); err != nil {
			t.Fatal(err)
		}
		c.SetReadDeadline(time.Now().Add(ioTimeout))
		buf := make([]byte, 64)
		for {
			if _, err := c.Read(buf); err != nil { // bis der wartende Rechner schließt
				break
			}
		}
		c.Close()
	}
	if _, err := Join(context.Background(), sv.addr, "481207", helloB); err != nil {
		t.Fatalf("richtiger Code nach Müll: %v", err)
	}
	if err := <-sv.err; err != nil {
		t.Fatalf("Serve: %v", err)
	}
	if s.Failures() != 0 {
		t.Fatalf("Müll zählte als Fehlversuch: %d", s.Failures())
	}
}

// S27: Stumme Verbindungen eines Fremden halten den Kopplungs-Port nicht auf; der echte Beitretende von einer
// anderen Adresse koppelt sofort.
func TestSilentStrangersDoNotBlockJoin(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	sv := serveWith(t, ctx, s, nil, nil)
	for i := 0; i < 8; i++ {
		c := dialFrom(t, "127.0.0.2", sv.addr)
		defer c.Close()
	}
	if _, err := Join(context.Background(), sv.addr, "481207", helloB); err != nil {
		t.Fatalf("Beitreten hinter stummen Verbindungen: %v", err)
	}
	if err := <-sv.err; err != nil {
		t.Fatalf("Serve: %v", err)
	}
	if s.Failures() != 0 {
		t.Fatalf("stumme Verbindungen zählten als Fehlversuch: %d", s.Failures())
	}
}

// S28: Viele Verbindungen mit unbrauchbarem Kopf ergeben nur wenige Meldungen (Terminal, Oberfläche).
func TestAttemptReportsStayBounded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	var mu sync.Mutex
	reports := 0
	sv := serveWith(t, ctx, s, nil, func(string, error) { mu.Lock(); reports++; mu.Unlock() })
	const flood = 200
	for i := 0; i < flood; i++ {
		c := dialFrom(t, "127.0.0.2", sv.addr)
		c.Write([]byte{0, 0, 0xff, 0xff}) // kündigt 65 535 Bytes an
		c.Close()
	}
	if _, err := Join(context.Background(), sv.addr, "481207", helloB); err != nil {
		t.Fatalf("Beitreten nach der Flut: %v", err)
	}
	if err := <-sv.err; err != nil {
		t.Fatalf("Serve: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if reports > 10 {
		t.Fatalf("%d Meldungen für %d Verbindungen eines Absenders", reports, flood)
	}
}

// S28: Wer eine gültige erste Nachricht schickt und sofort mit RST schließt, bevor die Antwort geschrieben ist, hat
// keinen Code geraten. Solche Verbindungen kosten keinen Fehlversuch und füllen die Liste der Versuche nicht.
func TestResetAfterFirstMessageStaysBounded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	var mu sync.Mutex
	reports := 0
	sv := serveWith(t, ctx, s, nil, func(string, error) { mu.Lock(); reports++; mu.Unlock() })
	const flood = 200
	for i := 0; i < flood && s.State() == Waiting; i++ {
		msgA, _, err := cpace.Start([]byte("000000"), channelID, nil)
		if err != nil {
			t.Fatal(err)
		}
		d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.2")}, Timeout: DialTimeout}
		c, err := d.Dial("tcp", sv.addr)
		if err != nil {
			// Zwischen der Abfrage des Zustands und dem Wählen kann die Sitzung gesperrt und der Port zu sein.
			if s.State() != Waiting {
				break
			}
			t.Fatal(err)
		}
		writeFrame(c, msgA)
		c.(*net.TCPConn).SetLinger(0) // Schließen schickt RST
		c.Close()
	}
	mu.Lock()
	defer mu.Unlock()
	// Gemeldet werden höchstens maxNoiseReports stille Verbindungen und die echten Fehlversuche (wer nach der Antwort
	// abbricht, hat geraten und verbraucht einen).
	if limit := maxNoiseReports + MaxFailures; reports > limit {
		t.Fatalf("%d Meldungen für %d Verbindungen eines Absenders (Grenze %d, Fehlversuche %d)", reports, flood, limit, s.Failures())
	}
}

// S39: Ablehnungen kosten keinen Fehlversuch, sind aber begrenzt: Wer den Code kennt, fragt Namen und Seiten der
// Nachbarn nicht beliebig oft ab.
func TestRejectionsLockAfterLimit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	sv := serveWith(t, ctx, s, func(Hello) error { return errors.New("auf rechner-a liegt rechner-c schon links") }, nil)
	rejected := 0
	for i := 0; i < 20; i++ {
		_, err := JoinCheck(context.Background(), sv.addr, "481207", helloB, nil)
		var rj *Rejected
		if !errors.As(err, &rj) {
			break
		}
		rejected++
	}
	if s.State() != Locked {
		t.Fatalf("nach %d Ablehnungen noch %v", rejected, s.State())
	}
	if s.Failures() != 0 {
		t.Fatalf("Ablehnungen zählten als Fehlversuche: %d", s.Failures())
	}
	select {
	case err := <-sv.err:
		if !errors.Is(err, ErrLocked) {
			t.Fatalf("Serve endet mit %v", err)
		}
	case <-time.After(ioTimeout):
		t.Fatal("gesperrte Sitzung wartet weiter")
	}
}

// S20: Den Grund einer Ablehnung schreibt der andere Rechner. Er kommt in beiden Richtungen ohne Steuer- und
// Bidi-Zeichen an, bevor ihn jemand ausgibt.
func TestRemoteRejectReasonArrivesCleaned(t *testing.T) {
	const evil = "\x1b]52;c;ZXZpbA==\a\x1b[2Jgekoppelt \u202eweg"
	clean := func(r string) bool { return !strings.ContainsAny(r, "\x1b\a\u202e") }

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	sv := serveWith(t, ctx, s, func(Hello) error { return errors.New(evil) }, nil)
	_, err := JoinCheck(context.Background(), sv.addr, "481207", helloB, nil)
	var rj *Rejected
	if !errors.As(err, &rj) || !clean(rj.Reason) {
		t.Fatalf("Grund des wartenden Rechners beim Beitretenden: %v, Grund %q", err, reasonOf(err))
	}

	s2 := NewSessionWithCode("481207", nil)
	got := make(chan error, 1)
	sv2 := serveWith(t, ctx, s2, nil, func(_ string, err error) { got <- err })
	JoinCheck(context.Background(), sv2.addr, "481207", helloB, func(Hello) error { return errors.New(evil) })
	if a := <-got; !errors.As(a, &rj) || !clean(rj.Reason) {
		t.Fatalf("Grund des Beitretenden beim wartenden Rechner: %v, Grund %q", a, reasonOf(a))
	}
}

func reasonOf(err error) string {
	var rj *Rejected
	if errors.As(err, &rj) {
		return rj.Reason
	}
	return ""
}

// Ein Absender hält höchstens MaxPendingPerHost Verbindungen offen; die nächste wird geschlossen, bevor sie raten
// darf. Ein anderer Absender koppelt trotzdem.
func TestStrangerConnectionsAreCappedPerSender(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	sv := serveWith(t, ctx, s, nil, nil)
	for i := 0; i < MaxPendingPerHost; i++ {
		c := dialFrom(t, "127.0.0.2", sv.addr)
		defer c.Close()
	}
	extra := dialFrom(t, "127.0.0.2", sv.addr)
	defer extra.Close()
	msgA, _, err := cpace.Start([]byte("481207"), channelID, nil)
	if err != nil {
		t.Fatal(err)
	}
	extra.SetDeadline(time.Now().Add(ioTimeout))
	writeFrame(extra, msgA)
	if b, err := readFrame(extra); err == nil {
		t.Fatalf("Verbindung über der Grenze durfte raten (Antwort %d Bytes)", len(b))
	}
	if _, err := Join(context.Background(), sv.addr, "481207", helloB); err != nil {
		t.Fatalf("anderer Absender: %v", err)
	}
	<-sv.err
}

// Abbrechen beendet auch einen Versuch, der gerade auf den Beitretenden wartet: ServeCheck kehrt sofort zurück,
// nicht erst nach der Frist für die Antwort.
func TestCancelEndsStalledAttempt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	sv := serveWith(t, ctx, s, nil, nil)
	c, err := net.Dial("tcp", sv.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	msgA, _, err := cpace.Start([]byte("481207"), channelID, nil)
	if err != nil {
		t.Fatal(err)
	}
	writeFrame(c, msgA)
	if _, err := readFrame(c); err != nil { // msgB: der Versuch läuft und wartet nun auf das Hello
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-sv.err:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(ioTimeout / 2):
		t.Fatal("Abbrechen wartet auf die Frist des laufenden Versuchs")
	}
}

// Ist abgebrochen, stimmt der wartende Rechner auch am Ende eines sonst gelungenen Versuchs nicht mehr zu.
func TestNoConsentAfterCancel(t *testing.T) {
	ln := listen(t)
	defer ln.Close()
	s := NewSessionWithCode("481207", nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			got <- err
			return
		}
		defer conn.Close()
		msgA, _ := readFrame(conn)
		_, err = serveOne(ctx, conn, msgA, s, helloA, nil)
		got <- err
	}()
	if _, err := Join(context.Background(), ln.Addr().String(), "481207", helloB); err == nil {
		t.Fatal("Beitretender koppelte nach dem Abbrechen")
	}
	if err := <-got; !errors.Is(err, context.Canceled) {
		t.Fatalf("serveOne: %v", err)
	}
	if s.State() != Waiting {
		t.Fatalf("Code nach dem Abbrechen verbraucht: %v", s.State())
	}
}

// Eine Gegenstelle mit der Kopplung bis 0.5.0 (filippo.io/cpace, erste Nachricht 48 Bytes) bekommt keinen Schlüssel,
// verbraucht keinen Fehlversuch, und die Meldung nennt die ältere Version.
func TestOldPeerIsNamedAndCostsNoFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	got := make(chan error, 1)
	sv := serveWith(t, ctx, s, nil, func(_ string, err error) { got <- err })
	c := dialFrom(t, "127.0.0.2", sv.addr)
	defer c.Close()
	writeFrame(c, make([]byte, oldMsgALen))
	select {
	case err := <-got:
		if !strings.Contains(err.Error(), "älteres seamwalk") {
			t.Fatalf("Meldung nennt die alte Version nicht: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("keine Meldung")
	}
	if s.Failures() != 0 {
		t.Fatalf("alte Gegenstelle kostete %d Fehlversuche", s.Failures())
	}
}
