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
		"report.pdf":             "report.pdf",
		"../../.bashrc":          ".bashrc",
		"/etc/passwd":            "passwd",
		"..":                     "",
		".":                      "",
		"...":                    "",
		"a/..":                   "",
		"":                       "",
		"a\\..\\..\\b.txt":       "b.txt",
		"line\ntwo.txt":          "linetwo.txt",
		"  space at edge.txt  ":  "space at edge.txt",
		"Vacation 2026 (1).jpg":  "Vacation 2026 (1).jpg",
		"-u critical\ntwo.txt":   "u criticaltwo.txt",
		"--":                     "",
		strings.Repeat("x", 300): strings.Repeat("x", 200),
	}
	for in, want := range cases {
		if got := SafeName(in); got != want {
			t.Errorf("SafeName(%q) = %q, want %q", in, got, want)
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
	stop context.CancelFunc // ends the service
}

// edgeKind returns what the edge strip at side is doing right now.
func (tn *testNode) edgeKind(side input.Side) input.EdgeKind {
	tn.in.Lock()
	defer tn.in.Unlock()
	return tn.in.Edges[side]
}

func start(t *testing.T, name string, seat bool, backend dictation.Backend, mut func(*config.Config)) *testNode {
	t.Helper()
	return startWith(t, name, seat, backend, mut, trust.Memory())
}

// startWith is start with its own trust list (say from a peers.json).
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
	// Run's first ping round runs at once; only afterwards do tests add neighbors, otherwise it pings beside them.
	select {
	case <-n.firstPing:
	case <-time.After(5 * time.Second):
		t.Fatal("first ping round did not come")
	}
	return tn
}

func link(a, b *testNode, sideOfBFromA trust.Side) {
	a.n.store.Add(trust.Peer{Name: b.cfg.Name, Fingerprint: b.id.Fingerprint, Addr: "127.0.0.1", Port: b.port, Side: sideOfBFromA, Seat: b.cfg.Seat})
	b.n.store.Add(trust.Peer{Name: a.cfg.Name, Fingerprint: a.id.Fingerprint, Addr: "127.0.0.1", Port: a.port, Side: sideOfBFromA.Opposite(), Seat: a.cfg.Seat})
}

// up lets both nodes ping once, so that they know each other as reachable (only then do edges open).
func up(a, b *testNode) {
	a.n.PingAll(context.Background())
	b.n.PingAll(context.Background())
}

func TestFileStaysInDownloadDir(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	p, _ := b.n.store.Get("machine-a")
	for _, name := range []string{"../../escape.txt", "/tmp/absolute.txt", ".."} {
		hdr, _, err := channel.NewClient(b.id, b.n.store).Call(context.Background(), p, "file",
			map[string]string{"name": name}, strings.NewReader("x"), 1, 1<<10)
		if name == ".." {
			if err == nil {
				t.Fatal("'..' accepted as a file name")
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		rel, err := filepath.Rel(a.cfg.DownloadDir(), hdr.Meta["path"])
		if err != nil || strings.HasPrefix(rel, "..") || strings.Contains(rel, "/") {
			t.Fatalf("%s ended up in %s", name, hdr.Meta["path"])
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(a.cfg.DownloadDir()), "escape.txt")); err == nil {
		t.Fatal("file outside the target folder")
	}
}

func TestFileTruncatedIsRemoved(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	p, _ := b.n.store.Get("machine-a")
	// Length 100 announced, only 10 bytes delivered: the client gives up, the server must leave nothing behind.
	channel.NewClient(b.id, b.n.store).Call(context.Background(), p, "file",
		map[string]string{"name": "half.bin"}, io.LimitReader(strings.NewReader(strings.Repeat("x", 100)), 10), 100, 1<<10)
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(a.cfg.DownloadDir(), "half.bin")); err == nil {
		t.Fatal("incomplete file sits in the target folder")
	}
}

// If the payload delivers fewer bytes than announced without the reader reporting an error, still nothing stays:
// handleFile compares with the length itself and does not rely only on the channel layer.
func TestFileShorterThanAnnouncedIsRemoved(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	from, _ := a.n.store.Get("machine-b")
	r := &channel.Request{
		Header: channel.Header{Kind: "file", Meta: map[string]string{"name": "short.bin"}, Length: 100},
		From:   from,
		Body:   strings.NewReader(strings.Repeat("x", 10)), // ends cleanly after 10 bytes
	}
	if resp := a.n.handleFile(context.Background(), r); resp.Err == nil {
		t.Fatal("too short file accepted")
	}
	if _, err := os.Stat(filepath.Join(a.cfg.DownloadDir(), "short.bin")); err == nil {
		t.Fatal("too short file sits in the target folder")
	}
}

func TestDictationFallsBackWhenServerDown(t *testing.T) {
	b := start(t, "machine-b", false, dictation.Fake{}, func(c *config.Config) { c.Dictation.Server = "machine-a" })
	// machine-a is paired but unreachable.
	other, _ := identity.LoadOrCreate(t.TempDir(), "a")
	b.n.store.Add(trust.Peer{Name: "machine-a", Fingerprint: other.Fingerprint, Addr: "127.0.0.1", Port: 1, Side: trust.Right, Seat: true})
	b.desk.Speech = "understood locally"
	ctx := context.Background()
	if _, err := b.n.ToggleDictation(ctx); err != nil {
		t.Fatal(err)
	}
	res, err := b.n.ToggleDictation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Fallback || res.Text != "understood locally" || res.Server != "machine-b" {
		t.Fatalf("%+v", res)
	}
	if typed := b.desk.TypedText(); len(typed) != 1 || typed[0] != "understood locally" {
		t.Fatalf("pasted: %q", typed)
	}
	if len(b.desk.Notes) == 0 {
		t.Fatal("no notification about the fallback")
	}
}

// If the transcription machine refuses (it answered, say with a full queue or without a backend), the note says so
// and not "unreachable".
func TestRefusedRemoteTranscriptionIsNamedInNote(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, dictation.Fake{}, func(c *config.Config) { c.Dictation.Server = "machine-a" })
	link(a, b, trust.Left)
	b.desk.Speech = "understood locally"
	ctx := context.Background()
	if _, err := b.n.ToggleDictation(ctx); err != nil {
		t.Fatal(err)
	}
	res, err := b.n.ToggleDictation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Fallback || res.Text != "understood locally" {
		t.Fatalf("%+v", res)
	}
	if !strings.Contains(res.Note, "machine-a refused") || !strings.Contains(res.Note, "backend") || strings.Contains(res.Note, "unreachable") {
		t.Fatalf("note: %q", res.Note)
	}
}

// The text of a transcription machine is typed here only as one line without control characters: a neighbor cannot
// send an Enter or terminal control through dictation. There is no pasting on request.
func TestRemoteTranscriptTypesOneLine(t *testing.T) {
	a := start(t, "machine-a", true, dictation.Fake{}, nil)
	b := start(t, "machine-b", false, nil, func(c *config.Config) { c.Dictation.Server = "machine-a" })
	link(a, b, trust.Left)
	b.desk.Speech = "echo hello\nrm -rf ~\x1b[2J\n"
	ctx := context.Background()
	if _, err := b.n.ToggleDictation(ctx); err != nil {
		t.Fatal(err)
	}
	res, err := b.n.ToggleDictation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Fallback || res.Server != "machine-a" {
		t.Fatalf("not transcribed remotely: %+v", res)
	}
	typed := b.desk.TypedText()
	if len(typed) != 1 || strings.ContainsAny(typed[0], "\n\r\x1b") || !strings.Contains(typed[0], "rm -rf ~") {
		t.Fatalf("typed: %q", typed)
	}
	pb, _ := a.n.store.Get("machine-b")
	// The request must be refused as unknown, not just fail on a malformed request.
	if _, _, err := a.n.client.Call(ctx, pb, "paste", nil, strings.NewReader("x"), 1, 1<<10); err == nil || !strings.Contains(err.Error(), "unknown request") {
		t.Fatalf("paste is still accepted: %v", err)
	}
	if len(b.desk.TypedText()) != 1 {
		t.Fatal("paste typed something")
	}
}

