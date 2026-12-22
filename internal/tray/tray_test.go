package tray

import (
	"bufio"
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// pixel reads the color at a spot: A, R, G, B.
func pixel(buf []byte, size, x, y int) [4]byte {
	i := (y*size + x) * 4
	return [4]byte{buf[i], buf[i+1], buf[i+2], buf[i+3]}
}

func TestDrawLightsTheRightMachine(t *testing.T) {
	const size = 48
	lx, rx, cy := size/4, 3*size/4, size/2
	here := Draw(size, Look{})
	there := Draw(size, Look{Remote: true})
	down := Draw(size, Look{Down: true})
	amberPx := [4]byte{255, 245, 165, 36}
	if got := pixel(here, size, lx, cy); got != amberPx {
		t.Errorf("mouse here: left machine %v, expected amber", got)
	}
	if got := pixel(there, size, rx, cy); got[1] < 200 || got[3] > 80 {
		t.Errorf("mouse elsewhere: right machine %v, expected amber", got)
	}
	if got := pixel(there, size, lx, cy); got == amberPx {
		t.Errorf("mouse elsewhere: left machine still lit")
	}
	if got := pixel(down, size, lx, cy); got == amberPx {
		t.Errorf("service off: machine lit")
	}
	if got := pixel(down, size, size*78/100, size*78/100); got[1] < 200 || got[2] > 140 {
		t.Errorf("service off: no red dot (%v)", got)
	}
	if got := pixel(here, size, 0, 0); got[0] != 0 {
		t.Errorf("corner not transparent: %v", got)
	}
	for _, p := range Pixmaps(Look{}) {
		if len(p.Pix) != int(p.W*p.H*4) {
			t.Errorf("size %dx%d: %d bytes", p.W, p.H, len(p.Pix))
		}
	}
}

// startBus starts a D-Bus of its own, so the test does not touch the session's.
func startBus(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("dbus-daemon missing")
	}
	sock := filepath.Join(t.TempDir(), "bus")
	cmd := exec.Command("dbus-daemon", "--session", "--nofork", "--print-address=1", "--address=unix:path="+sock)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Skip("dbus-daemon does not start: ", err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(line)
}

func connect(t *testing.T, addr string) *dbus.Conn {
	t.Helper()
	c, err := dbus.Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// watcher is a system tray for trying things out: it remembers what registers.
type watcher struct {
	mu   sync.Mutex
	seen []string
}

func (w *watcher) RegisterStatusNotifierItem(name string) *dbus.Error {
	w.mu.Lock()
	w.seen = append(w.seen, name)
	w.mu.Unlock()
	return nil
}
func (w *watcher) names() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.seen...)
}

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	end := time.Now().Add(3 * time.Second)
	for time.Now().Before(end) {
		if f() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out: %s", what)
}

