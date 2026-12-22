package node

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/visit"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/desktop"
	"github.com/datlippi/seamwalk/internal/dictation"
	"github.com/datlippi/seamwalk/internal/discovery"
	"github.com/datlippi/seamwalk/internal/identity"
	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/trust"
)

func TestSafeName(t *testing.T) {
	cases := map[string]string{
		"bericht.pdf":            "bericht.pdf",
		"../../.bashrc":          ".bashrc",
		"/etc/passwd":            "passwd",
		"..":                     "",
		".":                      "",
		"...":                    "",
		"a/..":                   "",
		"":                       "",
		"a\\..\\..\\b.txt":       "b.txt",
		"zeile\nzwei.txt":        "zeilezwei.txt",
		"  leer am rand.txt  ":   "leer am rand.txt",
		"Urlaub 2026 (1).jpg":    "Urlaub 2026 (1).jpg",
		"-u critical\nzwei.txt":  "u criticalzwei.txt",
		"--":                     "",
		strings.Repeat("x", 300): strings.Repeat("x", 200),
	}
	for in, want := range cases {
		if got := SafeName(in); got != want {
			t.Errorf("SafeName(%q) = %q, erwartet %q", in, got, want)
		}
	}
}

type testNode struct {
	n    *Node
	desk *desktop.Fake
	in   *input.Fake
	id   *identity.Identity
	port int
	cfg  config.Config
	stop context.CancelFunc // beendet den Dienst
}

// edgeKind liefert, was der Randstreifen an side gerade tut.
func (tn *testNode) edgeKind(side input.Side) input.EdgeKind {
	tn.in.Lock()
	defer tn.in.Unlock()
	return tn.in.Edges[side]
}

func start(t *testing.T, name string, seat bool, backend dictation.Backend, mut func(*config.Config)) *testNode {
	t.Helper()
	return startWith(t, name, seat, backend, mut, trust.Memory())
}

// startWith ist start mit eigener Vertrauensliste (etwa aus einer peers.json).
func startWith(t *testing.T, name string, seat bool, backend dictation.Backend, mut func(*config.Config), store *trust.Store) *testNode {
	t.Helper()
	return startPrepared(t, name, seat, backend, mut, store, nil)
}

// startQuiet starts a node that pings only when the test calls PingAll: no ticker round and no round kicked by a
// changed net report (kickNet). For tests that follow the exact order of pings.
func startQuiet(t *testing.T, name string, seat bool) *testNode {
	t.Helper()
	return startPrepared(t, name, seat, nil, nil, trust.Memory(), func(n *Node) {
		n.pingEvery = time.Hour
		n.netKick = nil // kickNet's send falls to default, pingLoop never receives
	})
}