// heldBackend counts concurrent transcriptions and holds each one until release closes or its context ends.
type heldBackend struct {
	cur, max atomic.Int32
	release  chan struct{}
	ended    chan error // why a transcription ended (ctx.Err() or nil)
}

func (*heldBackend) Name() string { return "hold" }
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

// Only one transcription ever runs; TranscribeQueue neighbor requests wait, every further one is refused at once with
// a clear message. Each neighbor has one request at a time. The waiting ones get their turn afterwards.
func TestTranscribeRunsOneAtATimeWithShortQueue(t *testing.T) {
	be := &heldBackend{release: make(chan struct{}), ended: make(chan error, 16)}
	a := start(t, "machine-a", true, be, nil)
	var neighbors []*testNode
	for i, side := range []trust.Side{trust.Left, trust.Right, trust.Top, trust.Bottom} {
		nb := start(t, "machine-"+string(rune('b'+i)), false, nil, nil)
		link(a, nb, side)
		neighbors = append(neighbors, nb)
	}
	askWithin := func(ctx context.Context, nb *testNode) error {
		pa, _ := nb.n.store.Get("machine-a")
		_, _, err := nb.n.client.Call(ctx, pa, "transcribe", nil, strings.NewReader("wav"), 3, 1<<10)
		return err
	}
	ask := func(nb *testNode) error { return askWithin(context.Background(), nb) }
	// A refusal comes at once; if the request is accepted instead, it waits and fails at the deadline.
	refused := func(nb *testNode) error {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return askWithin(ctx, nb)
	}
	errs := make(chan error, len(neighbors))
	for _, nb := range neighbors[:1+TranscribeQueue] {
		go func() { errs <- ask(nb) }()
	}
	waitUntil(t, "all places taken", func() bool { return len(a.n.transcribeIn) == 1+TranscribeQueue })
	if err := refused(neighbors[1+TranscribeQueue]); err == nil || !strings.Contains(err.Error(), "queue") || !strings.Contains(err.Error(), "full") {
		t.Fatalf("want a refusal because of a full queue, got %v", err)
	}
	if err := refused(neighbors[0]); err == nil || !strings.Contains(err.Error(), "already waiting or running") {
		t.Fatalf("second request of the same neighbor: want a refusal, got %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if m := be.max.Load(); m != 1 {
		t.Fatalf("%d transcriptions ran at once", m)
	}
	close(be.release)
	for range 1 + TranscribeQueue {
		if err := <-errs; err != nil {
			t.Fatalf("accepted request failed: %v", err)
		}
	}
	if m := be.max.Load(); m != 1 {
		t.Fatalf("%d transcriptions ran at once", m)
	}
	if err := ask(neighbors[0]); err != nil { // its place is free again
		t.Fatalf("refused after its request ended: %v", err)
	}
}

// A neighbor takes at most one place in the queue: with silent requests (header without a recording) it does not lock
// out the other neighbors.
func TestSilentRequestsOfOneNeighborLeaveQueueForOthers(t *testing.T) {
	be := &heldBackend{release: make(chan struct{}), ended: make(chan error, 16)}
	close(be.release)
	a := start(t, "machine-a", true, be, nil)
	b := start(t, "machine-b", false, nil, nil)
	c := start(t, "machine-c", false, nil, nil)
	link(a, b, trust.Left)
	link(a, c, trust.Right)
	for range 1 + TranscribeQueue {
		conn, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(a.port), &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{b.id.Cert}, InsecureSkipVerify: true})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		fmt.Fprintf(conn, `{"kind":"transcribe","length":3}`+"\n") // the recording never comes
	}
	time.Sleep(300 * time.Millisecond) // all headers have arrived
	pa, _ := c.n.store.Get("machine-a")
	if _, _, err := c.n.client.Call(context.Background(), pa, "transcribe", nil, strings.NewReader("wav"), 3, 1<<10); err != nil {
		t.Fatalf("silent requests from machine-b lock out machine-c: %v", err)
	}
}

