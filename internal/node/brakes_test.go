package node

// Tests of the brakes (brakes.go), of rereading the trust list on every tick and of checking finds on the network.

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

// call sends a request from from to the neighbor to over the own channel.
func call(t *testing.T, from *testNode, to, kind string, meta map[string]string, body io.Reader, length int64) (channel.Header, error) {
	t.Helper()
	p, ok := from.n.store.Get(to)
	if !ok {
		t.Fatalf("%s does not know %s", from.cfg.Name, to)
	}
	h, _, err := channel.NewClient(from.id, from.n.store).Call(context.Background(), p, kind, meta, body, length, 1<<20)
	return h, err
}

// shiftClock moves the brakes' clock of x ahead by the time in shift.
func shiftClock(x *testNode, shift *atomic.Int64) {
	x.n.brakes.mu.Lock()
	x.n.brakes.now = func() time.Time { return time.Now().Add(time.Duration(shift.Load())) }
	x.n.brakes.mu.Unlock()
}

// A flood of „lock“ from a neighbor starts the lock command once per LockEvery, not on every request.
func TestLockRequestsPerPeerAreRateLimited(t *testing.T) {
	a := start(t, "machine-a", false, nil, nil)
	b := start(t, "machine-b", true, nil, nil)
	link(a, b, trust.Left)
	var shift atomic.Int64
	shiftClock(a, &shift)
	refused := 0
	for range 20 {
		if _, err := call(t, b, "machine-a", "lock", nil, nil, 0); err != nil {
			refused++
		}
	}
	if got := a.desk.LockCount(); got != 1 || refused != 19 {
		t.Fatalf("20 requests: locked %d times, %d refused (want 1 and 19)", got, refused)
	}
	shift.Store(int64(LockEvery))
	if _, err := call(t, b, "machine-a", "lock", nil, nil, 0); err != nil || a.desk.LockCount() != 2 {
		t.Fatalf("after LockEvery: %v, locked %d times", err, a.desk.LockCount())
	}
}

// startOnDisk is start with a trust list on disk (peers.json in dir) and the pace every for pingLoop.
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

// Changing details in the ping (port, seat) rewrite peers.json at most once per PingLearnEvery; the last detail comes
// with the first ping after that.
func TestPingChangesAreStoredAtMostOncePerInterval(t *testing.T) {
	a, dir := startOnDisk(t, "machine-a", time.Hour)
	b := start(t, "machine-b", false, nil, nil)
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
		meta := b.n.pingMeta("machine-a")
		meta["seat"] = strconv.FormatBool(i%2 == 0)
		meta["port"] = strconv.Itoa(20000 + i)
		if _, err := call(t, b, "machine-a", "ping", meta, nil, 0); err != nil {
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
		t.Fatalf("50 pings with changing details wrote peers.json %d times (want 1)", writes)
	}
	shift.Store(int64(PingLearnEvery))
	ping(51)
	if p, _ := a.n.store.Get("machine-b"); p.Port != 20051 || p.Seat || inode() == last {
		t.Fatalf("not adopted after PingLearnEvery: port %d, seat %v", p.Port, p.Seat)
	}
}

// Many files from a neighbor in quick succession bring one notification and a summary at the end of the window, not
// one notification per file.
func TestFileNotificationsPerPeerAreCombined(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	a.n.brakes.mu.Lock()
	a.n.brakes.fileEvery = time.Hour // the test closes the window itself
	a.n.brakes.mu.Unlock()
	fileNotes := func() []string {
		var out []string
		for _, s := range a.desk.Notices() {
			if strings.HasPrefix(s, "File") {
				out = append(out, s)
			}
		}
		return out
	}
	for i := range 5 {
		if _, err := call(t, b, "machine-a", "file", map[string]string{"name": "part-" + strconv.Itoa(i) + ".txt"}, strings.NewReader("x"), 1); err != nil {
			t.Fatal(err)
		}
	}
	if got := fileNotes(); len(got) != 1 || got[0] != "File from machine-b: part-0.txt" {
		t.Fatalf("notifications after 5 files: %q", got)
	}
	a.n.flushFileNotes("machine-b")
	if got := fileNotes(); len(got) != 2 || got[1] != "Files from machine-b: 4 more files" {
		t.Fatalf("notifications after the window: %q", got)
	}
	if _, err := call(t, b, "machine-a", "file", map[string]string{"name": "new.txt"}, strings.NewReader("x"), 1); err != nil {
		t.Fatal(err)
	}
	if got := fileNotes(); len(got) != 3 || got[2] != "File from machine-b: new.txt" {
		t.Fatalf("after the window the next file comes at once: %q", got)
	}
}