// startPrepared is startWith with prep, which may change the node before Run starts.
func startPrepared(t *testing.T, name string, seat bool, backend dictation.Backend, mut func(*config.Config), store *trust.Store, prep func(*Node)) *testNode {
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
	cfg.Seat = seat
	cfg.Downloads = filepath.Join(dir, "dl")
	if mut != nil {
		mut(&cfg)
	}
	desk := desktop.NewFake(name)
	in := input.NewFake()
	tn := &testNode{desk: desk, in: in, id: id, port: cfg.Port, cfg: cfg}
	n, err := New(Options{Cfg: cfg, ID: id, Store: store, Desk: desk.Desktop(), Input: in, Backend: backend, TempDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	tn.stop = cancel
	tn.n = n
	if prep != nil {
		prep(n)
	}
	go n.Run(ctx, ln)
	// Die erste Ping-Runde von Run läuft sofort; erst danach legen Tests Nachbarn an, sonst pingt sie neben ihnen.
	select {
	case <-n.firstPing:
	case <-time.After(5 * time.Second):
		t.Fatal("erste Ping-Runde kam nicht")
	}
	return tn
}

func link(a, b *testNode, sideOfBFromA trust.Side) {
	a.n.store.Add(trust.Peer{Name: b.cfg.Name, Fingerprint: b.id.Fingerprint, Addr: "127.0.0.1", Port: b.port, Side: sideOfBFromA, Seat: b.cfg.Seat})
	b.n.store.Add(trust.Peer{Name: a.cfg.Name, Fingerprint: a.id.Fingerprint, Addr: "127.0.0.1", Port: a.port, Side: sideOfBFromA.Opposite(), Seat: a.cfg.Seat})
}

// up lässt beide Knoten einmal pingen, damit sie sich als erreichbar kennen (erst dann öffnen sich Kanten).
func up(a, b *testNode) {
	a.n.PingAll(context.Background())
	b.n.PingAll(context.Background())
}

func TestFileStaysInDownloadDir(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	p, _ := b.n.store.Get("rechner-a")
	for _, name := range []string{"../../flucht.txt", "/tmp/absolut.txt", ".."} {
		hdr, _, err := channel.NewClient(b.id, b.n.store).Call(context.Background(), p, "datei",
			map[string]string{"name": name}, strings.NewReader("x"), 1, 1<<10)
		if name == ".." {
			if err == nil {
				t.Fatal("'..' als Dateiname angenommen")
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		rel, err := filepath.Rel(a.cfg.DownloadDir(), hdr.Meta["pfad"])
		if err != nil || strings.HasPrefix(rel, "..") || strings.Contains(rel, "/") {
			t.Fatalf("%s landete in %s", name, hdr.Meta["pfad"])
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(a.cfg.DownloadDir()), "flucht.txt")); err == nil {
		t.Fatal("Datei außerhalb des Zielordners")
	}
}

func TestFileTruncatedIsRemoved(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	p, _ := b.n.store.Get("rechner-a")
	// Länge 100 angekündigt, nur 10 Bytes geliefert: der Client bricht ab, der Server darf nichts liegen lassen.
	channel.NewClient(b.id, b.n.store).Call(context.Background(), p, "datei",
		map[string]string{"name": "halb.bin"}, io.LimitReader(strings.NewReader(strings.Repeat("x", 100)), 10), 100, 1<<10)
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(a.cfg.DownloadDir(), "halb.bin")); err == nil {
		t.Fatal("unvollständige Datei liegt im Zielordner")
	}
}

// Liefern die Nutzdaten weniger Bytes als angekündigt, ohne dass der Leser einen Fehler meldet, bleibt trotzdem
// nichts liegen: handleFile vergleicht selbst mit der Länge und verlässt sich nicht nur auf die Kanal-Schicht.
func TestFileShorterThanAnnouncedIsRemoved(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	from, _ := a.n.store.Get("rechner-b")
	r := &channel.Request{
		Header: channel.Header{Kind: "datei", Meta: map[string]string{"name": "kurz.bin"}, Length: 100},
		From:   from,
		Body:   strings.NewReader(strings.Repeat("x", 10)), // endet sauber nach 10 Bytes
	}
	if resp := a.n.handleFile(context.Background(), r); resp.Err == nil {
		t.Fatal("zu kurze Datei angenommen")
	}
	if _, err := os.Stat(filepath.Join(a.cfg.DownloadDir(), "kurz.bin")); err == nil {
		t.Fatal("zu kurze Datei liegt im Zielordner")
	}
}

func TestDictationFallsBackWhenServerDown(t *testing.T) {
	b := start(t, "rechner-b", false, dictation.Fake{}, func(c *config.Config) { c.Dictation.Server = "rechner-a" })
	// rechner-a ist gekoppelt, aber nicht erreichbar.
	other, _ := identity.LoadOrCreate(t.TempDir(), "a")
	b.n.store.Add(trust.Peer{Name: "rechner-a", Fingerprint: other.Fingerprint, Addr: "127.0.0.1", Port: 1, Side: trust.Right, Seat: true})
	b.desk.Speech = "lokal verstanden"
	ctx := context.Background()
	if _, err := b.n.ToggleDictation(ctx); err != nil {
		t.Fatal(err)
	}
	res, err := b.n.ToggleDictation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Fallback || res.Text != "lokal verstanden" || res.Server != "rechner-b" {
		t.Fatalf("%+v", res)
	}
	if typed := b.desk.TypedText(); len(typed) != 1 || typed[0] != "lokal verstanden" {
		t.Fatalf("eingefügt: %q", typed)
	}
	if len(b.desk.Notes) == 0 {
		t.Fatal("keine Benachrichtigung über den Rückfall")
	}
}

// Lehnt der Transkriptions-Rechner ab (er hat geantwortet, etwa mit voller Warteschlange oder ohne Backend), sagt der
// Hinweis das und nicht „nicht erreichbar“.
func TestRefusedRemoteTranscriptionIsNamedInNote(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, dictation.Fake{}, func(c *config.Config) { c.Dictation.Server = "rechner-a" })
	link(a, b, trust.Left)
	b.desk.Speech = "lokal verstanden"
	ctx := context.Background()
	if _, err := b.n.ToggleDictation(ctx); err != nil {
		t.Fatal(err)
	}
	res, err := b.n.ToggleDictation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Fallback || res.Text != "lokal verstanden" {
		t.Fatalf("%+v", res)
	}
	if !strings.Contains(res.Note, "rechner-a hat abgelehnt") || !strings.Contains(res.Note, "Backend") || strings.Contains(res.Note, "nicht erreichbar") {
		t.Fatalf("Hinweis: %q", res.Note)
	}
}

// Der Text eines Transkriptions-Rechners wird hier nur als eine Zeile ohne Steuerzeichen getippt: Ein Nachbar kann
// über das Diktat kein Enter und keine Terminal-Steuerung schicken. Einfügen auf Zuruf gibt es nicht.
func TestRemoteTranscriptTypesOneLine(t *testing.T) {
	a := start(t, "rechner-a", true, dictation.Fake{}, nil)
	b := start(t, "rechner-b", false, nil, func(c *config.Config) { c.Dictation.Server = "rechner-a" })
	link(a, b, trust.Left)
	b.desk.Speech = "echo hallo\nrm -rf ~\x1b[2J\n"
	ctx := context.Background()
	if _, err := b.n.ToggleDictation(ctx); err != nil {
		t.Fatal(err)
	}
	res, err := b.n.ToggleDictation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Fallback || res.Server != "rechner-a" {
		t.Fatalf("nicht fern transkribiert: %+v", res)
	}
	typed := b.desk.TypedText()
	if len(typed) != 1 || strings.ContainsAny(typed[0], "\n\r\x1b") || !strings.Contains(typed[0], "rm -rf ~") {
		t.Fatalf("getippt: %q", typed)
	}
	pb, _ := a.n.store.Get("rechner-b")
	// Die Anfrage muss als unbekannt abgewiesen werden, nicht nur an einem Formfehler scheitern.
	if _, _, err := a.n.client.Call(ctx, pb, "einfuegen", nil, strings.NewReader("x"), 1, 1<<10); err == nil || !strings.Contains(err.Error(), "unbekannte Anfrage") {
		t.Fatalf("einfuegen wird noch angenommen: %v", err)
	}
	if len(b.desk.TypedText()) != 1 {
		t.Fatal("einfuegen hat getippt")
	}
}

// heldBackend zählt gleichzeitige Transkriptionen und hält jede fest, bis release schließt oder ihr Kontext endet.
type heldBackend struct {
	cur, max atomic.Int32
	release  chan struct{}
	ended    chan error // Grund, warum eine Transkription endete (ctx.Err() oder nil)
}

func (*heldBackend) Name() string { return "festhalten" }
func (b *heldBackend) Transcribe(ctx context.Context, _ string) (string, error) {
	v := b.cur.Add(1)
	defer b.cur.Add(-1)
	for m := b.max.Load(); v > m && !b.max.CompareAndSwap(m, v); m = b.max.Load() {
	}
	var err error
	select {
	case <-b.release:
	case <-ctx.Done():
		err = ctx.Err()
	}
	select {
	case b.ended <- err:
	default:
	}
	return "text", err
}

// Es läuft immer nur eine Transkription; TranscribeQueue Nachbar-Anfragen warten, jede weitere wird sofort mit
// einer klaren Meldung abgelehnt. Jeder Nachbar hat eine Anfrage zur Zeit. Die Wartenden kommen danach dran.
func TestTranscribeRunsOneAtATimeWithShortQueue(t *testing.T) {
	be := &heldBackend{release: make(chan struct{}), ended: make(chan error, 16)}
	a := start(t, "rechner-a", true, be, nil)
	var neighbours []*testNode
	for i, side := range []trust.Side{trust.Left, trust.Right, trust.Top, trust.Bottom} {
		nb := start(t, "rechner-"+string(rune('b'+i)), false, nil, nil)
		link(a, nb, side)
		neighbours = append(neighbours, nb)
	}
	askWithin := func(ctx context.Context, nb *testNode) error {
		pa, _ := nb.n.store.Get("rechner-a")
		_, _, err := nb.n.client.Call(ctx, pa, "transkribieren", nil, strings.NewReader("wav"), 3, 1<<10)
		return err
	}
	ask := func(nb *testNode) error { return askWithin(context.Background(), nb) }
	// Eine Ablehnung kommt sofort; wird die Anfrage stattdessen angenommen, wartet sie und scheitert an der Frist.
	refused := func(nb *testNode) error {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return askWithin(ctx, nb)
	}
	errs := make(chan error, len(neighbours))
	for _, nb := range neighbours[:1+TranscribeQueue] {
		go func() { errs <- ask(nb) }()
	}
	waitUntil(t, "alle Plätze belegt", func() bool { return len(a.n.transcribeIn) == 1+TranscribeQueue })
	if err := refused(neighbours[1+TranscribeQueue]); err == nil || !strings.Contains(err.Error(), "Warteschlange") || !strings.Contains(err.Error(), "voll") {
		t.Fatalf("erwartet Ablehnung wegen voller Warteschlange, kam %v", err)
	}
	if err := refused(neighbours[0]); err == nil || !strings.Contains(err.Error(), "schon eine Transkription") {
		t.Fatalf("zweite Anfrage desselben Nachbarn: erwartet Ablehnung, kam %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if m := be.max.Load(); m != 1 {
		t.Fatalf("%d Transkriptionen liefen gleichzeitig", m)
	}
	close(be.release)
	for range 1 + TranscribeQueue {
		if err := <-errs; err != nil {
			t.Fatalf("angenommene Anfrage scheiterte: %v", err)
		}
	}
	if m := be.max.Load(); m != 1 {
		t.Fatalf("%d Transkriptionen liefen gleichzeitig", m)
	}
	if err := ask(neighbours[0]); err != nil { // sein Platz ist wieder frei
		t.Fatalf("nach dem Ende seiner Anfrage abgelehnt: %v", err)
	}
}

// Ein Nachbar belegt höchstens einen Platz der Warteschlange: Mit stummen Anfragen (Kopf ohne Aufnahme) sperrt er
// die anderen Nachbarn nicht aus.
func TestSilentRequestsOfOneNeighbourLeaveQueueForOthers(t *testing.T) {
	be := &heldBackend{release: make(chan struct{}), ended: make(chan error, 16)}
	close(be.release)
	a := start(t, "rechner-a", true, be, nil)
	b := start(t, "rechner-b", false, nil, nil)
	c := start(t, "rechner-c", false, nil, nil)
	link(a, b, trust.Left)
	link(a, c, trust.Right)
	for range 1 + TranscribeQueue {
		conn, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(a.port), &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{b.id.Cert}, InsecureSkipVerify: true})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		fmt.Fprintf(conn, `{"art":"transkribieren","laenge":3}`+"\n") // die Aufnahme kommt nie
	}
	time.Sleep(300 * time.Millisecond) // alle Köpfe sind angekommen
	pa, _ := c.n.store.Get("rechner-a")
	if _, _, err := c.n.client.Call(context.Background(), pa, "transkribieren", nil, strings.NewReader("wav"), 3, 1<<10); err != nil {
		t.Fatalf("stumme Anfragen von rechner-b sperren rechner-c aus: %v", err)
	}
}

// Schließt der Nachbar die Verbindung, endet seine Transkription mit ihr, statt bis zur Frist weiterzulaufen.
func TestTranscribeEndsWhenNeighbourHangsUp(t *testing.T) {
	be := &heldBackend{release: make(chan struct{}), ended: make(chan error, 1)}
	defer close(be.release)
	a := start(t, "rechner-a", true, be, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	c, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(a.port), &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{b.id.Cert}, InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(c, `{"art":"transkribieren","laenge":3}`+"\nwav")
	deadline := time.Now().Add(5 * time.Second)
	for be.cur.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("Transkription begann nicht")
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.Close()
	select {
	case err := <-be.ended:
		if err == nil {
			t.Fatal("Transkription endete ohne Abbruch")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Transkription läuft nach dem Schließen der Verbindung weiter")
	}
}

// Ein vergessenes Diktat endet von selbst; der nächste Druck transkribiert, was bis dahin aufgenommen war.
func TestLongDictationStopsItselfAndKeepsTheText(t *testing.T) {
	b := start(t, "rechner-b", false, dictation.Fake{}, func(c *config.Config) { c.Dictation.Server = "" })
	b.n.maxRecord = 30 * time.Millisecond
	b.desk.Speech = "lang gesprochen"
	ctx := context.Background()
	if _, err := b.n.ToggleDictation(ctx); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(b.desk.Notices()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if len(b.desk.Notices()) == 0 {
		t.Fatal("keine Meldung, dass die Aufnahme beendet wurde")
	}
	r, err := b.n.ToggleDictation(ctx)
	if err != nil || r.Text != "lang gesprochen" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestDictationNoBackendAnywhere(t *testing.T) {
	b := start(t, "rechner-b", false, nil, func(c *config.Config) { c.Dictation.Server = "" })
	if _, err := b.n.ToggleDictation(context.Background()); err == nil || b.desk.Recorded != 0 {
		t.Fatalf("ohne Backend darf keine Aufnahme starten: %v, aufgenommen %d", err, b.desk.Recorded)
	}
	if b.n.Status().Dictation != DictReady {
		t.Fatal("Diktat hängt nach Fehler")
	}
}

func TestOnlyPeerItselfClaimsActive(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	p, _ := b.n.store.Get("rechner-a")
	_, _, err := channel.NewClient(b.id, b.n.store).Call(context.Background(), p, "aktiv", map[string]string{"name": "rechner-c"}, nil, 0, 1<<10)
	if err == nil || a.n.Status().Active != "rechner-a" {
		t.Fatal("B durfte einen anderen Rechner als aktiv melden")
	}
}

func TestEdgeModeSetsStrips(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left) // B steht links von A; A steht rechts von B
	up(a, b)
	a.n.Reload()
	b.n.Reload()
	open := func(tn *testNode, side input.Side) bool { return tn.edgeKind(side) == input.EdgeGrab }
	if !open(a, input.Left) || !open(b, input.Right) {
		t.Fatal("nahtlos: Streifen fehlen")
	}
	a.n.EdgeCommand(config.EdgeHold)
	b.n.EdgeCommand(config.EdgeHold)
	if open(a, input.Left) {
		t.Fatal("halten: Kante auf dem Platz-Rechner offen")
	}
	if open(b, input.Right) { // ohne laufenden Besuch gilt der Modus auch zum Platz-Rechner
		t.Fatal("halten: Kante zum Platz-Rechner offen, obwohl kein Besuch läuft")
	}
	a.n.EdgeCommand("druecken")
	if !open(a, input.Left) {
		t.Fatal("halten + gedrückt: Kante zu")
	}
	a.n.EdgeCommand("loslassen")
	if open(a, input.Left) {
		t.Fatal("losgelassen: Kante offen")
	}
	a.n.EdgeCommand(config.EdgeSeamless)
	a.n.EdgeCommand("wechseln")
	if open(a, input.Left) || a.n.Status().Edge != config.EdgeToggle {
		t.Fatal("wechseln aus nahtlos sperrt nicht")
	}
	a.n.EdgeCommand("wechseln")
	if !open(a, input.Left) {
		t.Fatal("zweites wechseln öffnet nicht")
	}
}

func TestClipboardBothWaysNoLoop(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	c := start(t, "rechner-c", false, nil, nil)
	link(a, b, trust.Left)
	link(a, c, trust.Right)
	link(b, c, trust.Top) // an einer Kante steht nur ein Nachbar: b hat a schon rechts, c hat a schon links
	deadline := time.Now().Add(2 * time.Second)
	for (a.desk.Watching() == 0 || b.desk.Watching() == 0 || c.desk.Watching() == 0) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	a.desk.Copy(desktop.Item{Mime: "text/plain", Data: []byte("eins")})
	waitClip := func(tn *testNode, want string) {
		t.Helper()
		end := time.Now().Add(2 * time.Second)
		for string(tn.desk.Clip().Data) != want && time.Now().Before(end) {
			time.Sleep(5 * time.Millisecond)
		}
		if got := string(tn.desk.Clip().Data); got != want {
			t.Fatalf("%s hat %q, erwartet %q", tn.cfg.Name, got, want)
		}
	}
	waitClip(b, "eins")
	waitClip(c, "eins")
	c.desk.Copy(desktop.Item{Mime: "text/plain", Data: []byte("zwei")})
	waitClip(a, "zwei")
	waitClip(b, "zwei")
	time.Sleep(300 * time.Millisecond)
	sa, sb, sc := a.n.Status(), b.n.Status(), c.n.Status()
	// Jede Kopie geht genau einmal an jeden der zwei anderen, nichts kommt zurück.
	if sa.ClipSent != 2 || sb.ClipSent != 0 || sc.ClipSent != 2 {
		t.Fatalf("gesendet A %d, B %d, C %d", sa.ClipSent, sb.ClipSent, sc.ClipSent)
	}
	if sa.ClipRecv != 1 || sb.ClipRecv != 2 || sc.ClipRecv != 1 {
		t.Fatalf("empfangen A %d, B %d, C %d", sa.ClipRecv, sb.ClipRecv, sc.ClipRecv)
	}
}

func TestSharedLock(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	c := start(t, "rechner-c", false, nil, func(c *config.Config) { c.SharedLock = false })
	link(a, b, trust.Left)
	link(a, c, trust.Right)
	locked, failed := a.n.LockOthers(context.Background())
	if len(locked) != 1 || locked[0] != "rechner-b" || len(failed) != 1 || failed[0] != "rechner-c" {
		t.Fatalf("gesperrt %v, fehlgeschlagen %v", locked, failed)
	}
	if b.desk.LockCount() != 1 || c.desk.LockCount() != 0 || a.desk.LockCount() != 0 {
		t.Fatalf("Sperren: A %d, B %d, C %d", a.desk.LockCount(), b.desk.LockCount(), c.desk.LockCount())
	}
}

// Wird ein Rechner nach dem Koppeln zum Platz-Rechner, erfahren es die Nachbarn beim Ping.
func TestSeatLearnedByPing(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Right)
	b.n.store.Update("rechner-a", func(p *trust.Peer) { p.Seat = false })
	b.n.PingAll(context.Background())
	if p, _ := b.n.store.Get("rechner-a"); !p.Seat {
		t.Fatal("Platz nicht gelernt")
	}
}

// Haben beide Rechner neue Adressen bekommen, kann kein Ping sie nachtragen: nach drei verpassten Pings sucht der
// Dienst den Nachbarn unter seinem Namen im Netz neu.
func TestPeerFoundAgainByNameAfterMissedPings(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	time.Sleep(300 * time.Millisecond) // der erste Takt des Dienstes (Ping im Hintergrund) ist vorbei
	a.n.store.Update("rechner-b", func(p *trust.Peer) { p.Addr = "127.0.0.9" })
	a.n.mu.Lock()
	a.n.misses = map[string]int{}
	a.n.mu.Unlock()
	var searched atomic.Int32
	a.n.mu.Lock()
	a.n.resolve = func(context.Context) ([]discovery.Found, error) {
		searched.Add(1)
		return []discovery.Found{{Name: "rechner-c", Addr: "10.9.9.9"}, {Name: "rechner-b", Addr: "127.0.0.1"}}, nil
	}
	a.n.mu.Unlock()
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		a.n.PingAll(ctx)
	}
	if searched.Load() != 0 {
		t.Fatalf("zu früh gesucht: %d", searched.Load())
	}
	a.n.PingAll(ctx)
	if p, _ := a.n.store.Get("rechner-b"); searched.Load() != 1 || p.Addr != "127.0.0.1" {
		t.Fatalf("gesucht %d×, b steht bei %s", searched.Load(), p.Addr)
	}
	if res := a.n.PingAll(ctx); len(res) != 1 {
		t.Fatalf("b antwortet unter der neuen Adresse nicht: %v", res)
	}
	if a.n.looksOff("rechner-b") || a.n.misses["rechner-b"] != 0 {
		t.Fatal("Zähler nicht zurückgesetzt")
	}
}

// Neue Adresse (DHCP) oder neuer Port: Der Ping eines gekoppelten Nachbarn trägt beides nach.
func TestEndpointLearnedByPing(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	a.n.store.Update("rechner-b", func(p *trust.Peer) { p.Addr, p.Port = "127.0.0.2", 1 })
	b.n.PingAll(context.Background())
	p, _ := a.n.store.Get("rechner-b")
	if p.Addr != "127.0.0.1" || p.Port != b.port {
		t.Fatalf("a kennt b unter %s:%d, will 127.0.0.1:%d", p.Addr, p.Port, b.port)
	}
	// Danach erreicht a den Nachbarn wieder.
	if got := a.n.PingAll(context.Background()); got["rechner-b"] == 0 {
		t.Fatal("a erreicht b nach dem Nachtrag nicht")
	}
}

// Eine Datei namens "..txt" liegt im Zielordner; nur ".." und "../x" führen hinaus.
func TestEscapesDir(t *testing.T) {
	for rel, want := range map[string]bool{"..": true, "../x": true, "../../x": true, "..txt": false, "a/..txt": false, "x": false, ".": false} {
		if got := escapesDir(rel); got != want {
			t.Errorf("escapesDir(%q) = %v", rel, got)
		}
	}
}

// Sieht der Nachbar die Anordnung anders (er war beim Umstellen aus), sagt SideMismatch es – sonst schweigt es.
func TestSideMismatch(t *testing.T) {
	p := trust.Peer{Name: "rechner-b", Side: trust.Left}
	if msg := SideMismatch("rechner-a", p, nil, "rechts", ""); msg != "" {
		t.Fatalf("stimmt, aber gemeldet: %s", msg)
	}
	if msg := SideMismatch("rechner-a", p, nil, "rechts", "links"); msg != "" {
		t.Fatalf("stimmt (neue Version), aber gemeldet: %s", msg)
	}
	if msg := SideMismatch("rechner-a", p, nil, "", ""); msg != "" {
		t.Fatalf("unbekannt, aber gemeldet: %s", msg)
	}
	msg := SideMismatch("rechner-a", p, nil, "links", "")
	if !strings.Contains(msg, "anders") || !strings.Contains(msg, "seamwalk anordnen rechner-b rechts") {
		t.Fatalf("Hinweis fehlt oder falsch: %q", msg)
	}
	// Über Eck: hier links, drüben unten.
	c := trust.Peer{Name: "rechner-b", Side: trust.Left, SideThere: trust.Bottom}
	if msg := SideMismatch("rechner-a", c, nil, "unten", "links"); msg != "" {
		t.Fatalf("über Eck stimmt, aber gemeldet: %s", msg)
	}
	if msg := SideMismatch("rechner-a", c, nil, "rechts", "links"); msg == "" {
		t.Fatal("drüben gegenüber statt über Eck: nicht gemeldet")
	}
	if msg := SideMismatch("rechner-a", p, nil, "oben", "rechts"); !strings.Contains(msg, "seamwalk anordnen rechner-b rechts --drueben oben") {
		t.Fatalf("Vorschlag über Eck fehlt: %q", msg)
	}
	// Die vorgeschlagene Seite ist hier belegt: dann der Befehl für den Nachbarn, der dort die Sicht von hier übernimmt.
	e := trust.Peer{Name: "rechner-e", Side: trust.Right}
	msg = SideMismatch("rechner-a", p, []trust.Peer{p, e}, "links", "rechts")
	if !strings.Contains(msg, "abgleichen auf rechner-b mit `seamwalk anordnen rechner-a rechts`") || strings.Contains(msg, "anordnen rechner-b") {
		t.Fatalf("Vorschlag trotz belegter Seite: %q", msg)
	}
}

// O418: drei Rechner, a links von b, b über c. Über Eck: c links hinaus führt zu a unten hinein, und zurück.
// Die Anordnung übersteht Ping-Runden auf beiden Seiten.
func TestCornerCrossingAndBack(t *testing.T) {
	a := start(t, "rechner-a", false, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	c := start(t, "rechner-c", true, nil, nil)
	link(b, a, trust.Left)   // b: a links; a: b rechts
	link(b, c, trust.Bottom) // b: c unten; c: b oben
	link(c, a, trust.Right)  // vorerst gegenüber: c: a rechts; a: c links
	up(a, c)
	up(b, c)
	if err := c.n.Arrange(context.Background(), "rechner-a", trust.Left, trust.Bottom); err != nil {
		t.Fatal(err)
	}
	if p, _ := a.n.store.Get("rechner-c"); p.Side != trust.Bottom || p.There() != trust.Left {
		t.Fatalf("a sieht c nicht unten mit Rückweg links: %+v", p)
	}
	for i := 0; i < 2; i++ {
		up(a, c)
	}
	if p, _ := c.n.store.Get("rechner-a"); p.Side != trust.Left || p.There() != trust.Bottom {
		t.Fatalf("Ping-Abgleich drehte c zurück: %+v", p)
	}
	if p, _ := a.n.store.Get("rechner-c"); p.Side != trust.Bottom || p.There() != trust.Left {
		t.Fatalf("Ping-Abgleich drehte a zurück: %+v", p)
	}
	if c.n.drift["rechner-a"] != "" || a.n.drift["rechner-c"] != "" {
		t.Fatalf("Abweichung gemeldet: %q / %q", c.n.drift["rechner-a"], a.n.drift["rechner-c"])
	}
	a.n.Reload()
	c.n.Reload()
	waitUntil(t, "c hat den Streifen links", func() bool { return c.edgeKind(input.Left) == input.EdgeGrab })
	c.in.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.3})
	waitUntil(t, "a hat die Maus", func() bool { return a.n.Status().Active == "rechner-a" && c.n.Status().Active == "rechner-a" })
	waitUntil(t, "a setzt den Zeiger", func() bool { _, w, _ := a.in.Snapshot(); return len(w) > 0 })
	if _, w, _ := a.in.Snapshot(); len(w) != 1 || w[0].Side != input.Bottom || w[0].Frac != 0.3 {
		t.Fatalf("a setzte den Zeiger an %+v, erwartet unten 30 %%", w)
	}
	a.in.Push(input.Event{Kind: input.Cross, Side: input.Bottom, Frac: 0.6})
	waitUntil(t, "c hat die Maus zurück", func() bool { return c.n.Status().Active == "rechner-c" })
	waitUntil(t, "c gibt den Zeiger frei", func() bool { _, _, u := c.in.Snapshot(); return len(u) > 0 })
	if _, _, u := c.in.Snapshot(); len(u) != 1 || u[0].Side != input.Left || u[0].Frac != 0.6 {
		t.Fatalf("c gab den Zeiger frei an %+v, erwartet links 60 %%", u)
	}
}

// Über Eck nur zu einem Nachbarn, der es kennt; sonst bleibt alles, wie es war.
func TestCornerNeedsPeerSupport(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	if err := a.n.Arrange(context.Background(), "rechner-b", trust.Left, trust.Top); err == nil {
		t.Fatal("ohne Ping (Fähigkeit unbekannt) angenommen")
	}
	if p, _ := a.n.store.Get("rechner-b"); p.SideThere != "" {
		t.Fatalf("trotz Fehler geändert: %+v", p)
	}
	up(a, b)
	if err := a.n.Arrange(context.Background(), "rechner-b", trust.Left, trust.Top); err != nil {
		t.Fatal(err)
	}
	// Zurück auf gegenüber: drüben wird wieder leer gespeichert.
	if err := a.n.Arrange(context.Background(), "rechner-b", trust.Left, ""); err != nil {
		t.Fatal(err)
	}
	if p, _ := b.n.store.Get("rechner-a"); p.Side != trust.Right || p.SideThere != "" {
		t.Fatalf("b nicht zurück auf gegenüber: %+v", p)
	}
}

// Ein Nachbar darf per anordnen keinen anderen Rechner von dessen Kante schieben.
func TestArrangeFromPeerRefusesTakenSide(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	c := start(t, "rechner-c", false, nil, nil)
	link(a, b, trust.Left) // b: a rechts
	link(b, c, trust.Left) // b: c links; c: b rechts
	up(a, b)
	up(b, c)
	// c behauptet, bei b rechts zu stehen – dort steht a.
	if err := c.n.Arrange(context.Background(), "rechner-b", trust.Left, trust.Right); err == nil {
		t.Fatal("b hat a von seiner Kante schieben lassen")
	}
	if p, _ := b.n.store.Get("rechner-a"); p.Side != trust.Right {
		t.Fatalf("a steht bei b nicht mehr rechts: %+v", p)
	}
	if p, _ := b.n.store.Get("rechner-c"); p.Side != trust.Left {
		t.Fatalf("c bei b verändert: %+v", p)
	}
	if p, _ := c.n.store.Get("rechner-b"); p.Side != trust.Right || p.SideThere != "" {
		t.Fatalf("c hat die abgelehnte Anordnung behalten: %+v", p)
	}
	// Auch der Abgleich im Ping schiebt niemanden weg, wenn c (neuer) es so eingetragen hätte.
	c.n.store.Update("rechner-b", func(p *trust.Peer) {
		p.Side, p.SideThere, p.SideSet = trust.Left, trust.Right, time.Now().UnixMilli()+1000
	})
	b.n.PingAll(context.Background())
	if p, _ := b.n.store.Get("rechner-a"); p.Side != trust.Right {
		t.Fatalf("Ping-Abgleich schob a weg: %+v", p)
	}
	if p, _ := b.n.store.Get("rechner-c"); p.Side != trust.Left {
		t.Fatalf("Ping-Abgleich setzte c auf die Kante von a: %+v", p)
	}
	if !strings.Contains(b.n.drift["rechner-c"], "nicht übernommen") {
		t.Fatalf("Hinweis fehlt: %q", b.n.drift["rechner-c"])
	}
}

// Stellt b über Eck um, während a aus ist, übernimmt a beim Ping beide Seiten.
func TestNewerCornerWinsAfterDrift(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left) // a: b links; b: a rechts
	now := time.Now().UnixMilli()
	b.n.store.Update("rechner-a", func(p *trust.Peer) { p.Side, p.SideThere, p.SideSet = trust.Top, trust.Right, now })
	a.n.PingAll(context.Background())
	if p, _ := a.n.store.Get("rechner-b"); p.Side != trust.Right || p.There() != trust.Top || p.SideSet != now {
		t.Fatalf("a hat die neuere Anordnung über Eck nicht übernommen: %+v", p)
	}
	if a.n.drift["rechner-b"] != "" {
		t.Fatal("Abweichung bleibt gemeldet")
	}
}