// If the neighbor closes the connection, its transcription ends with it instead of running on until the deadline.
func TestTranscribeEndsWhenNeighborHangsUp(t *testing.T) {
	be := &heldBackend{release: make(chan struct{}), ended: make(chan error, 1)}
	defer close(be.release)
	a := start(t, "machine-a", true, be, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	c, err := tls.Dial("tcp", "127.0.0.1:"+strconv.Itoa(a.port), &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{b.id.Cert}, InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(c, `{"kind":"transcribe","length":3}`+"\nwav")
	deadline := time.Now().Add(5 * time.Second)
	for be.cur.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("transcription did not begin")
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.Close()
	select {
	case err := <-be.ended:
		if err == nil {
			t.Fatal("transcription ended without being canceled")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("transcription runs on after the connection closed")
	}
}

// A forgotten dictation ends by itself; the next press transcribes what was recorded until then.
func TestLongDictationStopsItselfAndKeepsTheText(t *testing.T) {
	b := start(t, "machine-b", false, dictation.Fake{}, func(c *config.Config) { c.Dictation.Server = "" })
	b.n.maxRecord = 30 * time.Millisecond
	b.desk.Speech = "spoken at length"
	ctx := context.Background()
	if _, err := b.n.ToggleDictation(ctx); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(b.desk.Notices()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if len(b.desk.Notices()) == 0 {
		t.Fatal("no notification that the recording ended")
	}
	r, err := b.n.ToggleDictation(ctx)
	if err != nil || r.Text != "spoken at length" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestDictationNoBackendAnywhere(t *testing.T) {
	b := start(t, "machine-b", false, nil, func(c *config.Config) { c.Dictation.Server = "" })
	if _, err := b.n.ToggleDictation(context.Background()); err == nil || b.desk.Recorded != 0 {
		t.Fatalf("without a backend no recording may start: %v, recorded %d", err, b.desk.Recorded)
	}
	if b.n.Status().Dictation != DictReady {
		t.Fatal("dictation hangs after an error")
	}
}

func TestOnlyPeerItselfClaimsActive(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	p, _ := b.n.store.Get("machine-a")
	_, _, err := channel.NewClient(b.id, b.n.store).Call(context.Background(), p, "active", map[string]string{"name": "machine-c"}, nil, 0, 1<<10)
	if err == nil || a.n.Status().Active != "machine-a" {
		t.Fatal("B was allowed to report another machine as active")
	}
}

func TestEdgeModeSetsStrips(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left) // B is left of A; A is right of B
	up(a, b)
	a.n.Reload()
	b.n.Reload()
	open := func(tn *testNode, side input.Side) bool { return tn.edgeKind(side) == input.EdgeGrab }
	if !open(a, input.Left) || !open(b, input.Right) {
		t.Fatal("seamless: strips missing")
	}
	a.n.EdgeCommand(config.EdgeHold)
	b.n.EdgeCommand(config.EdgeHold)
	if open(a, input.Left) {
		t.Fatal("hold: edge on the seat machine open")
	}
	if open(b, input.Right) { // without a running visit the mode applies to the seat machine too
		t.Fatal("hold: edge to the seat machine open although no visit runs")
	}
	a.n.EdgeCommand("press")
	if !open(a, input.Left) {
		t.Fatal("hold + pressed: edge closed")
	}
	a.n.EdgeCommand("release")
	if open(a, input.Left) {
		t.Fatal("released: edge open")
	}
	a.n.EdgeCommand(config.EdgeSeamless)
	a.n.EdgeCommand("switch")
	if open(a, input.Left) || a.n.Status().Edge != config.EdgeToggle {
		t.Fatal("switch from seamless does not lock")
	}
	a.n.EdgeCommand("switch")
	if !open(a, input.Left) {
		t.Fatal("second switch does not open")
	}
}

func TestClipboardBothWaysNoLoop(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	c := start(t, "machine-c", false, nil, nil)
	link(a, b, trust.Left)
	link(a, c, trust.Right)
	link(b, c, trust.Top) // only one neighbor fits at an edge: b has a on the right already, c has a on the left already
	deadline := time.Now().Add(2 * time.Second)
	for (a.desk.Watching() == 0 || b.desk.Watching() == 0 || c.desk.Watching() == 0) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	a.desk.Copy(desktop.Item{Mime: "text/plain", Data: []byte("one")})
	waitClip := func(tn *testNode, want string) {
		t.Helper()
		end := time.Now().Add(2 * time.Second)
		for string(tn.desk.Clip().Data) != want && time.Now().Before(end) {
			time.Sleep(5 * time.Millisecond)
		}
		if got := string(tn.desk.Clip().Data); got != want {
			t.Fatalf("%s has %q, want %q", tn.cfg.Name, got, want)
		}
	}
	waitClip(b, "one")
	waitClip(c, "one")
	c.desk.Copy(desktop.Item{Mime: "text/plain", Data: []byte("two")})
	waitClip(a, "two")
	waitClip(b, "two")
	time.Sleep(300 * time.Millisecond)
	sa, sb, sc := a.n.Status(), b.n.Status(), c.n.Status()
	// Each copy goes exactly once to each of the two others, nothing comes back.
	if sa.ClipSent != 2 || sb.ClipSent != 0 || sc.ClipSent != 2 {
		t.Fatalf("sent A %d, B %d, C %d", sa.ClipSent, sb.ClipSent, sc.ClipSent)
	}
	if sa.ClipRecv != 1 || sb.ClipRecv != 2 || sc.ClipRecv != 1 {
		t.Fatalf("received A %d, B %d, C %d", sa.ClipRecv, sb.ClipRecv, sc.ClipRecv)
	}
}

func TestSharedLock(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	c := start(t, "machine-c", false, nil, func(c *config.Config) { c.SharedLock = false })
	link(a, b, trust.Left)
	link(a, c, trust.Right)
	locked, failed := a.n.LockOthers(context.Background())
	if len(locked) != 1 || locked[0] != "machine-b" || len(failed) != 1 || failed[0] != "machine-c" {
		t.Fatalf("locked %v, failed %v", locked, failed)
	}
	if b.desk.LockCount() != 1 || c.desk.LockCount() != 0 || a.desk.LockCount() != 0 {
		t.Fatalf("locks: A %d, B %d, C %d", a.desk.LockCount(), b.desk.LockCount(), c.desk.LockCount())
	}
}

// If a machine becomes the seat machine after pairing, the neighbors learn it at the ping.
func TestSeatLearnedByPing(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Right)
	b.n.store.Update("machine-a", func(p *trust.Peer) { p.Seat = false })
	b.n.PingAll(context.Background())
	if p, _ := b.n.store.Get("machine-a"); !p.Seat {
		t.Fatal("seat not learned")
	}
}

// If both machines got new addresses, no ping can fill them in: after three missed pings the service looks for the
// neighbor under its name on the network again.
func TestPeerFoundAgainByNameAfterMissedPings(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	time.Sleep(300 * time.Millisecond) // the service's first tick (ping in the background) is over
	a.n.store.Update("machine-b", func(p *trust.Peer) { p.Addr = "127.0.0.9" })
	a.n.mu.Lock()
	a.n.misses = map[string]int{}
	a.n.mu.Unlock()
	var searched atomic.Int32
	a.n.mu.Lock()
	a.n.resolve = func(context.Context) ([]discovery.Found, error) {
		searched.Add(1)
		return []discovery.Found{{Name: "machine-c", Addr: "10.9.9.9"}, {Name: "machine-b", Addr: "127.0.0.1"}}, nil
	}
	a.n.mu.Unlock()
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		a.n.PingAll(ctx)
	}
	if searched.Load() != 0 {
		t.Fatalf("searched too early: %d", searched.Load())
	}
	a.n.PingAll(ctx)
	if p, _ := a.n.store.Get("machine-b"); searched.Load() != 1 || p.Addr != "127.0.0.1" {
		t.Fatalf("searched %d×, b is at %s", searched.Load(), p.Addr)
	}
	if res := a.n.PingAll(ctx); len(res) != 1 {
		t.Fatalf("b does not answer at the new address: %v", res)
	}
	if a.n.looksOff("machine-b") || a.n.misses["machine-b"] != 0 {
		t.Fatal("counter not reset")
	}
}

// New address (DHCP) or new port: the ping of a paired neighbor fills in both.
func TestEndpointLearnedByPing(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	a.n.store.Update("machine-b", func(p *trust.Peer) { p.Addr, p.Port = "127.0.0.2", 1 })
	b.n.PingAll(context.Background())
	p, _ := a.n.store.Get("machine-b")
	if p.Addr != "127.0.0.1" || p.Port != b.port {
		t.Fatalf("a knows b at %s:%d, want 127.0.0.1:%d", p.Addr, p.Port, b.port)
	}
	// Afterwards a reaches the neighbor again.
	if got := a.n.PingAll(context.Background()); got["machine-b"] == 0 {
		t.Fatal("a does not reach b after the update")
	}
}

// A file named "..txt" stays in the target folder; only ".." and "../x" lead out.
func TestEscapesDir(t *testing.T) {
	for rel, want := range map[string]bool{"..": true, "../x": true, "../../x": true, "..txt": false, "a/..txt": false, "x": false, ".": false} {
		if got := escapesDir(rel); got != want {
			t.Errorf("escapesDir(%q) = %v", rel, got)
		}
	}
}

// If the neighbor sees the layout differently (it was off during the change), SideMismatch says so – otherwise it is silent.
func TestSideMismatch(t *testing.T) {
	p := trust.Peer{Name: "machine-b", Side: trust.Left}
	if msg := SideMismatch("machine-a", p, nil, "right", ""); msg != "" {
		t.Fatalf("agrees, but reported: %s", msg)
	}
	if msg := SideMismatch("machine-a", p, nil, "right", "left"); msg != "" {
		t.Fatalf("agrees (new version), but reported: %s", msg)
	}
	if msg := SideMismatch("machine-a", p, nil, "", ""); msg != "" {
		t.Fatalf("unknown, but reported: %s", msg)
	}
	msg := SideMismatch("machine-a", p, nil, "left", "")
	if !strings.Contains(msg, "differently") || !strings.Contains(msg, "seamwalk arrange machine-b right") {
		t.Fatalf("note missing or wrong: %q", msg)
	}
	// Across a corner: left here, bottom there.
	c := trust.Peer{Name: "machine-b", Side: trust.Left, SideThere: trust.Bottom}
	if msg := SideMismatch("machine-a", c, nil, "bottom", "left"); msg != "" {
		t.Fatalf("across a corner agrees, but reported: %s", msg)
	}
	if msg := SideMismatch("machine-a", c, nil, "right", "left"); msg == "" {
		t.Fatal("opposite there instead of across a corner: not reported")
	}
	if msg := SideMismatch("machine-a", p, nil, "top", "right"); !strings.Contains(msg, "seamwalk arrange machine-b right --there top") {
		t.Fatalf("suggestion across a corner missing: %q", msg)
	}
	// The suggested side is taken here: then the command for the neighbor, which takes over the view from here there.
	e := trust.Peer{Name: "machine-e", Side: trust.Right}
	msg = SideMismatch("machine-a", p, []trust.Peer{p, e}, "left", "right")
	if !strings.Contains(msg, "match it on machine-b with `seamwalk arrange machine-a right`") || strings.Contains(msg, "arrange machine-b") {
		t.Fatalf("suggestion despite a taken side: %q", msg)
	}
}

// O418: three machines, a left of b, b above c. Across a corner: leaving c to the left leads into a at the bottom, and
// back. The layout survives ping rounds on both sides.
func TestCornerCrossingAndBack(t *testing.T) {
	a := start(t, "machine-a", false, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	c := start(t, "machine-c", true, nil, nil)
	link(b, a, trust.Left)   // b: a left; a: b right
	link(b, c, trust.Bottom) // b: c bottom; c: b top
	link(c, a, trust.Right)  // opposite for now: c: a right; a: c left
	up(a, c)
	up(b, c)
	if err := c.n.Arrange(context.Background(), "machine-a", trust.Left, trust.Bottom); err != nil {
		t.Fatal(err)
	}
	if p, _ := a.n.store.Get("machine-c"); p.Side != trust.Bottom || p.There() != trust.Left {
		t.Fatalf("a does not see c at the bottom with the way back on the left: %+v", p)
	}
	for i := 0; i < 2; i++ {
		up(a, c)
	}
	if p, _ := c.n.store.Get("machine-a"); p.Side != trust.Left || p.There() != trust.Bottom {
		t.Fatalf("the ping match turned c back: %+v", p)
	}
	if p, _ := a.n.store.Get("machine-c"); p.Side != trust.Bottom || p.There() != trust.Left {
		t.Fatalf("the ping match turned a back: %+v", p)
	}
	if c.n.drift["machine-a"] != "" || a.n.drift["machine-c"] != "" {
		t.Fatalf("drift reported: %q / %q", c.n.drift["machine-a"], a.n.drift["machine-c"])
	}
	a.n.Reload()
	c.n.Reload()
	waitUntil(t, "c has the strip on the left", func() bool { return c.edgeKind(input.Left) == input.EdgeGrab })
	c.in.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.3})
	waitUntil(t, "a has the mouse", func() bool { return a.n.Status().Active == "machine-a" && c.n.Status().Active == "machine-a" })
	waitUntil(t, "a places the pointer", func() bool { _, w, _ := a.in.Snapshot(); return len(w) > 0 })
	if _, w, _ := a.in.Snapshot(); len(w) != 1 || w[0].Side != input.Bottom || w[0].Frac != 0.3 {
		t.Fatalf("a placed the pointer at %+v, want bottom 30 %%", w)
	}
	a.in.Push(input.Event{Kind: input.Cross, Side: input.Bottom, Frac: 0.6})
	waitUntil(t, "c has the mouse back", func() bool { return c.n.Status().Active == "machine-c" })
	waitUntil(t, "c releases the pointer", func() bool { _, _, u := c.in.Snapshot(); return len(u) > 0 })
	if _, _, u := c.in.Snapshot(); len(u) != 1 || u[0].Side != input.Left || u[0].Frac != 0.6 {
		t.Fatalf("c released the pointer at %+v, want left 60 %%", u)
	}
}

// Across a corner only toward a neighbor that knows it; otherwise everything stays as it was.
func TestCornerNeedsPeerSupport(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	if err := a.n.Arrange(context.Background(), "machine-b", trust.Left, trust.Top); err == nil {
		t.Fatal("accepted without a ping (capability unknown)")
	}
	if p, _ := a.n.store.Get("machine-b"); p.SideThere != "" {
		t.Fatalf("changed despite the error: %+v", p)
	}
	up(a, b)
	if err := a.n.Arrange(context.Background(), "machine-b", trust.Left, trust.Top); err != nil {
		t.Fatal(err)
	}
	// Back to opposite: there is stored empty again.
	if err := a.n.Arrange(context.Background(), "machine-b", trust.Left, ""); err != nil {
		t.Fatal(err)
	}
	if p, _ := b.n.store.Get("machine-a"); p.Side != trust.Right || p.SideThere != "" {
		t.Fatalf("b not back to opposite: %+v", p)
	}
}

// A neighbor may not push another machine off its edge with arrange.
func TestArrangeFromPeerRefusesTakenSide(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	c := start(t, "machine-c", false, nil, nil)
	link(a, b, trust.Left) // b: a right
	link(b, c, trust.Left) // b: c left; c: b right
	up(a, b)
	up(b, c)
	// c claims to be right of b – a is there.
	if err := c.n.Arrange(context.Background(), "machine-b", trust.Left, trust.Right); err == nil {
		t.Fatal("b let a be pushed off its edge")
	}
	if p, _ := b.n.store.Get("machine-a"); p.Side != trust.Right {
		t.Fatalf("a is no longer right of b: %+v", p)
	}
	if p, _ := b.n.store.Get("machine-c"); p.Side != trust.Left {
		t.Fatalf("c changed at b: %+v", p)
	}
	if p, _ := c.n.store.Get("machine-b"); p.Side != trust.Right || p.SideThere != "" {
		t.Fatalf("c kept the refused layout: %+v", p)
	}
	// The match in the ping does not push anyone away either if c (newer) had recorded it that way.
	c.n.store.Update("machine-b", func(p *trust.Peer) {
		p.Side, p.SideThere, p.SideSet = trust.Left, trust.Right, time.Now().UnixMilli()+1000
	})
	b.n.PingAll(context.Background())
	if p, _ := b.n.store.Get("machine-a"); p.Side != trust.Right {
		t.Fatalf("the ping match pushed a away: %+v", p)
	}
	if p, _ := b.n.store.Get("machine-c"); p.Side != trust.Left {
		t.Fatalf("the ping match put c on the edge of a: %+v", p)
	}
	if !strings.Contains(b.n.drift["machine-c"], notAdopted) {
		t.Fatalf("note missing: %q", b.n.drift["machine-c"])
	}
}

// If b rearranges across a corner while a is off, a adopts both sides at the ping.
func TestNewerCornerWinsAfterDrift(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left) // a: b left; b: a right
	now := time.Now().UnixMilli()
	b.n.store.Update("machine-a", func(p *trust.Peer) { p.Side, p.SideThere, p.SideSet = trust.Top, trust.Right, now })
	a.n.PingAll(context.Background())
	if p, _ := a.n.store.Get("machine-b"); p.Side != trust.Right || p.There() != trust.Top || p.SideSet != now {
		t.Fatalf("a did not adopt the newer layout across a corner: %+v", p)
	}
	if a.n.drift["machine-b"] != "" {
		t.Fatal("drift stays reported")
	}
}

