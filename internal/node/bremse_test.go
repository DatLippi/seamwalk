package node

// Tests der Bremsen (bremse.go), des Neulesens der Vertrauensliste im Takt und der Prüfung von Funden im Netz.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/desktop"
	"github.com/datlippi/seamwalk/internal/discovery"
	"github.com/datlippi/seamwalk/internal/identity"
	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/trust"
)

// call schickt eine Anfrage von from an den Nachbarn to über den eigenen Kanal.
func call(t *testing.T, from *testNode, to, kind string, meta map[string]string, body io.Reader, length int64) (channel.Header, error) {
	t.Helper()
	p, ok := from.n.store.Get(to)
	if !ok {
		t.Fatalf("%s kennt %s nicht", from.cfg.Name, to)
	}
	h, _, err := channel.NewClient(from.id, from.n.store).Call(context.Background(), p, kind, meta, body, length, 1<<20)
	return h, err
}

// shiftClock lässt die Uhr der Bremsen von x um die Zeit in shift vorgehen.
func shiftClock(x *testNode, shift *atomic.Int64) {
	x.n.brakes.mu.Lock()
	x.n.brakes.now = func() time.Time { return time.Now().Add(time.Duration(shift.Load())) }
	x.n.brakes.mu.Unlock()
}

// Eine Flut von „sperren“ eines Nachbarn startet den Sperr-Befehl einmal je LockEvery, nicht bei jeder Anfrage.
func TestLockRequestsPerPeerAreRateLimited(t *testing.T) {
	a := start(t, "rechner-a", false, nil, nil)
	b := start(t, "rechner-b", true, nil, nil)
	link(a, b, trust.Left)
	var shift atomic.Int64
	shiftClock(a, &shift)
	refused := 0
	for range 20 {
		if _, err := call(t, b, "rechner-a", "sperren", nil, nil, 0); err != nil {
			refused++
		}
	}
	if got := a.desk.LockCount(); got != 1 || refused != 19 {
		t.Fatalf("20 Anfragen: %d-mal gesperrt, %d abgelehnt (erwartet 1 und 19)", got, refused)
	}
	shift.Store(int64(LockEvery))
	if _, err := call(t, b, "rechner-a", "sperren", nil, nil, 0); err != nil || a.desk.LockCount() != 2 {
		t.Fatalf("nach LockEvery: %v, %d-mal gesperrt", err, a.desk.LockCount())
	}
}