// Nach dem Umstellen, während der Nachbar aus war, fällt es beim nächsten Ping auf.
func TestSideDriftNoticedByPing(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left) // a: b links; b: a rechts
	b.n.store.Update("rechner-a", func(p *trust.Peer) { p.Side = trust.Top })
	a.n.PingAll(context.Background())
	if a.n.drift["rechner-b"] == "" {
		t.Fatal("Abweichung nicht bemerkt")
	}
	b.n.store.Update("rechner-a", func(p *trust.Peer) { p.Side = trust.Right })
	a.n.PingAll(context.Background())
	if a.n.drift["rechner-b"] != "" {
		t.Fatalf("Abweichung bleibt stehen: %s", a.n.drift["rechner-b"])
	}
}

// Bei abweichender Anordnung gilt die neuere Einstellung: Der Rechner mit der älteren übernimmt sie beim Ping.
func TestNewerSideWinsAfterDrift(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left) // a: b links; b: a rechts
	now := time.Now().UnixMilli()
	// b hat später umgestellt (a oben von b), während a aus war.
	b.n.store.Update("rechner-a", func(p *trust.Peer) { p.Side, p.SideSet = trust.Top, now })
	a.n.PingAll(context.Background())
	if p, _ := a.n.store.Get("rechner-b"); p.Side != trust.Bottom || p.SideSet != now {
		t.Fatalf("a hat die neuere Anordnung nicht übernommen: %+v", p)
	}
	if a.n.drift["rechner-b"] != "" {
		t.Fatal("Abweichung bleibt gemeldet")
	}
	// Umgekehrt: a stellt später um, b zieht beim eigenen Ping nach, a schweigt.
	a.n.store.Update("rechner-b", func(p *trust.Peer) { p.Side, p.SideSet = trust.Right, now+1000 })
	a.n.PingAll(context.Background())
	if a.n.drift["rechner-b"] != "" {
		t.Fatalf("a meldet etwas, obwohl a die neuere Einstellung hat: %s", a.n.drift["rechner-b"])
	}
	b.n.PingAll(context.Background())
	if p, _ := b.n.store.Get("rechner-a"); p.Side != trust.Left {
		t.Fatalf("b hat nicht nachgezogen: %+v", p)
	}
}