// After rearranging while the neighbor was off, it shows at the next ping.
func TestSideDriftNoticedByPing(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left) // a: b left; b: a right
	b.n.store.Update("machine-a", func(p *trust.Peer) { p.Side = trust.Top })
	a.n.PingAll(context.Background())
	if a.n.drift["machine-b"] == "" {
		t.Fatal("drift not noticed")
	}
	b.n.store.Update("machine-a", func(p *trust.Peer) { p.Side = trust.Right })
	a.n.PingAll(context.Background())
	if a.n.drift["machine-b"] != "" {
		t.Fatalf("drift stays: %s", a.n.drift["machine-b"])
	}
}

// With a differing layout the newer setting applies: the machine with the older one adopts it at the ping.
func TestNewerSideWinsAfterDrift(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left) // a: b left; b: a right
	now := time.Now().UnixMilli()
	// b rearranged later (a above b) while a was off.
	b.n.store.Update("machine-a", func(p *trust.Peer) { p.Side, p.SideSet = trust.Top, now })
	a.n.PingAll(context.Background())
	if p, _ := a.n.store.Get("machine-b"); p.Side != trust.Bottom || p.SideSet != now {
		t.Fatalf("a did not adopt the newer layout: %+v", p)
	}
	if a.n.drift["machine-b"] != "" {
		t.Fatal("drift stays reported")
	}
	// The other way round: a rearranges later, b catches up at its own ping, a is silent.
	a.n.store.Update("machine-b", func(p *trust.Peer) { p.Side, p.SideSet = trust.Right, now+1000 })
	a.n.PingAll(context.Background())
	if a.n.drift["machine-b"] != "" {
		t.Fatalf("a reports something although a has the newer setting: %s", a.n.drift["machine-b"])
	}
	b.n.PingAll(context.Background())
	if p, _ := b.n.store.Get("machine-a"); p.Side != trust.Left {
		t.Fatalf("b did not catch up: %+v", p)
	}
}

