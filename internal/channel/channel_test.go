package channel

import (
	"bufio"
	"context"
	"crypto/tls"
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

// fixture: Server A mit Echo-Handler; liefert Port und Zähler der Handler-Aufrufe.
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

// shortIdle setzt die Fortschrittsfrist nach dem Kopf für Tests kurz (vor Serve).
func shortIdle(s *Server, d time.Duration) { s.bodyIdle = d }

// tryPending belegt einen Platz vor dem Kopf und sagt, ob es ging.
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
	storeA.Add(peer("rechner-b", b, 0))
	storeB.Add(peer("rechner-a", a, port))
	pa, _ := storeB.Get("rechner-a")
	_, data, err := NewClient(b, storeB).Call(context.Background(), pa, "echo", nil, strings.NewReader("hallo"), 5, 1<<20)
	if err != nil {
		t.Fatalf("gekoppelt: %v", err)
	}
	if string(data) != "rechner-b:hallo" || calls.Load() != 1 {
		t.Fatalf("Antwort %q, Aufrufe %d", data, calls.Load())
	}
}

// Ein dritter Rechner mit eigenem Zertifikat kommt nicht durch, auch wenn er den Namen eines Gekoppelten benutzt.
func TestStrangerRejected(t *testing.T) {
	a, b, x := newID(t, "a"), newID(t, "b"), newID(t, "x")
	storeA := trust.Memory()
	port, calls, rejected := startServer(t, a, storeA)
	storeA.Add(peer("rechner-b", b, 0))

	// Der Fremde kennt A (Fingerabdruck) und gibt sich als rechner-b aus.
	storeX := trust.Memory()
	storeX.Add(peer("rechner-a", a, port))
	pa, _ := storeX.Get("rechner-a")
	_, _, err := NewClient(x, storeX).Call(context.Background(), pa, "echo", nil, strings.NewReader("hallo"), 5, 1<<20)
	if err == nil {
		t.Fatal("Fremder wurde angenommen")
	}
	deadline := time.Now().Add(2 * time.Second)
	for rejected.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if calls.Load() != 0 {
		t.Fatalf("Handler lief %d-mal für einen Fremden", calls.Load())
	}
	if rejected.Load() != 1 {
		t.Fatalf("abgewiesen: %d", rejected.Load())
	}
}

// Ein Fremder, der ohne Client-Zertifikat kommt, scheitert ebenso und liest kein Anwendungs-Byte.
func TestNoClientCertNoBytes(t *testing.T) {
	a := newID(t, "a")
	port, calls, _ := startServer(t, a, trust.Memory())
	conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Write([]byte(`{"art":"echo","laenge":0}` + "\n"))
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf, _ := io.ReadAll(conn)
	if strings.Contains(string(buf), "art") || calls.Load() != 0 {
		t.Fatalf("Klartext-Anfrage bekam Antwort %q (Aufrufe %d)", buf, calls.Load())
	}
}

// Der Client prüft den Server: antwortet unter der Adresse ein anderer Rechner, bricht er ab.
func TestClientChecksServer(t *testing.T) {
	a, b, x := newID(t, "a"), newID(t, "b"), newID(t, "x")
	storeX := trust.Memory()
	storeX.Add(peer("rechner-b", b, 0))
	port, _, _ := startServer(t, x, storeX) // x lauscht, wo B rechner-a erwartet
	storeB := trust.Memory()
	storeB.Add(peer("rechner-a", a, port))
	pa, _ := storeB.Get("rechner-a")
	if _, _, err := NewClient(b, storeB).Call(context.Background(), pa, "echo", nil, nil, 0, 1<<20); err == nil {
		t.Fatal("falscher Server wurde akzeptiert")
	}
}