// Ist die Maus hier und gibt es mehrere Nachbarn, geht `senden` ohne --an zum zuletzt besuchten.
func TestTargetIsLastVisitedNeighbour(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	c := start(t, "rechner-c", false, nil, nil)
	link(a, b, trust.Left)
	link(a, c, trust.Right)
	if _, err := a.n.Target(""); err == nil {
		t.Fatal("noch niemand besucht: es muss nach --an fragen")
	}
	a.n.setActive("rechner-c")
	a.n.setActive("rechner-a") // Maus zurück hier
	p, err := a.n.Target("")
	if err != nil || p.Name != "rechner-c" {
		t.Fatalf("Ziel %q, %v", p.Name, err)
	}
	if p, err := a.n.Target("rechner-b"); err != nil || p.Name != "rechner-b" {
		t.Fatal("--an gewinnt")
	}
}

// Eine zweite Kopie von "..txt" bleibt "..txt (2)", nicht ". (2).txt".
func TestFreePathKeepsDotName(t *testing.T) {
	dir := t.TempDir()
	_, f1, err := freePath(dir, "..txt")
	if err != nil {
		t.Fatal(err)
	}
	f1.Close()
	p2, f2, err := freePath(dir, "..txt")
	if err != nil {
		t.Fatal(err)
	}
	f2.Close()
	if filepath.Base(p2) != "..txt (2)" {
		t.Fatalf("zweite Kopie heißt %q", filepath.Base(p2))
	}
}