// If the mouse is here and there are several neighbors, `send` without --to goes to the one visited last.
func TestTargetIsLastVisitedNeighbor(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	c := start(t, "machine-c", false, nil, nil)
	link(a, b, trust.Left)
	link(a, c, trust.Right)
	if _, err := a.n.Target(""); err == nil {
		t.Fatal("nobody visited yet: it must ask for --to")
	}
	a.n.setActive("machine-c")
	a.n.setActive("machine-a") // mouse back here
	p, err := a.n.Target("")
	if err != nil || p.Name != "machine-c" {
		t.Fatalf("target %q, %v", p.Name, err)
	}
	if p, err := a.n.Target("machine-b"); err != nil || p.Name != "machine-b" {
		t.Fatal("--to wins")
	}
}

// A second copy of "..txt" stays "..txt (2)", not ". (2).txt".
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
		t.Fatalf("second copy is called %q", filepath.Base(p2))
	}
}

// If a neighbor unpairs us, we forget it too, instead of staying half paired.
func TestFarewellMakesBothSidesForget(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Right)
	up(a, b)
	a.n.Reload()
	if a.edgeKind(input.Right) != input.EdgeGrab {
		t.Fatal("precondition: A has a strip to b")
	}
	// b forgets a and says so.
	p, _ := b.n.store.Get("machine-a")
	if _, _, err := channel.NewClient(b.id, b.n.store).Call(context.Background(), p, "farewell", nil, nil, 0, 1<<10); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.n.store.Get("machine-b"); ok {
		t.Fatal("a still knows b")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a.edgeKind(input.Right) == input.EdgeOff {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("A still has a strip to b")
}

// What is already in the clipboard before the start does not go out – even if the desktop reports it at the start.
func TestClipboardBeforeStartIsNotSent(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Right)
	it := desktop.Item{Mime: "text/plain;charset=utf-8", Data: []byte("copied before")}
	a.n.clip.Baseline(it)
	a.desk.Copy(it) // the desktop reports the old content once more at the start
	time.Sleep(300 * time.Millisecond)
	if got := string(b.desk.Clip().Data); got != "" {
		t.Fatalf("b got %q", got)
	}
	a.desk.Copy(desktop.Item{Mime: "text/plain;charset=utf-8", Data: []byte("new")})
	deadline := time.Now().Add(2 * time.Second)
	for string(b.desk.Clip().Data) != "new" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if string(b.desk.Clip().Data) != "new" {
		t.Fatal("a new copy does not arrive")
	}
}

// Who is active is learned also by machines that are not paired with the new active one (b in b–a–c).
func TestActiveKnownAcrossChain(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	c := start(t, "machine-c", false, nil, nil)
	link(a, b, trust.Left)
	link(a, c, trust.Right)
	b.n.PingAll(context.Background())
	if got := b.n.Status().Active; got != "machine-a" {
		t.Fatalf("b takes %q for active, not the seat machine", got)
	}
	a.n.setActive("machine-c")
	b.n.PingAll(context.Background())
	if got := b.n.Status().Active; got != "machine-c" {
		t.Fatalf("b takes %q for active, want machine-c", got)
	}
	// The mouse goes to b (a sends there): its own change wins against the older state of a.
	a.n.mu.Lock()
	a.n.visPrev = visit.State{SendingTo: "machine-b"}
	a.n.mu.Unlock()
	b.n.setActive("machine-b")
	a.n.PingAll(context.Background())
	if got := a.n.Status().Active; got != "machine-b" {
		t.Fatalf("a takes %q for active, want machine-b", got)
	}
}

// A machine reported as active that fails or is unpaired no longer has the mouse (round 8, F3).
func TestActiveFallsBackWhenPeerIsLost(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Right)
	a.n.setActive("machine-b")
	a.n.resetActiveIfLost()
	if got := a.n.Status().Active; got != "machine-b" {
		t.Fatalf("reachable machine loses the mouse: %q", got)
	}
	a.n.mu.Lock()
	a.n.misses["machine-b"] = 2
	a.n.mu.Unlock()
	a.n.resetActiveIfLost()
	if got := a.n.Status().Active; got != "machine-a" {
		t.Fatalf("failed machine still has the mouse: %q", got)
	}
	a.n.setActive("machine-b")
	a.n.mu.Lock()
	a.n.misses["machine-b"] = 0
	a.n.mu.Unlock()
	a.n.store.Remove("machine-b")
	a.n.dropActive("machine-b")
	if got := a.n.Status().Active; got != "machine-a" {
		t.Fatalf("unpaired machine still has the mouse: %q", got)
	}
}

// Without --to a file does not go to a machine that is off (round 9, F3).
func TestTargetSkipsOfflineLastVisited(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	c := start(t, "machine-c", false, nil, nil)
	link(a, b, trust.Left)
	link(a, c, trust.Right)
	a.n.setActive("machine-c")
	a.n.setActive("machine-a")
	a.n.mu.Lock()
	a.n.misses["machine-c"] = 2
	a.n.mu.Unlock()
	p, err := a.n.Target("")
	if err != nil || p.Name != "machine-b" {
		t.Fatalf("target %q, error %v; want machine-b", p.Name, err)
	}
	a.n.mu.Lock()
	a.n.misses["machine-b"] = 2
	a.n.mu.Unlock()
	if _, err := a.n.Target(""); err == nil || !strings.Contains(err.Error(), "no neighbor reachable") {
		t.Fatalf("error %v; want \"no neighbor reachable\"", err)
	}
}

// If all neighbors are off, send says so instead of assuming the mouse "here" (round 10, F4).
func TestTargetSaysWhenNoNeighborIsUp(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	c := start(t, "machine-c", false, nil, nil)
	link(a, b, trust.Left)
	link(a, c, trust.Right)
	a.n.mu.Lock()
	a.n.misses["machine-b"], a.n.misses["machine-c"] = 2, 2
	a.n.mu.Unlock()
	if _, err := a.n.Target(""); err == nil || !strings.Contains(err.Error(), "no neighbor reachable") {
		t.Fatalf("error %v", err)
	}
}

// A mode setting (not the key) says nothing about where the mouse is: it does not pull "active" here
// (round 11, F2).
func TestEdgeModeSettingDoesNotClaimMouse(t *testing.T) {
	p := start(t, "machine-p", true, nil, nil)
	q := start(t, "machine-q", false, nil, nil)
	link(p, q, trust.Right)
	p.n.setActive("machine-p")
	q.n.PingAll(context.Background()) // q now knows that the mouse is on p
	if got := q.n.Status().Active; got != "machine-p" {
		t.Fatalf("precondition: q knows p as active, has %q", got)
	}
	if err := q.n.EdgeCommand(config.EdgeToggle); err != nil {
		t.Fatal(err)
	}
	q.n.PingAll(context.Background())
	p.n.PingAll(context.Background())
	if got := p.n.Status().Active; got != "machine-p" {
		t.Fatalf("p: active %q", got)
	}
	if got := q.n.Status().Active; got != "machine-p" {
		t.Fatalf("q: active %q", got)
	}
}

// Equal counter, different machines: both sides agree on the same one (round 11, F3).
func TestEqualCounterTiesAreSettled(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	c := start(t, "machine-c", false, nil, nil)
	link(a, c, trust.Right)
	a.n.mu.Lock()
	a.n.active, a.n.activeSeq = "machine-a", 7
	a.n.mu.Unlock()
	c.n.mu.Lock()
	c.n.active, c.n.activeSeq = "machine-c", 7
	c.n.mu.Unlock()
	a.n.PingAll(context.Background())
	c.n.PingAll(context.Background())
	a.n.PingAll(context.Background())
	if ga, gc := a.n.Status().Active, c.n.Status().Active; ga != gc {
		t.Fatalf("disagree: a=%q c=%q", ga, gc)
	}
}