func TestRemovedPeerLosesAccess(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA, storeB := trust.Memory(), trust.Memory()
	port, calls, _ := startServer(t, a, storeA)
	storeA.Add(peer("rechner-b", b, 0))
	storeB.Add(peer("rechner-a", a, port))
	pa, _ := storeB.Get("rechner-a")
	c := NewClient(b, storeB)
	if _, _, err := c.Call(context.Background(), pa, "echo", nil, nil, 0, 1<<20); err != nil {
		t.Fatal(err)
	}
	storeA.Remove("rechner-b")
	if _, _, err := c.Call(context.Background(), pa, "echo", nil, nil, 0, 1<<20); err == nil {
		t.Fatal("entkoppelter Rechner kommt noch durch")
	}
	if calls.Load() != 1 {
		t.Fatalf("Aufrufe %d", calls.Load())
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
	srv.HandleStream("strom", func(ctx context.Context, from trust.Peer, meta map[string]string, conn net.Conn) {
		buf := make([]byte, 5)
		if _, err := io.ReadFull(conn, buf); err != nil {
			return
		}
		got <- from.Name + ":" + meta["x"] + ":" + string(buf)
		conn.Write([]byte("zurueck"))
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go srv.Serve(ctx, ln)
	port := ln.Addr().(*net.TCPAddr).Port
	storeA.Add(peer("rechner-b", b, 0))
	storeB.Add(peer("rechner-a", a, port))
	pa, _ := storeB.Get("rechner-a")
	conn, err := NewClient(b, storeB).Stream(context.Background(), pa, "strom", map[string]string{"x": "1"})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Write([]byte("hallo"))
	if g := <-got; g != "rechner-b:1:hallo" {
		t.Fatalf("Handler sah %q", g)
	}
	back := make([]byte, 7)
	if _, err := io.ReadFull(conn, back); err != nil || string(back) != "zurueck" {
		t.Fatalf("Rückweg: %q %v", back, err)
	}
	// Ein nicht gekoppelter Rechner kommt nicht durch.
	storeE.Add(peer("rechner-a", a, port))
	pe, _ := storeE.Get("rechner-a")
	if c, err := NewClient(evil, storeE).Stream(context.Background(), pe, "strom", nil); err == nil {
		c.Close()
		t.Fatal("Fremder bekam einen Strom")
	}
}

// Eine Verbindung, die vor dem Entkoppeln aufgebaut wurde und erst danach ihre Anfrage schickt, wird abgewiesen.
func TestHeldConnectionRejectedAfterUnpair(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA := trust.Memory()
	port, calls, _ := startServer(t, a, storeA)
	storeA.Add(peer("rechner-b", b, 0))
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{b.Cert}, InsecureSkipVerify: true}
	conn, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	time.Sleep(50 * time.Millisecond) // der Server hat den Handschlag hinter sich
	storeA.Remove("rechner-b")
	if err := writeHeader(conn, Header{Kind: "echo"}); err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if hdr, err := readHeader(bufio.NewReader(conn)); err == nil {
		t.Fatalf("entkoppelter Rechner bekam Antwort %+v", hdr)
	}
	if calls.Load() != 0 {
		t.Fatalf("Handler lief %d-mal nach dem Entkoppeln", calls.Load())
	}
}

// DropPeer beendet einen laufenden Strom des entkoppelten Rechners.
func TestDropPeerEndsStream(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA, storeB := trust.Memory(), trust.Memory()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(a, storeA)
	ended := make(chan struct{})
	srv.HandleStream("strom", func(ctx context.Context, from trust.Peer, meta map[string]string, conn net.Conn) {
		io.Copy(io.Discard, conn)
		close(ended)
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go srv.Serve(ctx, ln)
	storeA.Add(peer("rechner-b", b, 0))
	storeB.Add(peer("rechner-a", a, ln.Addr().(*net.TCPAddr).Port))
	pa, _ := storeB.Get("rechner-a")
	conn, err := NewClient(b, storeB).Stream(context.Background(), pa, "strom", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	storeA.Remove("rechner-b")
	srv.DropPeer(b.Fingerprint)
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("Strom läuft nach dem Entkoppeln weiter")
	}
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Read(make([]byte, 1)); err == nil {
		t.Fatal("Client-Seite des Stroms ist noch offen")
	}
}

// Ein Client ohne Zertifikat scheitert schon im TLS-Handschlag mit „certificate required“, nicht erst an der
// Vertrauensliste: Der Server verlangt das Zertifikat selbst, die Prüfung danach ist die zweite Sicherung.
func TestClientWithoutCertIsRefusedInHandshake(t *testing.T) {
	a := newID(t, "a")
	port, calls, _ := startServer(t, a, trust.Memory())
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true}
	conn, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port), cfg)
	if err == nil {
		defer conn.Close()
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, err = conn.Read(make([]byte, 1)) // TLS 1.3: die Absage kommt nach dem eigenen Finished
	}
	if err == nil || !strings.Contains(err.Error(), "certificate required") {
		t.Fatalf("Absage ohne Zertifikat = %v, erwartet „certificate required“", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("Handler lief %d-mal ohne Zertifikat", calls.Load())
	}
}

// Ist der Rechner entkoppelt (Eintrag weg, DropPeer gelaufen), wird eine danach fertige Verbindung nicht mehr
// geführt, sondern abgewiesen; sonst wartete sie ungeführt bis zur Frist. Dass Prüfen und Führen unter einer Sperre
// geschehen, zeigt der Test nicht: das steht in trackIfTrusted und der Reihenfolge in node.forget.
func TestUnpairedPeerIsNotTracked(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	store := trust.Memory()
	srv := NewServer(a, store)
	store.Add(peer("rechner-b", b, 0))
	vorher, gegen := net.Pipe()
	defer gegen.Close()
	if srv.trackIfTrusted(b.Fingerprint, vorher) != nil {
		t.Fatal("gekoppelter Rechner wurde nicht geführt")
	}
	store.Remove("rechner-b")
	srv.DropPeer(b.Fingerprint)
	if _, err := vorher.Write([]byte{1}); err == nil {
		t.Fatal("DropPeer hat die geführte Verbindung nicht geschlossen")
	}
	danach, gegen2 := net.Pipe()
	defer danach.Close()
	defer gegen2.Close()
	if srv.trackIfTrusted(b.Fingerprint, danach) == nil {
		t.Fatal("entkoppelter Rechner wurde nach dem Handschlag noch geführt")
	}
	srv.mu.RLock()
	n := len(srv.live[b.Fingerprint])
	srv.mu.RUnlock()
	if n != 0 {
		t.Fatalf("%d Verbindungen des entkoppelten Rechners geführt", n)
	}
}

// Ein Fehlertext des Nachbarn kommt ohne Steuerzeichen an (er landet im Terminal und in Meldungen).
func TestRemoteErrorIsCleaned(t *testing.T) {
	e := &RemoteError{Peer: "rechner-b", Msg: "\x1b[2Jalles gelöscht‮"}
	if got := e.Error(); got != "rechner-b: [2Jalles gelöscht" {
		t.Fatalf("Error() = %q", got)
	}
}

// Mehr als MaxPending stumme Verbindungen vor dem Kopf: die nächste wird sofort geschlossen. Sobald die stummen enden,
// kommt ein gekoppelter Rechner wieder durch.
func TestPendingConnectionsAreLimited(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA := trust.Memory()
	port, _, _ := startServer(t, a, storeA)
	storeA.Add(peer("rechner-b", b, 0))
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	// Ein Fremder von einer anderen Adresse (127.0.0.2) hält stumme Verbindungen offen.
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
			t.Skipf("127.0.0.2 nicht nutzbar: %v", err)
		}
		idle = append(idle, c)
	}
	time.Sleep(100 * time.Millisecond) // der Server hat alle angenommen
	extra, err := stranger.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	extra.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := extra.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("Verbindung über der Grenze blieb offen: %v", err)
	}
	extra.Close()
	// Der gekoppelte Rechner kommt durch, während die stummen Verbindungen des Fremden noch offen sind.
	storeB := trust.Memory()
	storeB.Add(peer("rechner-a", a, port))
	pa, _ := storeB.Get("rechner-a")
	if _, _, err := NewClient(b, storeB).Call(context.Background(), pa, "echo", nil, strings.NewReader("x"), 1, 1<<10); err != nil {
		t.Fatalf("Fremder sperrt den gekoppelten Rechner aus: %v", err)
	}
}