func TestTrayRegistersAndAnswers(t *testing.T) {
	addr := startBus(t)
	wconn := connect(t, addr)
	w := &watcher{}
	wconn.Export(w, watchPath, watchKDE)
	if r, err := wconn.RequestName(watchKDE, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("watcher name: %v %v", r, err)
	}

	var mu sync.Mutex
	var activated int
	var ran []string
	menu := func() []Item {
		return []Item{
			{ID: 1, Label: "Open seamwalk", Run: func() { mu.Lock(); ran = append(ran, "open"); mu.Unlock() }},
			{ID: 2, Separator: true},
			{ID: 3, Label: "Mouse: here", Disabled: true, Run: func() { mu.Lock(); ran = append(ran, "must-not"); mu.Unlock() }},
		}
	}
	tconn := connect(t, addr)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr, err := StartOn(ctx, tconn, Options{Title: "seamwalk", OnActivate: func() { mu.Lock(); activated++; mu.Unlock() }, Menu: menu})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "registration with the system tray", func() bool { n := w.names(); return len(n) == 1 && n[0] == tr.Name() })

	client := connect(t, addr)
	item := client.Object(tr.Name(), sniPath)
	var title string
	if err := item.StoreProperty(sniIface+".Title", &title); err != nil || title != "seamwalk" {
		t.Fatalf("Title: %q %v", title, err)
	}
	var pix []pixmap
	if err := item.StoreProperty(sniIface+".IconPixmap", &pix); err != nil || len(pix) != 3 {
		t.Fatalf("IconPixmap: %d of them, %v", len(pix), err)
	}
	var menuPathGot dbus.ObjectPath
	if err := item.StoreProperty(sniIface+".Menu", &menuPathGot); err != nil || menuPathGot != menuPath {
		t.Fatalf("Menu: %q %v", menuPathGot, err)
	}

	// Read the menu
	m := client.Object(tr.Name(), menuPath)
	var rev uint32
	var root layout
	if err := m.Call(menuIface+".GetLayout", 0, int32(0), int32(-1), []string{}).Store(&rev, &root); err != nil {
		t.Fatalf("GetLayout: %v", err)
	}
	if len(root.Children) != 3 {
		t.Fatalf("menu has %d entries, expected 3", len(root.Children))
	}
	var first layout
	if err := dbus.Store([]any{root.Children[0].Value()}, &first); err != nil || first.ID != 1 || first.Props["label"].Value() != "Open seamwalk" {
		t.Fatalf("first entry: %+v %v", first, err)
	}
	var sep layout
	dbus.Store([]any{root.Children[1].Value()}, &sep)
	if sep.Props["type"].Value() != "separator" {
		t.Errorf("second entry is not a separator: %+v", sep)
	}
	var off layout
	dbus.Store([]any{root.Children[2].Value()}, &off)
	if off.Props["enabled"].Value() != false {
		t.Errorf("disabled entry is not grayed out: %+v", off)
	}

	// Clicks
	m.Call(menuIface+".Event", 0, int32(1), "clicked", dbus.MakeVariant(""), uint32(0))
	m.Call(menuIface+".Event", 0, int32(3), "clicked", dbus.MakeVariant(""), uint32(0))
	m.Call(menuIface+".Event", 0, int32(1), "hovered", dbus.MakeVariant(""), uint32(0))
	waitFor(t, "click in the menu", func() bool { mu.Lock(); defer mu.Unlock(); return len(ran) >= 1 })
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	if len(ran) != 1 || ran[0] != "open" {
		t.Errorf("menu actions: %v, expected only open (grayed out and hover do not count)", ran)
	}
	mu.Unlock()
	item.Call(sniIface+".Activate", 0, int32(0), int32(0))
	waitFor(t, "left click", func() bool { mu.Lock(); defer mu.Unlock(); return activated == 1 })

	// Change the look: IconPixmap changes and the signal arrives.
	if err := client.AddMatchSignal(dbus.WithMatchObjectPath(sniPath), dbus.WithMatchInterface(sniIface), dbus.WithMatchMember("NewIcon")); err != nil {
		t.Fatal(err)
	}
	sig := make(chan *dbus.Signal, 8)
	client.Signal(sig)
	tr.SetLook(Look{Remote: true, Tooltip: "Mouse at machine-b"})
	select {
	case <-sig:
	case <-time.After(2 * time.Second):
		t.Fatal("no NewIcon")
	}
	var pix2 []pixmap
	item.StoreProperty(sniIface+".IconPixmap", &pix2)
	if len(pix2) != 3 || string(pix2[2].Pix) == string(pix[2].Pix) {
		t.Errorf("icon did not change")
	}
	var tip tooltip
	if err := item.StoreProperty(sniIface+".ToolTip", &tip); err != nil || tip.Desc != "Mouse at machine-b" {
		t.Errorf("ToolTip: %+v %v", tip, err)
	}
}

func TestStartWaitsForLateWatcher(t *testing.T) {
	addr := startBus(t)
	tconn := connect(t, addr)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr, err := StartOn(ctx, tconn, Options{Title: "seamwalk"})
	if err != nil {
		t.Fatalf("Start must not fail without a system tray: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	// The bar starts later: the icon registers by itself.
	wconn := connect(t, addr)
	w := &watcher{}
	wconn.Export(w, watchPath, watchKDE)
	if _, err := wconn.RequestName(watchKDE, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "late registration", func() bool { n := w.names(); return len(n) == 1 && n[0] == tr.Name() })
}