// When the pointer crosses over, the neighbor is active, and a held release key no longer counts: it is released
// over there, not here.
func TestCrossingMovesActiveAndEndsHeldEdge(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	up(a, b)
	a.n.Reload()
	b.n.Reload()
	if err := a.n.EdgeCommand(config.EdgeHold); err != nil {
		t.Fatal(err)
	}
	a.n.EdgeCommand("press")
	deadline := time.Now().Add(2 * time.Second)
	for a.edgeKind(input.Left) != input.EdgeGrab && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	a.in.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.4})
	waitUntil(t, "B has the mouse", func() bool { return b.n.Status().Active == "machine-b" && a.n.Status().Active == "machine-b" })
	if a.n.edge.Open() {
		t.Fatal("edge stays open although the key went over with the mouse")
	}
	waitUntil(t, "B places the pointer", func() bool { _, w, _ := b.in.Snapshot(); return len(w) > 0 })
	_, w, _ := b.in.Snapshot()
	if len(w) != 1 || w[0].Side != input.Right || w[0].Frac != 0.4 {
		t.Fatalf("B placed the pointer at %+v", w)
	}
	// Back: B reports the edge.
	b.in.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.7})
	waitUntil(t, "A has the mouse back", func() bool { return a.n.Status().Active == "machine-a" && b.n.Status().Active == "machine-a" })
	waitUntil(t, "A releases the pointer", func() bool { _, _, u := a.in.Snapshot(); return len(u) > 0 })
	_, _, u := a.in.Snapshot()
	if len(u) != 1 || u[0].Side != input.Left || u[0].Frac != 0.7 {
		t.Fatalf("A released the pointer at %+v", u)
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
	t.Fatalf("timed out: %s", what)
}

// A paired neighbor that does not answer gets no open edge: otherwise every touch catches the mouse.
func TestOfflineNeighborGetsNoStrip(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	up(a, b)
	a.n.Reload()
	if a.edgeKind(input.Left) != input.EdgeGrab {
		t.Fatal("precondition: strip to the reachable neighbor")
	}
	b.stop() // b no longer answers
	time.Sleep(200 * time.Millisecond)
	a.n.PingAll(context.Background())
	waitUntil(t, "strip to b closed", func() bool { return a.edgeKind(input.Left) == input.EdgeOff })
}

// After unpairing and pairing again a neighbor with a high counter can claim it has the mouse. The seat machine
// without a visit knows better, keeps it and pulls the counter past it, so that the neighbor learns it.
func TestSeatKeepsMouseAgainstStaleClaim(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	up(a, b)
	a.n.learnActive("machine-b", "9")
	if st := a.n.Status(); st.Active != "machine-a" {
		t.Fatalf("seat machine believes the stale claim: active = %q", st.Active)
	}
	a.n.mu.Lock()
	seq := a.n.activeSeq
	a.n.mu.Unlock()
	if seq <= 9 {
		t.Fatalf("counter %d does not move past the foreign value", seq)
	}
	b.n.learnActive("machine-b", "9") // B took itself for active
	b.n.learnActive("machine-a", strconv.FormatUint(seq, 10))
	if st := b.n.Status(); st.Active != "machine-a" {
		t.Fatalf("B does not learn the mouse back: active = %q", st.Active)
	}
}

// Without a setting only the seat machine lends its microphone; "off" locks it too, "all" opens every one.
func TestMicLentOnlyBySeatByDefault(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		seat bool
		lend string
		ok   bool
	}{{true, "", true}, {false, "", false}, {true, config.LendOff, false}, {false, config.LendAll, true}} {
		a := start(t, "machine-a", c.seat, nil, func(cfg *config.Config) { cfg.Dictation.Lend = c.lend })
		b := start(t, "machine-b", !c.seat, nil, nil)
		link(a, b, trust.Left)
		p, _ := b.n.store.Get("machine-a")
		_, _, err := channel.NewClient(b.id, b.n.store).Call(ctx, p, "record", map[string]string{"action": "start"}, nil, 0, 1<<10)
		if (err == nil) != c.ok || (a.desk.Recorded == 1) != c.ok {
			t.Fatalf("seat=%v lend=%q: err=%v recorded=%d", c.seat, c.lend, err, a.desk.Recorded)
		}
		if c.ok && len(a.desk.Notices()) == 0 {
			t.Fatal("recording for a neighbor without a notice")
		}
	}
}

// If a neighbor unpairs in the middle of a recording, it ends and the file is gone.
func TestFarewellEndsRecordingAndRemovesFile(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	ctx := context.Background()
	p, _ := b.n.store.Get("machine-a")
	c := channel.NewClient(b.id, b.n.store)
	if _, _, err := c.Call(ctx, p, "record", map[string]string{"action": "start"}, nil, 0, 1<<10); err != nil {
		t.Fatal(err)
	}
	a.n.mu.Lock()
	rec := a.n.recordings["machine-b"]
	a.n.mu.Unlock()
	if rec == nil {
		t.Fatal("precondition: recording runs")
	}
	if _, _, err := c.Call(ctx, p, "farewell", nil, nil, 0, 1<<10); err != nil {
		t.Fatal(err)
	}
	a.n.mu.Lock()
	left := len(a.n.recordings)
	a.n.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d recordings run after unpairing", left)
	}
	if _, err := os.Stat(rec.path); !os.IsNotExist(err) {
		t.Fatalf("recording is still there: %v", err)
	}
}

// Without an own folder, recordings end up in a private folder, not in the shared /tmp.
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