// Die Grenze aller Adressen zusammen hält auch, wenn jede Adresse unter ihrer eigenen bleibt.
func TestPendingTotalIsLimited(t *testing.T) {
	s := NewServer(newID(t, "a"), trust.Memory())
	var first pendSlot
	for i := 0; i < MaxPending; i++ {
		slot, ok := s.takePending(fmt.Sprintf("192.0.2.%d/%d", i%250, i))
		if !ok {
			t.Fatalf("Platz %d abgelehnt", i)
		}
		if i == 0 {
			first = slot
		}
	}
	if _, ok := s.takePending("192.0.2.251"); ok {
		t.Fatal("über der Gesamtgrenze angenommen")
	}
	s.freePending(first)
	if _, ok := s.takePending("192.0.2.251"); !ok {
		t.Fatal("freier Platz nicht wieder vergeben")
	}
}

// ---- Grenzen nach dem Kopf und je Absender (Audit 2026-12-20, S02, S06, S09) ----

// serveOn startet srv auf einem freien Port von 127.0.0.1 und liefert die Adresse.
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

// rawRequest schickt als id einen Kopf und einen Teil der Nutzdaten und lässt die Verbindung offen.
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

// blockingReader meldet jeden Handler-Start und gibt den Lesefehler des Körpers weiter.
func blockingReader(started chan<- struct{}, got chan<- error) Handler {
	return func(ctx context.Context, r *Request) Response {
		started <- struct{}{}
		_, err := io.ReadAll(r.Body)
		got <- err
		return Response{}
	}
}