// Entkoppelt ein Nachbar uns, vergessen wir ihn auch, statt halb gekoppelt zu bleiben.
func TestFarewellMakesBothSidesForget(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Right)
	up(a, b)
	a.n.Reload()
	if a.edgeKind(input.Right) != input.EdgeGrab {
		t.Fatal("Voraussetzung: A hat einen Streifen zu b")
	}
	// b vergisst a und sagt es.
	p, _ := b.n.store.Get("rechner-a")
	if _, _, err := channel.NewClient(b.id, b.n.store).Call(context.Background(), p, "abmelden", nil, nil, 0, 1<<10); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.n.store.Get("rechner-b"); ok {
		t.Fatal("a kennt b noch")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a.edgeKind(input.Right) == input.EdgeOff {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("A hat noch einen Streifen zu b")
}

// Was vor dem Start schon in der Zwischenablage liegt, geht nicht hinaus – auch wenn der Desktop es beim Start meldet.
func TestClipboardBeforeStartIsNotSent(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Right)
	it := desktop.Item{Mime: "text/plain;charset=utf-8", Data: []byte("vorher kopiert")}
	a.n.clip.Baseline(it)
	a.desk.Copy(it) // der Desktop meldet den alten Inhalt beim Start noch einmal
	time.Sleep(300 * time.Millisecond)
	if got := string(b.desk.Clip().Data); got != "" {
		t.Fatalf("b hat %q bekommen", got)
	}
	a.desk.Copy(desktop.Item{Mime: "text/plain;charset=utf-8", Data: []byte("neu")})
	deadline := time.Now().Add(2 * time.Second)
	for string(b.desk.Clip().Data) != "neu" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if string(b.desk.Clip().Data) != "neu" {
		t.Fatal("eine neue Kopie kommt nicht an")
	}
}

// Wer aktiv ist, erfahren auch Rechner, die nicht mit dem neuen aktiven gekoppelt sind (b in b–a–c).
func TestActiveKnownAcrossChain(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	c := start(t, "rechner-c", false, nil, nil)
	link(a, b, trust.Left)
	link(a, c, trust.Right)
	b.n.PingAll(context.Background())
	if got := b.n.Status().Active; got != "rechner-a" {
		t.Fatalf("b hält %q für aktiv, nicht den Platz-Rechner", got)
	}
	a.n.setActive("rechner-c")
	b.n.PingAll(context.Background())
	if got := b.n.Status().Active; got != "rechner-c" {
		t.Fatalf("b hält %q für aktiv, erwartet rechner-c", got)
	}
	// Die Maus geht an b (a sendet dorthin): sein eigener Wechsel gewinnt gegen den älteren Stand von a.
	a.n.mu.Lock()
	a.n.visPrev = visit.State{SendingTo: "rechner-b"}
	a.n.mu.Unlock()
	b.n.setActive("rechner-b")
	a.n.PingAll(context.Background())
	if got := a.n.Status().Active; got != "rechner-b" {
		t.Fatalf("a hält %q für aktiv, erwartet rechner-b", got)
	}
}

// Ein als aktiv gemeldeter Rechner, der ausfällt oder entkoppelt wird, hat die Maus nicht mehr (Runde 8, F3).
func TestActiveFallsBackWhenPeerIsLost(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Right)
	a.n.setActive("rechner-b")
	a.n.resetActiveIfLost()
	if got := a.n.Status().Active; got != "rechner-b" {
		t.Fatalf("erreichbarer Rechner verliert die Maus: %q", got)
	}
	a.n.mu.Lock()
	a.n.misses["rechner-b"] = 2
	a.n.mu.Unlock()
	a.n.resetActiveIfLost()
	if got := a.n.Status().Active; got != "rechner-a" {
		t.Fatalf("ausgefallener Rechner hat die Maus noch: %q", got)
	}
	a.n.setActive("rechner-b")
	a.n.mu.Lock()
	a.n.misses["rechner-b"] = 0
	a.n.mu.Unlock()
	a.n.store.Remove("rechner-b")
	a.n.dropActive("rechner-b")
	if got := a.n.Status().Active; got != "rechner-a" {
		t.Fatalf("entkoppelter Rechner hat die Maus noch: %q", got)
	}
}

// Ohne --an geht eine Datei nicht an einen Rechner, der aus ist (Runde 9, F3).
func TestTargetSkipsOfflineLastVisited(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	c := start(t, "rechner-c", false, nil, nil)
	link(a, b, trust.Left)
	link(a, c, trust.Right)
	a.n.setActive("rechner-c")
	a.n.setActive("rechner-a")
	a.n.mu.Lock()
	a.n.misses["rechner-c"] = 2
	a.n.mu.Unlock()
	p, err := a.n.Target("")
	if err != nil || p.Name != "rechner-b" {
		t.Fatalf("Ziel %q, Fehler %v; erwartet rechner-b", p.Name, err)
	}
	a.n.mu.Lock()
	a.n.misses["rechner-b"] = 2
	a.n.mu.Unlock()
	if _, err := a.n.Target(""); err == nil || !strings.Contains(err.Error(), "kein Nachbar erreichbar") {
		t.Fatalf("Fehler %v; erwartet „kein Nachbar erreichbar“", err)
	}
}

// Sind alle Nachbarn aus, sagt senden das, statt die Maus „hier“ zu vermuten (Runde 10, F4).
func TestTargetSaysWhenNoNeighbourIsUp(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	c := start(t, "rechner-c", false, nil, nil)
	link(a, b, trust.Left)
	link(a, c, trust.Right)
	a.n.mu.Lock()
	a.n.misses["rechner-b"], a.n.misses["rechner-c"] = 2, 2
	a.n.mu.Unlock()
	if _, err := a.n.Target(""); err == nil || !strings.Contains(err.Error(), "kein Nachbar erreichbar") {
		t.Fatalf("Fehler %v", err)
	}
}

// Eine Moduseinstellung (nicht Taste) sagt nichts darüber, wo die Maus ist: Sie holt „aktiv“ nicht hierher
// (Runde 11, F2).
func TestEdgeModeSettingDoesNotClaimMouse(t *testing.T) {
	p := start(t, "rechner-p", true, nil, nil)
	q := start(t, "rechner-q", false, nil, nil)
	link(p, q, trust.Right)
	p.n.setActive("rechner-p")
	q.n.PingAll(context.Background()) // q weiß jetzt, dass die Maus auf p ist
	if got := q.n.Status().Active; got != "rechner-p" {
		t.Fatalf("Voraussetzung: q kennt p als aktiv, hat %q", got)
	}
	if err := q.n.EdgeCommand(config.EdgeToggle); err != nil {
		t.Fatal(err)
	}
	q.n.PingAll(context.Background())
	p.n.PingAll(context.Background())
	if got := p.n.Status().Active; got != "rechner-p" {
		t.Fatalf("p: aktiv %q", got)
	}
	if got := q.n.Status().Active; got != "rechner-p" {
		t.Fatalf("q: aktiv %q", got)
	}
}