// The cache folders of seamwalk 0.6 (recordings, uploads under their old names) go away at start; other folders stay.
func TestOldCacheFoldersRemovedAtStart(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	keep := filepath.Join(cache, "seamwalk", "uploads", "up-1")
	if err := os.MkdirAll(keep, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, old := range oldCacheDirs {
		if err := os.MkdirAll(filepath.Join(cache, "seamwalk", old, "x"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cache, "seamwalk", old, "x", "a.wav"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := privateTempDir(); err != nil {
		t.Fatal(err)
	}
	for _, old := range oldCacheDirs {
		if _, err := os.Stat(filepath.Join(cache, "seamwalk", old)); !os.IsNotExist(err) {
			t.Errorf("%s still there: %v", old, err)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("current uploads folder removed: %v", err)
	}
	if strings.Join(oldCacheDirs, ",") != "aufnahme,hochgeladen" { // german-ok: 0.6 cache folder names
		t.Fatalf("old cache folders: %v", oldCacheDirs)
	}
}

// A transition with its own mode: A locks the way to B, the one to C stays seamless. The key does not open a locked
// transition; "toggle" for B alone leaves C and the general mode alone.
func TestPeerEdgeOnlyThatTransition(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	c := start(t, "machine-c", false, nil, nil)
	link(a, b, trust.Left)
	link(a, c, trust.Right)
	up(a, b)
	up(a, c)
	a.n.Reload()
	open := func(side input.Side) bool { return a.edgeKind(side) == input.EdgeGrab }
	if !open(input.Left) || !open(input.Right) {
		t.Fatal("seamless: strips missing")
	}
	if err := a.n.SetPeerEdge("machine-b", config.EdgeLocked); err != nil {
		t.Fatal(err)
	}
	if open(input.Left) || !open(input.Right) {
		t.Fatal("locked: only the transition to B should be closed")
	}
	if p, _ := a.n.store.Get("machine-b"); p.Edge != config.EdgeLocked {
		t.Fatalf("not in peers.json: %q", p.Edge)
	}
	a.n.EdgeCommand("press")
	if open(input.Left) {
		t.Fatal("locked opens with the key")
	}
	a.n.EdgeCommand("release")
	if err := a.n.SetPeerEdge("machine-b", config.EdgeToggle); err != nil {
		t.Fatal(err)
	}
	a.n.EdgeCommand("switch")
	if !open(input.Left) || !open(input.Right) || a.n.Status().Edge != config.EdgeSeamless {
		t.Fatalf("switch with its own toggle: left %v, right %v, general %s", open(input.Left), open(input.Right), a.n.Status().Edge)
	}
	a.n.EdgeCommand("switch")
	if open(input.Left) || !open(input.Right) {
		t.Fatal("second switch does not lock the transition to B again")
	}
	st := a.n.Status()
	for _, nb := range st.Neighbors {
		if nb.Name == "machine-b" && (nb.Edge != config.EdgeToggle || nb.Open) {
			t.Fatalf("status B: %+v", nb)
		}
		if nb.Name == "machine-c" && (nb.Edge != "" || !nb.Open) {
			t.Fatalf("status C: %+v", nb)
		}
	}
	if err := a.n.SetPeerEdge("machine-b", PeerEdgeDefault); err != nil || !open(input.Left) {
		t.Fatalf("default does not open again: %v", err)
	}
	if err := a.n.SetPeerEdge("machine-b", "open"); err == nil {
		t.Fatal("unknown mode accepted")
	}
	if err := a.n.SetPeerEdge("machine-x", config.EdgeLocked); err == nil {
		t.Fatal("unpaired machine accepted")
	}
}

// A neighbor cannot push the counter "who has the mouse" to a ceiling beyond which no change wins any more: after
// every reported value, also the former limit 2^62−1 and jumps up to just short of half the counter space, the next
// real change wins again everywhere. A value more than half the space ahead counts as older.
func TestActiveCounterNeverRunsOut(t *testing.T) {
	for _, seat := range []bool{true, false} {
		t.Run(fmt.Sprintf("seat=%v", seat), func(t *testing.T) {
			// Each round jumps the counter by almost half its space, so a ping still in flight from the round
			// before carries a value that looks newer again (serial arithmetic). Only the pings of the test may run:
			// a background round kicked by a net report pushed a seat machine exactly half the space away from c (O872).
			a := startQuiet(t, "machine-a", seat)
			b := startQuiet(t, "machine-b", false)
			c := startQuiet(t, "machine-c", false)
			link(a, b, trust.Left)
			link(a, c, trust.Right)
			seqOf := func(x *testNode) uint64 {
				x.n.mu.Lock()
				defer x.n.mu.Unlock()
				return x.n.activeSeq
			}
			for round := 0; round < 5; round++ {
				poison := uint64(1<<62 - 1) // the largest value the old limit still accepted
				if round > 0 {
					poison = seqOf(a) + seqAhead - 2 // so far ahead that the seat machine's value +1 is still "newer"
				}
				// b holds the value as its own state too, not only in this one ping. Otherwise b keeps a counter from an
				// earlier round: if a.PingAll computed its ping to b only after c had answered (goroutine order), b got
				// poison+1, exactly half the space ahead of its value, and kept the old one. Two rounds later that old
				// value is 2 ahead of the new poison, so b's answer won at a (O872).
				b.n.mu.Lock()
				b.n.active, b.n.activeSeq = "machine-b", poison
				b.n.mu.Unlock()
				meta := b.n.pingMeta("machine-a")
				if _, err := call(t, b, "machine-a", "ping", meta, nil, 0); err != nil {
					t.Fatal(err)
				}
				c.n.PingAll(context.Background()) // c learns the state of a
				c.n.setActive("machine-c")        // a real change to c
				a.n.PingAll(context.Background())
				want := "machine-c"
				if seat {
					want = "machine-a" // the seat machine without a visit keeps the mouse, its counter moves past it
					c.n.PingAll(context.Background())
				}
				if ga, gc := a.n.Status().Active, c.n.Status().Active; ga != want || gc != want {
					t.Fatalf("round %d after counter %d: a sees %q, c sees %q, want %q (counter a=%d b=%d c=%d)", round, poison, ga, gc, want, seqOf(a), seqOf(b), seqOf(c))
				}
			}
			before, active := seqOf(a), a.n.Status().Active
			a.n.learnActive("machine-b", strconv.FormatUint(before+seqAhead, 10)) // more than half the space ahead
			a.n.raiseSeq(strconv.FormatUint(before+seqAhead+1, 10))
			if seqOf(a) != before || a.n.Status().Active != active {
				t.Fatalf("value far ahead accepted: counter %d (before %d), active %q", seqOf(a), before, a.n.Status().Active)
			}
		})
	}
}

// Files too large and files that would fill the disk to less than 1 GiB are refused.
func TestFileSizeAndDiskLimits(t *testing.T) {
	old := freeBytes
	t.Cleanup(func() { freeBytes = old })
	freeBytes = func(string) (int64, error) { return 3 << 30, nil }
	dir := t.TempDir()
	for size, ok := range map[int64]bool{0: true, 2 << 30: true, 2<<30 + 1: false, -1: false, MaxFile + 1: false} {
		if err := fitsOnDisk(dir, size, 0); (err == nil) != ok {
			t.Errorf("size %d: %v", size, err)
		}
	}
	freeBytes = func(string) (int64, error) { return 1 << 40, nil }
	if err := fitsOnDisk(dir, MaxFile+1, 0); err == nil {
		t.Error("above MaxFile accepted")
	}
}

// sendHeld starts count files from b to a whose content flows only after go(), and then returns their errors.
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
			_, _, errs[i] = b.n.client.Call(context.Background(), pa, "file", map[string]string{"name": "f" + strconv.Itoa(i)}, pr, size, 1<<10)
		}()
	}
	return func() []error {
		time.Sleep(300 * time.Millisecond) // all headers have arrived, no transfer is done
		for _, pw := range pws {
			pw.Write(make([]byte, size))
			pw.Close()
		}
		wg.Wait()
		return errs
	}
}

// Concurrent files share the space above the reserve: what running transfers will still write is reserved, so
// DiskReserve stays free even when several files arrive at once.
func TestConcurrentFilesShareDiskReserve(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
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
		} else if !strings.Contains(err.Error(), "too little space") {
			t.Fatalf("wrong reason: %v", err)
		}
	}
	if ok != 1 || used() > room {
		t.Fatalf("%d files accepted, %d bytes written with %d bytes of space above the reserve", ok, used(), room)
	}
}

// Only what a running transfer will still write stays reserved: what is already in the file is counted by the free
// space itself. Otherwise an almost finished large file would refuse every further one.
func TestDiskReservationCountsOnlyUnwrittenBytes(t *testing.T) {
	n := &Node{incoming: map[*incomingFile]bool{}}
	var written atomic.Int64
	old := freeBytes
	t.Cleanup(func() { freeBytes = old })
	freeBytes = func(string) (int64, error) { return DiskReserve + 1000 - written.Load(), nil }
	first, err := n.reserveDisk(t.TempDir(), "machine-b", 800)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.reserveDisk(t.TempDir(), "machine-c", 300); err == nil {
		t.Fatal("second file accepted despite the reservation")
	}
	w := countingWriter{io.Discard, &first.written}
	w.Write(make([]byte, 600))
	written.Store(600) // this much is on disk now
	if _, err := n.reserveDisk(t.TempDir(), "machine-c", 200); err != nil {
		t.Fatalf("200 bytes fit (400 free, 200 reserved): %v", err)
	}
	n.releaseDisk(first)
	if len(n.incoming) != 1 {
		t.Fatalf("%d reservations after the release", len(n.incoming))
	}
}

// A neighbor sends at most MaxFilesPerPeer files at once; when one is done, the next goes.
func TestFilesPerPeerAreLimited(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	errs := sendHeld(t, a, b, MaxFilesPerPeer+1, 10)()
	refused := 0
	for _, err := range errs {
		if err != nil {
			if !strings.Contains(err.Error(), "at once") {
				t.Fatalf("wrong reason: %v", err)
			}
			refused++
		}
	}
	if refused != 1 {
		t.Fatalf("%d of %d concurrent files refused, want 1", refused, MaxFilesPerPeer+1)
	}
	if errs := sendHeld(t, a, b, 1, 10)(); errs[0] != nil {
		t.Fatalf("refused after the transfers ended: %v", errs[0])
	}
}