// syncBuffer is a buffer for the log that several goroutines may write to.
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

// Refused handshakes write at most one line per sender per RejectLogEvery, with the number of throttled attempts in
// the next one; a stranger with many addresses brings at most rejectLogHosts+1 lines.
func TestRejectedHandshakesAreLoggedThrottled(t *testing.T) {
	id, err := identity.LoadOrCreate(t.TempDir(), "machine-a")
	if err != nil {
		t.Fatal(err)
	}
	var out syncBuffer
	n, err := New(Options{Cfg: config.Default("machine-a"), ID: id, Store: trust.Memory(), Log: log.New(&out, "", 0), TempDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var shift atomic.Int64
	shiftClock(&testNode{n: n}, &shift)
	bad := errors.New("tls: no certificate")
	for i := range 1000 {
		n.server.Rejected("192.0.2.7:"+strconv.Itoa(40000+i), bad)
	}
	if got := out.lines(); len(got) != 1 {
		t.Fatalf("1000 refusals from one address: %d lines", len(got))
	}
	shift.Store(int64(RejectLogEvery))
	n.server.Rejected("192.0.2.7:39999", bad)
	if got := out.lines(); len(got) != 2 || !strings.Contains(got[1], "999 more from there") {
		t.Fatalf("line after RejectLogEvery: %q", got)
	}
	before := len(out.lines())
	for i := range 5000 {
		n.server.Rejected(net.JoinHostPort("2001:db8:"+strconv.FormatInt(int64(i), 16)+"::1", "1"), bad)
	}
	if got := len(out.lines()) - before; got > rejectLogHosts+1 {
		t.Fatalf("5000 senders: %d lines (at most %d)", got, rejectLogHosts+1)
	}
}

// If a command unpairs a neighbor and its `reload` does not reach the service, the service rereads the trust list on
// the next tick: the neighbor no longer gets in afterwards.
func TestServiceNoticesUnpairWithoutReload(t *testing.T) {
	a, dir := startOnDisk(t, "machine-a", 20*time.Millisecond)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	if _, err := call(t, b, "machine-a", "ping", nil, nil, 0); err != nil {
		t.Fatalf("paired: %v", err)
	}
	cmdStore, err := trust.Open(dir) // `seamwalk unpair` in a process of its own
	if err != nil {
		t.Fatal(err)
	}
	if err := cmdStore.Remove("machine-b"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "service forgets machine-b", func() bool {
		_, still := a.n.store.Get("machine-b")
		return !still
	})
	if _, err := call(t, b, "machine-a", "ping", nil, nil, 0); err == nil {
		t.Fatal("unpaired machine still gets in without reload")
	}
}

// Fake mDNS entries under a neighbor's name do not push the real one aside: noteMiss stores only the find that answers
// with the stored fingerprint, wherever it stands.
func TestFakeMdnsEntriesDoNotHideRealAddress(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil) // listens on 127.0.0.1
	link(a, b, trust.Left)
	// Fake: another seamwalk machine on 127.0.0.2 on the same port, with its own certificate.
	fake, err := identity.LoadOrCreate(t.TempDir(), "machine-b")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.2", strconv.Itoa(b.port)))
	if err != nil {
		t.Skipf("127.0.0.2 not available: %v", err)
	}
	fakeStore := trust.Memory()
	fakeStore.Add(trust.Peer{Name: "machine-a", Fingerprint: a.id.Fingerprint, Addr: "127.0.0.1", Port: a.port})
	srv := channel.NewServer(fake, fakeStore)
	srv.Handle("ping", func(context.Context, *channel.Request) channel.Response { return channel.Response{} })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.Serve(ctx, ln)
	if err := a.n.store.Update("machine-b", func(p *trust.Peer) { p.Addr = "127.0.0.9" }); err != nil { // old address, nobody is there
		t.Fatal(err)
	}
	a.n.resolve = func(context.Context) ([]discovery.Found, error) {
		return []discovery.Found{
			{Name: "machine-b", Addr: "127.0.0.2", Source: "mdns"}, // answers with a wrong certificate
			{Name: "machine-b", Addr: "127.0.0.3", Source: "mdns"}, // does not answer at all
			{Name: "machine-b", Addr: "127.0.0.1", Source: "mdns"}, // the real machine
		}, nil
	}
	p, _ := a.n.store.Get("machine-b")
	for range 3 {
		a.n.noteMiss(context.Background(), p, true)
	}
	if q, _ := a.n.store.Get("machine-b"); q.Addr != "127.0.0.1" {
		t.Fatalf("stored: %s, want the real address 127.0.0.1", q.Addr)
	}
}