// Gleicher Zähler, verschiedene Rechner: Beide Seiten einigen sich auf denselben (Runde 11, F3).
func TestEqualCounterTiesAreSettled(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	c := start(t, "rechner-c", false, nil, nil)
	link(a, c, trust.Right)
	a.n.mu.Lock()
	a.n.active, a.n.activeSeq = "rechner-a", 7
	a.n.mu.Unlock()
	c.n.mu.Lock()
	c.n.active, c.n.activeSeq = "rechner-c", 7
	c.n.mu.Unlock()
	a.n.PingAll(context.Background())
	c.n.PingAll(context.Background())
	a.n.PingAll(context.Background())
	if ga, gc := a.n.Status().Active, c.n.Status().Active; ga != gc {
		t.Fatalf("uneinig: a=%q c=%q", ga, gc)
	}
}

// Geht der Zeiger hinüber, ist der Nachbar aktiv, und ein gehaltener Freigabe-Knopf gilt nicht mehr: Er wird drüben
// losgelassen, nicht hier.
func TestCrossingMovesActiveAndEndsHeldEdge(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	up(a, b)
	a.n.Reload()
	b.n.Reload()
	if err := a.n.EdgeCommand(config.EdgeHold); err != nil {
		t.Fatal(err)
	}
	a.n.EdgeCommand("druecken")
	deadline := time.Now().Add(2 * time.Second)
	for a.edgeKind(input.Left) != input.EdgeGrab && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	a.in.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.4})
	waitUntil(t, "B hat die Maus", func() bool { return b.n.Status().Active == "rechner-b" && a.n.Status().Active == "rechner-b" })
	if a.n.edge.Open() {
		t.Fatal("Kante bleibt offen, obwohl die Taste mit der Maus hinübergegangen ist")
	}
	waitUntil(t, "B setzt den Zeiger", func() bool { _, w, _ := b.in.Snapshot(); return len(w) > 0 })
	_, w, _ := b.in.Snapshot()
	if len(w) != 1 || w[0].Side != input.Right || w[0].Frac != 0.4 {
		t.Fatalf("B setzte den Zeiger an %+v", w)
	}
	// Zurück: B meldet den Rand.
	b.in.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.7})
	waitUntil(t, "A hat die Maus zurück", func() bool { return a.n.Status().Active == "rechner-a" && b.n.Status().Active == "rechner-a" })
	waitUntil(t, "A gibt den Zeiger frei", func() bool { _, _, u := a.in.Snapshot(); return len(u) > 0 })
	_, _, u := a.in.Snapshot()
	if len(u) != 1 || u[0].Side != input.Left || u[0].Frac != 0.7 {
		t.Fatalf("A gab den Zeiger frei an %+v", u)
	}
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("Zeitüberschreitung: %s", what)
}

// Ein gekoppelter Nachbar, der nicht antwortet, bekommt keine offene Kante: Sonst fängt jede Berührung die Maus ein.
func TestOfflineNeighbourGetsNoStrip(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	up(a, b)
	a.n.Reload()
	if a.edgeKind(input.Left) != input.EdgeGrab {
		t.Fatal("Voraussetzung: Streifen zum erreichbaren Nachbarn")
	}
	b.stop() // b antwortet nicht mehr
	time.Sleep(200 * time.Millisecond)
	a.n.PingAll(context.Background())
	waitUntil(t, "Streifen zu b geschlossen", func() bool { return a.edgeKind(input.Left) == input.EdgeOff })
}

// Nach Entkoppeln und erneutem Koppeln kann ein Nachbar mit hohem Zähler behaupten, er habe die Maus. Der Platz-Rechner
// ohne Besuch weiß es besser, hält sie und zieht den Zähler darüber, damit der Nachbar es lernt.
func TestSeatKeepsMouseAgainstStaleClaim(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	up(a, b)
	a.n.learnActive("rechner-b", "9")
	if st := a.n.Status(); st.Active != "rechner-a" {
		t.Fatalf("Platz-Rechner glaubt dem veralteten Anspruch: aktiv = %q", st.Active)
	}
	a.n.mu.Lock()
	seq := a.n.activeSeq
	a.n.mu.Unlock()
	if seq <= 9 {
		t.Fatalf("Zähler %d zieht nicht über den fremden Wert", seq)
	}
	b.n.learnActive("rechner-b", "9") // B hielt sich selbst für aktiv
	b.n.learnActive("rechner-a", strconv.FormatUint(seq, 10))
	if st := b.n.Status(); st.Active != "rechner-a" {
		t.Fatalf("B lernt die Maus nicht zurück: aktiv = %q", st.Active)
	}
}

// Ohne Einstellung verleiht nur der Platz-Rechner sein Mikrofon; „aus“ sperrt auch ihn, „alle“ öffnet jeden.
func TestMicLentOnlyBySeatByDefault(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		seat bool
		lend string
		ok   bool
	}{{true, "", true}, {false, "", false}, {true, config.LendOff, false}, {false, config.LendAll, true}} {
		a := start(t, "rechner-a", c.seat, nil, func(cfg *config.Config) { cfg.Dictation.Lend = c.lend })
		b := start(t, "rechner-b", !c.seat, nil, nil)
		link(a, b, trust.Left)
		p, _ := b.n.store.Get("rechner-a")
		_, _, err := channel.NewClient(b.id, b.n.store).Call(ctx, p, "aufnahme", map[string]string{"aktion": "start"}, nil, 0, 1<<10)
		if (err == nil) != c.ok || (a.desk.Recorded == 1) != c.ok {
			t.Fatalf("platz=%v verleihen=%q: err=%v aufgenommen=%d", c.seat, c.lend, err, a.desk.Recorded)
		}
		if c.ok && len(a.desk.Notices()) == 0 {
			t.Fatal("Aufnahme für einen Nachbarn ohne Hinweis")
		}
	}
}

// Entkoppelt ein Nachbar mitten in der Aufnahme, endet sie und die Datei ist weg.
func TestFarewellEndsRecordingAndRemovesFile(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	ctx := context.Background()
	p, _ := b.n.store.Get("rechner-a")
	c := channel.NewClient(b.id, b.n.store)
	if _, _, err := c.Call(ctx, p, "aufnahme", map[string]string{"aktion": "start"}, nil, 0, 1<<10); err != nil {
		t.Fatal(err)
	}
	a.n.mu.Lock()
	rec := a.n.recordings["rechner-b"]
	a.n.mu.Unlock()
	if rec == nil {
		t.Fatal("Voraussetzung: Aufnahme läuft")
	}
	if _, _, err := c.Call(ctx, p, "abmelden", nil, nil, 0, 1<<10); err != nil {
		t.Fatal(err)
	}
	a.n.mu.Lock()
	left := len(a.n.recordings)
	a.n.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d Aufnahmen laufen nach dem Entkoppeln", left)
	}
	if _, err := os.Stat(rec.path); !os.IsNotExist(err) {
		t.Fatalf("Aufnahme liegt noch da: %v", err)
	}
}

// Ohne eigenen Ordner landen Aufnahmen in einem privaten Ordner, nicht im gemeinsamen /tmp.
func TestRecordingDirIsPrivate(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	d, err := privateTempDir()
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(d)
	if err != nil || fi.Mode().Perm() != 0o700 || strings.HasPrefix(d, os.TempDir()+"/seamwalk") {
		t.Fatalf("%s %v %v", d, fi.Mode(), err)
	}
}

// Ein Übergang mit eigenem Modus: A sperrt den Weg zu B, der zu C bleibt nahtlos. Die Taste öffnet einen gesperrten
// Übergang nicht; „umschalten“ für B allein lässt C und den allgemeinen Modus in Ruhe.
func TestPeerEdgeOnlyThatTransition(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	c := start(t, "rechner-c", false, nil, nil)
	link(a, b, trust.Left)
	link(a, c, trust.Right)
	up(a, b)
	up(a, c)
	a.n.Reload()
	open := func(side input.Side) bool { return a.edgeKind(side) == input.EdgeGrab }
	if !open(input.Left) || !open(input.Right) {
		t.Fatal("nahtlos: Streifen fehlen")
	}
	if err := a.n.SetPeerEdge("rechner-b", config.EdgeLocked); err != nil {
		t.Fatal(err)
	}
	if open(input.Left) || !open(input.Right) {
		t.Fatal("gesperrt: nur der Übergang zu B soll zu sein")
	}
	if p, _ := a.n.store.Get("rechner-b"); p.Edge != config.EdgeLocked {
		t.Fatalf("nicht in peers.json: %q", p.Edge)
	}
	a.n.EdgeCommand("druecken")
	if open(input.Left) {
		t.Fatal("gesperrt öffnet mit der Taste")
	}
	a.n.EdgeCommand("loslassen")
	if err := a.n.SetPeerEdge("rechner-b", config.EdgeToggle); err != nil {
		t.Fatal(err)
	}
	a.n.EdgeCommand("wechseln")
	if !open(input.Left) || !open(input.Right) || a.n.Status().Edge != config.EdgeSeamless {
		t.Fatalf("wechseln mit eigenem umschalten: links %v, rechts %v, allgemein %s", open(input.Left), open(input.Right), a.n.Status().Edge)
	}
	a.n.EdgeCommand("wechseln")
	if open(input.Left) || !open(input.Right) {
		t.Fatal("zweites wechseln sperrt den Übergang zu B nicht wieder")
	}
	st := a.n.Status()
	for _, nb := range st.Neighbours {
		if nb.Name == "rechner-b" && (nb.Edge != config.EdgeToggle || nb.Open) {
			t.Fatalf("Status B: %+v", nb)
		}
		if nb.Name == "rechner-c" && (nb.Edge != "" || !nb.Open) {
			t.Fatalf("Status C: %+v", nb)
		}
	}
	if err := a.n.SetPeerEdge("rechner-b", PeerEdgeDefault); err != nil || !open(input.Left) {
		t.Fatalf("standard öffnet nicht wieder: %v", err)
	}
	if err := a.n.SetPeerEdge("rechner-b", "offen"); err == nil {
		t.Fatal("unbekannter Modus angenommen")
	}
	if err := a.n.SetPeerEdge("rechner-x", config.EdgeLocked); err == nil {
		t.Fatal("ungekoppelter Rechner angenommen")
	}
}