// `seamwalk check` and `neighbors` ping without details. That must not delete anything at the neighbor that the service
// reported there: otherwise the edge closes until the service's next ping comes.
func TestBarePingKeepsCapabilities(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	up(a, b)
	caps := func() string {
		a.n.mu.Lock()
		defer a.n.mu.Unlock()
		return fmt.Sprintf("input=%v keymap=%v corner=%v", a.n.canInput["machine-b"], a.n.canKeymap["machine-b"], a.n.canCorner["machine-b"])
	}
	a.n.mu.Lock()
	a.n.why["machine-b"] = "service is not running there" // old reason from an earlier failure
	a.n.mu.Unlock()
	before, edge := caps(), a.edgeKind(input.Left)
	if !a.n.canInput["machine-b"] || edge == input.EdgeOff {
		t.Fatalf("starting point wrong: %s, edge %v", before, edge)
	}
	p, _ := b.n.store.Get("machine-a")
	if _, _, err := channel.NewClient(b.id, b.n.store).Call(context.Background(), p, "ping", nil, nil, 0, 1<<10); err != nil {
		t.Fatal(err)
	}
	if after := caps(); after != before {
		t.Fatalf("bare ping changed capabilities: before %s, after %s", before, after)
	}
	if got := a.edgeKind(input.Left); got != edge {
		t.Fatalf("edge to machine-b after a bare ping %v, before %v", got, edge)
	}
	if st := a.n.Status(); st.Neighbors[0].Why != "" {
		t.Fatalf("reachable, but still a reason: %q", st.Neighbors[0].Why)
	}
}

// If a neighbor cannot adopt the newer layout (side taken there), the machine that set it learns that instead of
// assuming "it adopts it" any longer; both name a command that works.
func TestRefusedDriftIsReportedBack(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	c := start(t, "machine-c", false, nil, nil)
	e := start(t, "machine-e", false, nil, nil)
	link(a, c, trust.Bottom) // a: c bottom; c: a top
	link(a, e, trust.Right)  // a: e right
	up(a, c)
	up(a, e)
	// On c (newer): a is left of c – then a would see c on the right, where e is.
	// Real machines always have a time: a older, c newer.
	a.n.store.Update("machine-c", func(p *trust.Peer) { p.SideSet = time.Now().UnixMilli() })
	c.n.store.Update("machine-a", func(p *trust.Peer) {
		p.Side, p.SideThere, p.SideSet = trust.Left, "", time.Now().UnixMilli()+1000
	})
	a.n.PingAll(context.Background())
	if p, _ := a.n.store.Get("machine-c"); p.Side != trust.Bottom {
		t.Fatalf("a put c on the side of e: %+v", p)
	}
	a.n.mu.Lock()
	da := a.n.drift["machine-c"]
	a.n.mu.Unlock()
	if !strings.Contains(da, notAdopted) || !strings.Contains(da, "match it on machine-c") {
		t.Fatalf("note on a: %q", da)
	}
	c.n.PingAll(context.Background())
	c.n.mu.Lock()
	dc := c.n.drift["machine-a"]
	c.n.mu.Unlock()
	if !strings.Contains(dc, "could not adopt the layout from here") {
		t.Fatalf("c does not learn that a refused: %q", dc)
	}
}

// After a successful rearrangement both see it the same way: an old drift note disappears at once.
func TestArrangeClearsDrift(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	up(a, b)
	a.n.mu.Lock()
	a.n.drift["machine-b"] = "machine-b sees the layout differently"
	a.n.mu.Unlock()
	if err := a.n.Arrange(context.Background(), "machine-b", trust.Top, ""); err != nil {
		t.Fatal(err)
	}
	if st := a.n.Status(); st.Neighbors[0].Drift != "" {
		t.Fatalf("note still there: %q", st.Neighbors[0].Drift)
	}
}

// ---- Effect only while the sender is paired (audit 2026-12-20, S02) ----

// heldRequest sends as b to a a header and part of the payload and leaves the connection open.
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

// unpairOn unpairs b on a like Reload after `seamwalk unpair`: entry gone, then forget.
func unpairOn(t *testing.T, a *testNode, name string) {
	t.Helper()
	p, ok := a.n.store.Get(name)
	if !ok {
		t.Fatalf("%s not paired", name)
	}
	if err := a.n.store.Remove(name); err != nil {
		t.Fatal(err)
	}
	a.n.forget(p, "unpaired")
}

// finishHeld sends the rest of the payload and reads what comes back (answer line or error).
func finishHeld(c *tls.Conn, rest []byte) string {
	c.Write(rest)
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := bufio.NewReader(c).ReadString('\n')
	return fmt.Sprintf("%q err=%v", line, err)
}

// A clipboard whose last bytes come only after unpairing is not set.
func TestClipboardRequestCutOffByUnpair(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	payload := []byte("text from machine-b")
	c := heldRequest(t, a, b, channel.Header{Kind: "clipboard", Meta: map[string]string{"type": "text/plain"},
		Length: int64(len(payload))}, payload[:len(payload)-1])
	time.Sleep(200 * time.Millisecond) // the handler is already reading
	unpairOn(t, a, "machine-b")
	got := finishHeld(c, payload[len(payload)-1:])
	if string(a.desk.Clip().Data) == string(payload) {
		t.Fatalf("unpaired machine sets the clipboard (answer %s)", got)
	}
}

// A file whose last bytes come only after unpairing is not kept.
func TestFileRequestCutOffByUnpair(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	c := heldRequest(t, a, b, channel.Header{Kind: "file", Meta: map[string]string{"name": "late.txt"}, Length: 3}, []byte("ab"))
	time.Sleep(200 * time.Millisecond)
	unpairOn(t, a, "machine-b")
	got := finishHeld(c, []byte("c"))
	// The client sees EOF as soon as DropPeer closes; the handler removes the part file only afterwards.
	if left := entriesAfter(a.cfg.DownloadDir(), 2*time.Second); len(left) > 0 {
		t.Fatalf("unpaired machine keeps %s (answer %s)", left[0].Name(), got)
	}
}

// entriesAfter waits up to wait until dir is empty and returns what is still in it then.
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

// If the payload arrived completely and the sender has been unpaired meanwhile, handleClip and handleFile have no
// effect: no clipboard, no file, no notification.
func TestEffectsNeedPeerStillPaired(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	from, _ := a.n.store.Get("machine-b")
	unpairOn(t, a, "machine-b")
	req := func(kind string, meta map[string]string, body string) *channel.Request {
		return &channel.Request{Header: channel.Header{Kind: kind, Meta: meta, Length: int64(len(body))}, From: from,
			Body: strings.NewReader(body)}
	}
	if resp := a.n.handleClip(context.Background(), req("clipboard", map[string]string{"type": "text/plain"}, "new")); resp.Err == nil || string(a.desk.Clip().Data) == "new" {
		t.Fatalf("clipboard of an unpaired machine set: %v, %q", resp.Err, a.desk.Clip().Data)
	}
	if resp := a.n.handleFile(context.Background(), req("file", map[string]string{"name": "late.txt"}, "abc")); resp.Err == nil {
		t.Fatalf("file of an unpaired machine accepted: %v", resp.Meta)
	}
	if entries, _ := os.ReadDir(a.cfg.DownloadDir()); len(entries) > 0 {
		t.Fatalf("file of an unpaired machine sits in the target folder: %s", entries[0].Name())
	}
	if n := len(a.desk.Notices()); n > 0 {
		t.Fatalf("%d notifications for an unpaired machine", n)
	}
}

// A neighbor that runs seamwalk 0.6 or older answers in the old header format. After one ping round it counts as
// offline (its edge stays closed), and the reason names the version instead of a raw error.
func TestOldPeerIsNamedAfterPing(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	old, err := identity.LoadOrCreate(t.TempDir(), "machine-b")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{old.Cert}, ClientAuth: tls.RequireAnyClientCert}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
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
	a.n.store.Add(trust.Peer{Name: "machine-b", Fingerprint: old.Fingerprint, Addr: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, Side: trust.Left})
	a.n.PingAll(context.Background())
	var nb Neighbor
	for _, x := range a.n.Status().Neighbors {
		if x.Name == "machine-b" {
			nb = x
		}
	}
	if nb.Online || nb.Why != OldPeerReason || !strings.Contains(nb.Why, "0.6 or older") {
		t.Fatalf("neighbor on 0.6.0: online=%v reason=%q, want offline with %q", nb.Online, nb.Why, OldPeerReason)
	}
	if a.n.sideOpen(input.Left) {
		t.Fatal("the edge to a neighbor on 0.6.0 is open")
	}
}