// startOnDisk ist start mit einer Vertrauensliste auf der Platte (peers.json in dir) und dem Takt every für pingLoop.
func startOnDisk(t *testing.T, name string, every time.Duration) (*testNode, string) {
	t.Helper()
	dir := t.TempDir()
	id, err := identity.LoadOrCreate(dir, name)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default(name)
	cfg.Port = ln.Addr().(*net.TCPAddr).Port
	cfg.Downloads = filepath.Join(dir, "dl")
	store, err := trust.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	desk := desktop.NewFake(name)
	in := input.NewFake()
	n, err := New(Options{Cfg: cfg, ID: id, Store: store, Desk: desk.Desktop(), Input: in, TempDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	n.pingEvery = every
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go n.Run(ctx, ln)
	<-n.firstPing
	return &testNode{n: n, desk: desk, in: in, id: id, port: cfg.Port, cfg: cfg, stop: cancel}, dir
}

// Wechselnde Angaben im Ping (Port, Platz) schreiben peers.json höchstens einmal je PingLearnEvery neu; die letzte
// Angabe kommt mit dem ersten Ping danach.
func TestPingChangesAreStoredAtMostOncePerInterval(t *testing.T) {
	a, dir := startOnDisk(t, "rechner-a", time.Hour)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	var shift atomic.Int64
	shiftClock(a, &shift)
	inode := func() uint64 {
		fi, err := os.Stat(filepath.Join(dir, "peers.json"))
		if err != nil {
			t.Fatal(err)
		}
		return fi.Sys().(*syscall.Stat_t).Ino
	}
	ping := func(i int) {
		meta := b.n.pingMeta("rechner-a")
		meta["platz"] = strconv.FormatBool(i%2 == 0)
		meta["port"] = strconv.Itoa(20000 + i)
		if _, err := call(t, b, "rechner-a", "ping", meta, nil, 0); err != nil {
			t.Fatal(err)
		}
	}
	writes, last := 0, inode()
	for i := range 50 {
		ping(i)
		if v := inode(); v != last {
			writes, last = writes+1, v
		}
	}
	if writes != 1 {
		t.Fatalf("50 Pings mit wechselnden Angaben schrieben peers.json %d-mal (erwartet 1)", writes)
	}
	shift.Store(int64(PingLearnEvery))
	ping(51)
	if p, _ := a.n.store.Get("rechner-b"); p.Port != 20051 || p.Seat || inode() == last {
		t.Fatalf("nach PingLearnEvery nicht übernommen: Port %d, Platz %v", p.Port, p.Seat)
	}
}

// Viele Dateien eines Nachbarn kurz hintereinander bringen eine Meldung und am Ende des Fensters eine
// Zusammenfassung, nicht eine Meldung je Datei.
func TestFileNotificationsPerPeerAreCombined(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	a.n.brakes.mu.Lock()
	a.n.brakes.fileEvery = time.Hour // das Fenster schließt der Test selbst
	a.n.brakes.mu.Unlock()
	fileNotes := func() []string {
		var out []string
		for _, s := range a.desk.Notices() {
			if strings.HasPrefix(s, "Datei") {
				out = append(out, s)
			}
		}
		return out
	}
	for i := range 5 {
		if _, err := call(t, b, "rechner-a", "datei", map[string]string{"name": "teil-" + strconv.Itoa(i) + ".txt"}, strings.NewReader("x"), 1); err != nil {
			t.Fatal(err)
		}
	}
	if got := fileNotes(); len(got) != 1 || got[0] != "Datei von rechner-b: teil-0.txt" {
		t.Fatalf("Meldungen nach 5 Dateien: %q", got)
	}
	a.n.flushFileNotes("rechner-b")
	if got := fileNotes(); len(got) != 2 || got[1] != "Dateien von rechner-b: 4 weitere Dateien" {
		t.Fatalf("Meldungen nach dem Fenster: %q", got)
	}
	if _, err := call(t, b, "rechner-a", "datei", map[string]string{"name": "neu.txt"}, strings.NewReader("x"), 1); err != nil {
		t.Fatal(err)
	}
	if got := fileNotes(); len(got) != 3 || got[2] != "Datei von rechner-b: neu.txt" {
		t.Fatalf("nach dem Fenster kommt die nächste Datei sofort: %q", got)
	}
}

// syncBuffer ist ein Puffer für das Protokoll, den mehrere Goroutinen beschreiben dürfen.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) lines() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Split(strings.TrimSpace(s.b.String()), "\n")
}

// Abgewiesene Handschläge schreiben je Absender höchstens eine Zeile je RejectLogEvery, mit der Zahl der gedrosselten
// Versuche in der nächsten; ein Fremder mit vielen Adressen bringt höchstens rejectLogHosts+1 Zeilen.
func TestRejectedHandshakesAreLoggedThrottled(t *testing.T) {
	id, err := identity.LoadOrCreate(t.TempDir(), "rechner-a")
	if err != nil {
		t.Fatal(err)
	}
	var out syncBuffer
	n, err := New(Options{Cfg: config.Default("rechner-a"), ID: id, Store: trust.Memory(), Log: log.New(&out, "", 0), TempDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var shift atomic.Int64
	shiftClock(&testNode{n: n}, &shift)
	bad := errors.New("tls: kein Zertifikat")
	for i := range 1000 {
		n.server.Rejected("192.0.2.7:"+strconv.Itoa(40000+i), bad)
	}
	if got := out.lines(); len(got) != 1 {
		t.Fatalf("1000 Abweisungen von einer Adresse: %d Zeilen", len(got))
	}
	shift.Store(int64(RejectLogEvery))
	n.server.Rejected("192.0.2.7:39999", bad)
	if got := out.lines(); len(got) != 2 || !strings.Contains(got[1], "999 weitere von dort") {
		t.Fatalf("Zeile nach RejectLogEvery: %q", got)
	}
	before := len(out.lines())
	for i := range 5000 {
		n.server.Rejected(net.JoinHostPort("2001:db8:"+strconv.FormatInt(int64(i), 16)+"::1", "1"), bad)
	}
	if got := len(out.lines()) - before; got > rejectLogHosts+1 {
		t.Fatalf("5000 Absender: %d Zeilen (höchstens %d)", got, rejectLogHosts+1)
	}
}

// Entkoppelt ein Befehl einen Nachbarn und kommt sein `neuladen` beim Dienst nicht an, liest der Dienst die
// Vertrauensliste im nächsten Takt neu: Der Nachbar kommt danach nicht mehr herein.
func TestServiceNoticesUnpairWithoutReload(t *testing.T) {
	a, dir := startOnDisk(t, "rechner-a", 20*time.Millisecond)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	if _, err := call(t, b, "rechner-a", "ping", nil, nil, 0); err != nil {
		t.Fatalf("gekoppelt: %v", err)
	}
	cmdStore, err := trust.Open(dir) // `seamwalk entkoppeln` in einem eigenen Prozess
	if err != nil {
		t.Fatal(err)
	}
	if err := cmdStore.Remove("rechner-b"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "Dienst vergisst rechner-b", func() bool {
		_, still := a.n.store.Get("rechner-b")
		return !still
	})
	if _, err := call(t, b, "rechner-a", "ping", nil, nil, 0); err == nil {
		t.Fatal("entkoppelter Rechner kommt ohne neuladen weiter herein")
	}
}

// Falsche mDNS-Einträge unter dem Namen eines Nachbarn verdrängen den echten nicht: noteMiss speichert nur den Fund,
// der mit dem gespeicherten Fingerabdruck antwortet, gleich an welcher Stelle er steht.
func TestFakeMdnsEntriesDoNotHideRealAddress(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil) // lauscht auf 127.0.0.1
	link(a, b, trust.Left)
	// Fälschung: ein anderer seamwalk-Rechner auf 127.0.0.2 unter demselben Port, mit eigenem Zertifikat.
	fake, err := identity.LoadOrCreate(t.TempDir(), "rechner-b")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.2", strconv.Itoa(b.port)))
	if err != nil {
		t.Skipf("127.0.0.2 nicht verfügbar: %v", err)
	}
	fakeStore := trust.Memory()
	fakeStore.Add(trust.Peer{Name: "rechner-a", Fingerprint: a.id.Fingerprint, Addr: "127.0.0.1", Port: a.port})
	srv := channel.NewServer(fake, fakeStore)
	srv.Handle("ping", func(context.Context, *channel.Request) channel.Response { return channel.Response{} })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.Serve(ctx, ln)
	if err := a.n.store.Update("rechner-b", func(p *trust.Peer) { p.Addr = "127.0.0.9" }); err != nil { // alte Adresse, dort ist niemand
		t.Fatal(err)
	}
	a.n.resolve = func(context.Context) ([]discovery.Found, error) {
		return []discovery.Found{
			{Name: "rechner-b", Addr: "127.0.0.2", Source: "mdns"}, // antwortet mit falschem Zertifikat
			{Name: "rechner-b", Addr: "127.0.0.3", Source: "mdns"}, // antwortet gar nicht
			{Name: "rechner-b", Addr: "127.0.0.1", Source: "mdns"}, // der echte Rechner
		}, nil
	}
	p, _ := a.n.store.Get("rechner-b")
	for range 3 {
		a.n.noteMiss(context.Background(), p, true)
	}
	if q, _ := a.n.store.Get("rechner-b"); q.Addr != "127.0.0.1" {
		t.Fatalf("gespeichert: %s, erwartet die echte Adresse 127.0.0.1", q.Addr)
	}
}