// Ein Nachbar kann den Zähler „wer hat die Maus“ nicht an einen Rand treiben, hinter dem kein Wechsel mehr gewinnt:
// Nach jedem gemeldeten Wert, auch dem früheren Grenzwert 2^62−1 und Sprüngen bis knapp an den halben Zählerraum,
// gewinnt der nächste echte Wechsel wieder bei allen. Ein Wert mehr als den halben Raum voraus gilt als älter.
func TestActiveCounterNeverRunsOut(t *testing.T) {
	for _, seat := range []bool{true, false} {
		t.Run(fmt.Sprintf("platz=%v", seat), func(t *testing.T) {
			// Each round jumps the counter by almost half its space, so a ping still in flight from the round
			// before carries a value that looks newer again (serial arithmetic). Only the pings of the test may run:
			// a background round kicked by a net report pushed a seat machine exactly half the space away from c (O872).
			a := startQuiet(t, "rechner-a", seat)
			b := startQuiet(t, "rechner-b", false)
			c := startQuiet(t, "rechner-c", false)
			link(a, b, trust.Left)
			link(a, c, trust.Right)
			seqOf := func(x *testNode) uint64 {
				x.n.mu.Lock()
				defer x.n.mu.Unlock()
				return x.n.activeSeq
			}
			for round := 0; round < 5; round++ {
				poison := uint64(1<<62 - 1) // der größte Wert, den die alte Grenze noch annahm
				if round > 0 {
					poison = seqOf(a) + seqAhead - 2 // so weit voraus, dass auch der Wert +1 des Platz-Rechners noch „neuer“ ist
				}
				// b holds the value as its own state too, not only in this one ping. Otherwise b keeps a counter from an
				// earlier round: if a.PingAll computed its ping to b only after c had answered (goroutine order), b got
				// poison+1, exactly half the space ahead of its value, and kept the old one. Two rounds later that old
				// value is 2 ahead of the new poison, so b's answer won at a (O872).
				b.n.mu.Lock()
				b.n.active, b.n.activeSeq = "rechner-b", poison
				b.n.mu.Unlock()
				meta := b.n.pingMeta("rechner-a")
				if _, err := call(t, b, "rechner-a", "ping", meta, nil, 0); err != nil {
					t.Fatal(err)
				}
				c.n.PingAll(context.Background()) // c lernt den Stand von a
				c.n.setActive("rechner-c")        // ein echter Wechsel auf c
				a.n.PingAll(context.Background())
				want := "rechner-c"
				if seat {
					want = "rechner-a" // der Platz-Rechner ohne Besuch hält die Maus, sein Zähler zieht darüber
					c.n.PingAll(context.Background())
				}
				if ga, gc := a.n.Status().Active, c.n.Status().Active; ga != want || gc != want {
					t.Fatalf("Runde %d nach Zähler %d: a sieht %q, c sieht %q, erwartet %q (Zähler a=%d b=%d c=%d)", round, poison, ga, gc, want, seqOf(a), seqOf(b), seqOf(c))
				}
			}
			before, active := seqOf(a), a.n.Status().Active
			a.n.learnActive("rechner-b", strconv.FormatUint(before+seqAhead, 10)) // mehr als den halben Raum voraus
			a.n.raiseSeq(strconv.FormatUint(before+seqAhead+1, 10))
			if seqOf(a) != before || a.n.Status().Active != active {
				t.Fatalf("Wert weit voraus angenommen: Zähler %d (vorher %d), aktiv %q", seqOf(a), before, a.n.Status().Active)
			}
		})
	}
}

// Zu große Dateien und Dateien, die die Platte bis auf weniger als 1 GiB füllen würden, werden abgelehnt.
func TestFileSizeAndDiskLimits(t *testing.T) {
	old := freeBytes
	t.Cleanup(func() { freeBytes = old })
	freeBytes = func(string) (int64, error) { return 3 << 30, nil }
	dir := t.TempDir()
	for size, ok := range map[int64]bool{0: true, 2 << 30: true, 2<<30 + 1: false, -1: false, MaxFile + 1: false} {
		if err := fitsOnDisk(dir, size, 0); (err == nil) != ok {
			t.Errorf("Größe %d: %v", size, err)
		}
	}
	freeBytes = func(string) (int64, error) { return 1 << 40, nil }
	if err := fitsOnDisk(dir, MaxFile+1, 0); err == nil {
		t.Error("über MaxFile angenommen")
	}
}

// sendHeld startet count Dateien von b an a, deren Inhalt erst nach go() fließt, und liefert dann ihre Fehler.
func sendHeld(t *testing.T, a, b *testNode, count int, size int64) (start func() []error) {
	t.Helper()
	pa, _ := b.n.store.Get(a.cfg.Name)
	var wg sync.WaitGroup
	var pws []*io.PipeWriter
	errs := make([]error, count)
	for i := range count {
		pr, pw := io.Pipe()
		pws = append(pws, pw)
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, errs[i] = b.n.client.Call(context.Background(), pa, "datei", map[string]string{"name": "f" + strconv.Itoa(i)}, pr, size, 1<<10)
		}()
	}
	return func() []error {
		time.Sleep(300 * time.Millisecond) // alle Köpfe sind angekommen, keine Übertragung ist fertig
		for _, pw := range pws {
			pw.Write(make([]byte, size))
			pw.Close()
		}
		wg.Wait()
		return errs
	}
}

// Gleichzeitige Dateien teilen sich den Platz über der Reserve: Was laufende Übertragungen noch schreiben, ist
// vorgemerkt, so bleibt DiskReserve frei, auch wenn mehrere Dateien zugleich ankommen.
func TestConcurrentFilesShareDiskReserve(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	dir := a.cfg.DownloadDir()
	used := func() int64 {
		var sum int64
		ents, _ := os.ReadDir(dir)
		for _, e := range ents {
			if fi, err := e.Info(); err == nil {
				sum += fi.Size()
			}
		}
		return sum
	}
	const room, size = 1000, 800
	old := freeBytes
	t.Cleanup(func() { freeBytes = old })
	freeBytes = func(string) (int64, error) { return DiskReserve + room - used(), nil }
	errs := sendHeld(t, a, b, 3, size)()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		} else if !strings.Contains(err.Error(), "zu wenig Platz") {
			t.Fatalf("falscher Grund: %v", err)
		}
	}
	if ok != 1 || used() > room {
		t.Fatalf("%d Dateien angenommen, %d Bytes geschrieben bei %d Bytes Platz über der Reserve", ok, used(), room)
	}
}

// Vorgemerkt bleibt nur, was eine laufende Übertragung noch schreiben wird: Was schon in der Datei steht, zählt der
// freie Platz selbst. Sonst würde eine fast fertige große Datei jede weitere abweisen.
func TestDiskReservationCountsOnlyUnwrittenBytes(t *testing.T) {
	n := &Node{incoming: map[*incomingFile]bool{}}
	var written atomic.Int64
	old := freeBytes
	t.Cleanup(func() { freeBytes = old })
	freeBytes = func(string) (int64, error) { return DiskReserve + 1000 - written.Load(), nil }
	first, err := n.reserveDisk(t.TempDir(), "rechner-b", 800)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.reserveDisk(t.TempDir(), "rechner-c", 300); err == nil {
		t.Fatal("zweite Datei trotz Vormerkung angenommen")
	}
	w := countingWriter{io.Discard, &first.written}
	w.Write(make([]byte, 600))
	written.Store(600) // so viel steht jetzt auf der Platte
	if _, err := n.reserveDisk(t.TempDir(), "rechner-c", 200); err != nil {
		t.Fatalf("200 Bytes passen (400 frei, 200 vorgemerkt): %v", err)
	}
	n.releaseDisk(first)
	if len(n.incoming) != 1 {
		t.Fatalf("%d Vormerkungen nach der Freigabe", len(n.incoming))
	}
}

// Ein Nachbar schickt höchstens MaxFilesPerPeer Dateien gleichzeitig; ist eine fertig, geht die nächste.
func TestFilesPerPeerAreLimited(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	errs := sendHeld(t, a, b, MaxFilesPerPeer+1, 10)()
	refused := 0
	for _, err := range errs {
		if err != nil {
			if !strings.Contains(err.Error(), "gleichzeitig") {
				t.Fatalf("falscher Grund: %v", err)
			}
			refused++
		}
	}
	if refused != 1 {
		t.Fatalf("%d von %d gleichzeitigen Dateien abgelehnt, erwartet 1", refused, MaxFilesPerPeer+1)
	}
	if errs := sendHeld(t, a, b, 1, 10)(); errs[0] != nil {
		t.Fatalf("nach dem Ende der Übertragungen abgelehnt: %v", errs[0])
	}
}