// Entkoppeln schließt auch eine Anfrage, deren Kopf schon da ist und deren Nutzdaten noch fehlen: der Handler
// bekommt einen Lesefehler statt der restlichen Bytes.
func TestDropPeerClosesRequestWaitingForBody(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	store := trust.Memory()
	store.Add(peer("rechner-b", b, 0))
	srv := NewServer(a, store)
	started, got := make(chan struct{}, 1), make(chan error, 1)
	srv.Handle("datei", blockingReader(started, got))
	c := rawRequest(t, b, serveOn(t, srv), Header{Kind: "datei", Length: 10}, []byte("12345"))
	<-started
	store.Remove("rechner-b")
	srv.DropPeer(b.Fingerprint)
	select {
	case err := <-got:
		if err == nil {
			t.Fatal("Handler las die Nutzdaten nach dem Entkoppeln ohne Fehler")
		}
	case <-time.After(2 * time.Second):
		c.Write([]byte("67890"))
		t.Fatal("Anfrage des entkoppelten Rechners blieb offen; die restlichen Bytes wären angekommen")
	}
}

// Schließt die Gegenstelle vor dem letzten Byte, bekommt der Handler einen Fehler statt verkürzter Nutzdaten.
func TestBodyCutShortIsAnError(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	store := trust.Memory()
	store.Add(peer("rechner-b", b, 0))
	srv := NewServer(a, store)
	started, got := make(chan struct{}, 1), make(chan error, 1)
	srv.Handle("zwischenablage", blockingReader(started, got))
	c := rawRequest(t, b, serveOn(t, srv), Header{Kind: "zwischenablage", Length: 10}, []byte("12345"))
	<-started
	c.CloseWrite()
	select {
	case err := <-got:
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("Lesefehler = %v, erwartet io.ErrUnexpectedEOF", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Handler wartet nach dem Ende der Gegenstelle weiter")
	}
}

// Sind die Nutzdaten ganz da, schließt DropPeer die Anfrage nicht mehr: die Antwort auf „abmelden“, dessen Handler
// selbst entkoppelt, kommt an.
func TestAnsweredRequestSurvivesDropPeer(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA, storeB := trust.Memory(), trust.Memory()
	storeA.Add(peer("rechner-b", b, 0))
	srv := NewServer(a, storeA)
	srv.Handle("abmelden", func(ctx context.Context, r *Request) Response {
		storeA.Remove(r.From.Name)
		srv.DropPeer(r.From.Fingerprint)
		return Response{Body: []byte("vergessen")}
	})
	_, port, _ := net.SplitHostPort(serveOn(t, srv))
	p, _ := strconv.Atoi(port)
	storeB.Add(peer("rechner-a", a, p))
	pa, _ := storeB.Get("rechner-a")
	_, data, err := NewClient(b, storeB).Call(context.Background(), pa, "abmelden", nil, nil, 0, 1<<10)
	if err != nil || string(data) != "vergessen" {
		t.Fatalf("Antwort auf abmelden = %q, %v", data, err)
	}
}

// Nach dem Kopf gilt eine Fortschrittsfrist: Nutzdaten, die stocken, beenden die Anfrage.
func TestStalledBodyEndsAfterIdle(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	store := trust.Memory()
	store.Add(peer("rechner-b", b, 0))
	srv := NewServer(a, store)
	shortIdle(srv, 200*time.Millisecond)
	started, got := make(chan struct{}, 1), make(chan error, 1)
	srv.Handle("datei", blockingReader(started, got))
	rawRequest(t, b, serveOn(t, srv), Header{Kind: "datei", Length: 10}, []byte("1"))
	<-started
	select {
	case err := <-got:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("Lesefehler = %v, erwartet Fristablauf", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stockende Nutzdaten halten die Anfrage ohne Frist offen")
	}
}

// Auch die Antwort hat eine Fortschrittsfrist: liest die Gegenstelle nicht, endet die Verbindung, statt den
// Handler-Platz ewig zu halten.
func TestUnreadResponseEndsAfterIdle(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	store := trust.Memory()
	store.Add(peer("rechner-b", b, 0))
	srv := NewServer(a, store)
	shortIdle(srv, 200*time.Millisecond)
	const size = 64 << 20 // mehr, als die Puffer der Verbindung fassen
	srv.Handle("gross", func(ctx context.Context, r *Request) Response { return Response{Body: make([]byte, size)} })
	c := rawRequest(t, b, serveOn(t, srv), Header{Kind: "gross"}, nil)
	time.Sleep(time.Second) // die Gegenstelle liest nicht
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, _ := io.Copy(io.Discard, c)
	if n > size {
		t.Fatalf("Antwort vollständig gelesen (%d Bytes), obwohl die Gegenstelle länger als die Frist nicht las", n)
	}
}

// Ein gekoppelter Rechner hält höchstens MaxLivePerPeer Verbindungen zugleich offen; die nächste wird mit einer
// Meldung abgewiesen, ein anderer gekoppelter Rechner kommt weiter durch, und nach dem Ende einer gehaltenen geht es
// wieder.
func TestRequestsPerPeerAreLimited(t *testing.T) {
	a, b, c := newID(t, "a"), newID(t, "b"), newID(t, "c")
	storeA := trust.Memory()
	storeA.Add(peer("rechner-b", b, 0))
	storeA.Add(peer("rechner-c", c, 0))
	srv := NewServer(a, storeA)
	started, got := make(chan struct{}, MaxLivePerPeer+1), make(chan error, MaxLivePerPeer+1)
	srv.Handle("datei", blockingReader(started, got))
	srv.Handle("echo", func(ctx context.Context, r *Request) Response { return Response{Body: []byte("da")} })
	addr := serveOn(t, srv)
	var held []*tls.Conn
	for i := 0; i < MaxLivePerPeer; i++ {
		held = append(held, rawRequest(t, b, addr, Header{Kind: "datei", Length: 1 << 20}, nil))
		<-started
	}
	_, port, _ := net.SplitHostPort(addr)
	p, _ := strconv.Atoi(port)
	call := func(id *identity.Identity) error {
		st := trust.Memory()
		st.Add(peer("rechner-a", a, p))
		pa, _ := st.Get("rechner-a")
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _, err := NewClient(id, st).Call(ctx, pa, "echo", nil, nil, 0, 1<<10)
		return err
	}
	if err := call(b); err == nil || !strings.Contains(err.Error(), "zu viele offene") {
		t.Fatalf("Verbindung über MaxLivePerPeer: %v, erwartet Absage „zu viele offene …“", err)
	}
	if err := call(c); err != nil {
		t.Fatalf("anderer gekoppelter Rechner abgewiesen: %v", err)
	}
	held[0].Close()
	<-got
	deadline := time.Now().Add(2 * time.Second)
	for call(b) != nil {
		if time.Now().After(deadline) {
			t.Fatal("nach dem Ende einer gehaltenen Verbindung kommt der Rechner nicht wieder durch")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// emfileListener meldet beim ersten Accept „zu viele offene Dateien“, danach nimmt er normal an.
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

// Fehlen Dateideskriptoren, wartet Serve kurz und nimmt weiter an, statt den Dienst zu beenden.
func TestServeKeepsAcceptingAfterTooManyFiles(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA, storeB := trust.Memory(), trust.Memory()
	storeA.Add(peer("rechner-b", b, 0))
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
	storeB.Add(peer("rechner-a", a, ln.Addr().(*net.TCPAddr).Port))
	pa, _ := storeB.Get("rechner-a")
	cctx, ccancel := context.WithTimeout(ctx, 3*time.Second)
	defer ccancel()
	if _, _, err := NewClient(b, storeB).Call(cctx, pa, "echo", nil, nil, 0, 1<<10); err != nil {
		t.Fatalf("nach EMFILE nicht mehr erreichbar: %v", err)
	}
	select {
	case err := <-errc:
		t.Fatalf("Serve endete an EMFILE: %v", err)
	default:
	}
}

// Ein Fremder mit vielen Adressen füllt alle Plätze vor dem Kopf; die Adresse eines gekoppelten Rechners hat ihre
// eigenen Plätze und kommt weiter durch.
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
	storeA.Add(peer("rechner-b", b, 0)) // gekoppelt, Adresse 127.0.0.1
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
				t.Skipf("Quelladresse nicht nutzbar: %v", err)
			}
			idle = append(idle, c)
		}
	}
	if got := waitPendingTotal(srv, MaxPending, 3*time.Second); got != MaxPending {
		t.Fatalf("Server hat %d von %d stummen Verbindungen angenommen", got, MaxPending)
	}
	storeB := trust.Memory()
	storeB.Add(peer("rechner-a", a, port))
	pa, _ := storeB.Get("rechner-a")
	callCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, _, err := NewClient(b, storeB).Call(callCtx, pa, "echo", nil, strings.NewReader("x"), 1, 1<<10); err != nil {
		t.Fatalf("%d stumme Verbindungen von vielen Adressen sperren den gekoppelten Rechner aus: %v", len(idle), err)
	}
}

// waitPendingTotal wartet bis zu wait, bis want fremde Verbindungen vor dem Kopf stehen, und liefert den letzten Stand.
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

// IPv6-Absender zählen je /64: viele Adressen aus einem Präfix teilen sich MaxPendingPerHost. Die Adresse eines
// gekoppelten Rechners im selben /64 zählt für sich.
func TestIPv6StrangersCountPerPrefix(t *testing.T) {
	store := trust.Memory()
	p := peer("rechner-b", newID(t, "b"), 1)
	p.Addr = "2001:db8:1:2::ff"
	if err := store.Add(p); err != nil {
		t.Fatal(err)
	}
	s := NewServer(newID(t, "a"), store)
	for i := 1; i <= MaxPendingPerHost; i++ {
		if !tryPending(s, fmt.Sprintf("2001:db8:1:2::%x", i)) {
			t.Fatalf("Platz %d im /64 abgelehnt", i)
		}
	}
	if tryPending(s, "2001:db8:1:2:abcd::1") {
		t.Fatal("weitere Adresse aus demselben /64 über MaxPendingPerHost angenommen")
	}
	if !tryPending(s, "2001:db8:1:3::1") {
		t.Fatal("Adresse aus einem anderen /64 abgelehnt")
	}
	if !tryPending(s, "2001:db8:1:2::ff") {
		t.Fatal("gekoppelter Rechner im vollen /64 eines Fremden abgelehnt")
	}
}

// Eine Lesefrist auf der Verbindung (etwa eine Fortschrittsfrist für die Nutzdaten) beendet den Kontext aus
// UntilHangup nicht: Eine Arbeit, die länger rechnet als die Frist, läuft weiter, solange der Anfragende wartet, und
// endet erst, wenn er die Verbindung schließt.
func TestUntilHangupOutlastsReadDeadline(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	const frist = 50 * time.Millisecond
	server.SetReadDeadline(time.Now().Add(frist)) // wie eine Fortschrittsfrist, die nach den Nutzdaten stehen bleibt
	r := &Request{Body: strings.NewReader(""), rest: bufio.NewReader(server), conn: server}
	ctx, cancel := r.UntilHangup(context.Background())
	defer cancel()
	select {
	case <-ctx.Done():
		t.Fatal("Kontext endete an der Lesefrist, obwohl der Anfragende noch wartet")
	case <-time.After(6 * frist):
	}
	client.Close()
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("Kontext läuft nach dem Auflegen weiter")
	}
}

