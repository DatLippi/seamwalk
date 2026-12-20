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
	if !srv.trackIfTrusted(b.Fingerprint, vorher) {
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
	if srv.trackIfTrusted(b.Fingerprint, danach) {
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
	for i := 0; i < MaxPending; i++ {
		if !s.takePending(fmt.Sprintf("192.0.2.%d/%d", i%250, i)) {
			t.Fatalf("Platz %d abgelehnt", i)
		}
	}
	if s.takePending("192.0.2.251") {
		t.Fatal("über der Gesamtgrenze angenommen")
	}
	s.freePending("192.0.2.0/0")
	if !s.takePending("192.0.2.251") {
		t.Fatal("freier Platz nicht wieder vergeben")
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