// `seamwalk pruefen` und `nachbarn` pingen ohne Angaben. Das darf beim Nachbarn nichts von dem löschen, was der Dienst
// dort gemeldet hat: sonst schließt sich die Kante, bis der nächste Ping des Dienstes kommt.
func TestBarePingKeepsCapabilities(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	up(a, b)
	caps := func() string {
		a.n.mu.Lock()
		defer a.n.mu.Unlock()
		return fmt.Sprintf("eingabe=%v belegung=%v eck=%v", a.n.canInput["rechner-b"], a.n.canKeymap["rechner-b"], a.n.canCorner["rechner-b"])
	}
	a.n.mu.Lock()
	a.n.why["rechner-b"] = "Dienst läuft dort nicht" // alter Grund aus einem früheren Fehlschlag
	a.n.mu.Unlock()
	before, edge := caps(), a.edgeKind(input.Left)
	if !a.n.canInput["rechner-b"] || edge == input.EdgeOff {
		t.Fatalf("Ausgangslage falsch: %s, Kante %v", before, edge)
	}
	p, _ := b.n.store.Get("rechner-a")
	if _, _, err := channel.NewClient(b.id, b.n.store).Call(context.Background(), p, "ping", nil, nil, 0, 1<<10); err != nil {
		t.Fatal(err)
	}
	if after := caps(); after != before {
		t.Fatalf("nackter Ping hat Fähigkeiten geändert: vorher %s, nachher %s", before, after)
	}
	if got := a.edgeKind(input.Left); got != edge {
		t.Fatalf("Kante zu rechner-b nach nacktem Ping %v, vorher %v", got, edge)
	}
	if st := a.n.Status(); st.Neighbours[0].Why != "" {
		t.Fatalf("erreichbar, aber noch ein Grund: %q", st.Neighbours[0].Why)
	}
}

// Kann ein Nachbar die neuere Anordnung nicht übernehmen (Seite dort belegt), erfährt es der Rechner, der sie
// gesetzt hat, statt weiter „übernimmt es“ anzunehmen; beide nennen einen Befehl, der geht.
func TestRefusedDriftIsReportedBack(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	c := start(t, "rechner-c", false, nil, nil)
	e := start(t, "rechner-e", false, nil, nil)
	link(a, c, trust.Bottom) // a: c unten; c: a oben
	link(a, e, trust.Right)  // a: e rechts
	up(a, c)
	up(a, e)
	// Auf c (neuer): a steht links von c – dann sähe a c rechts, wo e steht.
	// Echte Rechner haben immer eine Zeit: a älter, c neuer.
	a.n.store.Update("rechner-c", func(p *trust.Peer) { p.SideSet = time.Now().UnixMilli() })
	c.n.store.Update("rechner-a", func(p *trust.Peer) {
		p.Side, p.SideThere, p.SideSet = trust.Left, "", time.Now().UnixMilli()+1000
	})
	a.n.PingAll(context.Background())
	if p, _ := a.n.store.Get("rechner-c"); p.Side != trust.Bottom {
		t.Fatalf("a hat c auf die Seite von e gestellt: %+v", p)
	}
	a.n.mu.Lock()
	da := a.n.drift["rechner-c"]
	a.n.mu.Unlock()
	if !strings.Contains(da, "nicht übernommen") || !strings.Contains(da, "abgleichen auf rechner-c") {
		t.Fatalf("Hinweis auf a: %q", da)
	}
	c.n.PingAll(context.Background())
	c.n.mu.Lock()
	dc := c.n.drift["rechner-a"]
	c.n.mu.Unlock()
	if !strings.Contains(dc, "konnte die Anordnung von hier nicht übernehmen") {
		t.Fatalf("c erfährt nicht, dass a abgelehnt hat: %q", dc)
	}
}

// Nach einem gelungenen Umstellen sehen beide es gleich: Ein alter Abgleich-Hinweis verschwindet sofort.
func TestArrangeClearsDrift(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	up(a, b)
	a.n.mu.Lock()
	a.n.drift["rechner-b"] = "rechner-b sieht die Anordnung anders"
	a.n.mu.Unlock()
	if err := a.n.Arrange(context.Background(), "rechner-b", trust.Top, ""); err != nil {
		t.Fatal(err)
	}
	if st := a.n.Status(); st.Neighbours[0].Drift != "" {
		t.Fatalf("Hinweis steht noch: %q", st.Neighbours[0].Drift)
	}
}

// ---- Wirkung nur, solange der Absender gekoppelt ist (Audit 2026-12-20, S02) ----

// heldRequest schickt als b an a einen Kopf und einen Teil der Nutzdaten und lässt die Verbindung offen.
func heldRequest(t *testing.T, a, b *testNode, h channel.Header, part []byte) *tls.Conn {
	t.Helper()
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{b.id.Cert}, InsecureSkipVerify: true}
	c, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(a.port), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	line, _ := json.Marshal(h)
	if _, err := c.Write(append(append(line, '\n'), part...)); err != nil {
		t.Fatal(err)
	}
	return c
}

// unpairOn entkoppelt b auf a wie Reload nach `seamwalk entkoppeln`: Eintrag weg, dann forget.
func unpairOn(t *testing.T, a *testNode, name string) {
	t.Helper()
	p, ok := a.n.store.Get(name)
	if !ok {
		t.Fatalf("%s nicht gekoppelt", name)
	}
	if err := a.n.store.Remove(name); err != nil {
		t.Fatal(err)
	}
	a.n.forget(p, "entkoppelt")
}

// finishHeld schickt den Rest der Nutzdaten und liest, was zurückkommt (Antwortzeile oder Fehler).
func finishHeld(c *tls.Conn, rest []byte) string {
	c.Write(rest)
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := bufio.NewReader(c).ReadString('\n')
	return fmt.Sprintf("%q err=%v", line, err)
}

// Eine Zwischenablage, deren letzte Bytes erst nach dem Entkoppeln kommen, wird nicht gesetzt.
func TestClipboardRequestCutOffByUnpair(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	payload := []byte("Text von rechner-b")
	c := heldRequest(t, a, b, channel.Header{Kind: "zwischenablage", Meta: map[string]string{"typ": "text/plain"},
		Length: int64(len(payload))}, payload[:len(payload)-1])
	time.Sleep(200 * time.Millisecond) // der Handler liest schon
	unpairOn(t, a, "rechner-b")
	got := finishHeld(c, payload[len(payload)-1:])
	if string(a.desk.Clip().Data) == string(payload) {
		t.Fatalf("entkoppelter Rechner setzt die Zwischenablage (Antwort %s)", got)
	}
}

// Eine Datei, deren letzte Bytes erst nach dem Entkoppeln kommen, wird nicht abgelegt.
func TestFileRequestCutOffByUnpair(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	c := heldRequest(t, a, b, channel.Header{Kind: "datei", Meta: map[string]string{"name": "spaet.txt"}, Length: 3}, []byte("ab"))
	time.Sleep(200 * time.Millisecond)
	unpairOn(t, a, "rechner-b")
	got := finishHeld(c, []byte("c"))
	// Der Client sieht EOF, sobald DropPeer schließt; die Teildatei entfernt der Handler erst danach.
	if left := entriesAfter(a.cfg.DownloadDir(), 2*time.Second); len(left) > 0 {
		t.Fatalf("entkoppelter Rechner legt %s ab (Antwort %s)", left[0].Name(), got)
	}
}

// entriesAfter wartet bis zu wait, bis dir leer ist, und liefert, was dann noch darin liegt.
func entriesAfter(dir string, wait time.Duration) []os.DirEntry {
	deadline := time.Now().Add(wait)
	for {
		entries, _ := os.ReadDir(dir)
		if len(entries) == 0 || time.Now().After(deadline) {
			return entries
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Kamen die Nutzdaten ganz an und ist der Absender inzwischen entkoppelt, wirken handleClip und handleFile nicht:
// keine Zwischenablage, keine Datei, keine Meldung.
func TestEffectsNeedPeerStillPaired(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	from, _ := a.n.store.Get("rechner-b")
	unpairOn(t, a, "rechner-b")
	req := func(kind string, meta map[string]string, body string) *channel.Request {
		return &channel.Request{Header: channel.Header{Kind: kind, Meta: meta, Length: int64(len(body))}, From: from,
			Body: strings.NewReader(body)}
	}
	if resp := a.n.handleClip(context.Background(), req("zwischenablage", map[string]string{"typ": "text/plain"}, "neu")); resp.Err == nil || string(a.desk.Clip().Data) == "neu" {
		t.Fatalf("Zwischenablage eines Entkoppelten gesetzt: %v, %q", resp.Err, a.desk.Clip().Data)
	}
	if resp := a.n.handleFile(context.Background(), req("datei", map[string]string{"name": "spaet.txt"}, "abc")); resp.Err == nil {
		t.Fatalf("Datei eines Entkoppelten angenommen: %v", resp.Meta)
	}
	if entries, _ := os.ReadDir(a.cfg.DownloadDir()); len(entries) > 0 {
		t.Fatalf("Datei eines Entkoppelten liegt im Zielordner: %s", entries[0].Name())
	}
	if n := len(a.desk.Notices()); n > 0 {
		t.Fatalf("%d Meldungen für einen Entkoppelten", n)
	}
}