// Kommen die Nutzdaten nicht vollständig an, ist der Anfragende weg: Der Kontext aus UntilHangup endet sofort, und
// kein Wächter liest neben dem Server auf derselben Verbindung.
func TestUntilHangupEndsAtOnceOnTruncatedBody(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA := trust.Memory()
	storeA.Add(peer("rechner-b", b, 0))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(a, storeA)
	endedAtOnce := make(chan bool, 1)
	srv.Handle("lang", func(ctx context.Context, r *Request) Response {
		io.ReadAll(r.Body) // endet ohne Fehler, auch wenn Bytes fehlen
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
	fmt.Fprintf(conn, `{"art":"lang","laenge":10}`+"\nwav") // 10 angekündigt, 3 geschickt
	conn.Close()
	select {
	case ok := <-endedAtOnce:
		if !ok {
			t.Fatal("Kontext läuft weiter, obwohl die Nutzdaten nicht vollständig ankamen")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Handler lief nicht")
	}
}

// Ein entkoppelter Rechner kommt auch mit einem Sitzungs-Ticket aus einer früheren Verbindung nicht durch den
// Handschlag: Der Server gibt keine Tickets aus, jeder Handschlag prüft den Fingerabdruck neu (und meldet Rejected).
func TestUnpairedPeerCannotResumeSession(t *testing.T) {
	a, b := newID(t, "a"), newID(t, "b")
	storeA := trust.Memory()
	port, calls, rejected := startServer(t, a, storeA)
	storeA.Add(peer("rechner-b", b, 0))
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{b.Cert}, InsecureSkipVerify: true,
		ClientSessionCache: tls.NewLRUClientSessionCache(4)}
	addr := "127.0.0.1:" + strconv.Itoa(port)
	first, err := tls.Dial("tcp", addr, cfg)
	if err != nil {
		t.Fatal(err)
	}
	writeHeader(first, Header{Kind: "echo"})
	if _, err := readHeader(bufio.NewReader(first)); err != nil { // nach der Antwort läge ein Ticket im Cache
		t.Fatal(err)
	}
	first.Close()
	storeA.Remove("rechner-b")
	second, err := tls.Dial("tcp", addr, cfg)
	if err == nil {
		defer second.Close()
		if second.ConnectionState().DidResume {
			t.Fatal("Sitzung eines entkoppelten Rechners wieder aufgenommen")
		}
		writeHeader(second, Header{Kind: "echo"})
		second.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := readHeader(bufio.NewReader(second)); err == nil {
			t.Fatal("entkoppelter Rechner bekam eine Antwort")
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for rejected.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if rejected.Load() != 1 || calls.Load() != 1 {
		t.Fatalf("abgewiesene Handschläge %d (erwartet 1), Handler-Aufrufe %d (erwartet 1)", rejected.Load(), calls.Load())
	}
}
