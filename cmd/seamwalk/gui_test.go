package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/gui"
	"github.com/datlippi/seamwalk/internal/node"
	"github.com/datlippi/seamwalk/internal/tray"
)

func TestParseCheckReadsMarkers(t *testing.T) {
	out := `
  ✓ machine machine-a, network lan
  ✗ service not running – systemctl --user enable --now seamwalk
  ! seamwalk.service still runs an old command
    → run seamwalk setup --service
  ! no machine paired yet – seamwalk pair
  · emergency brake while passing on: Pause

  Limits
  · Sway is not tried

  1 item open
`
	got := parseCheck(out)
	want := []gui.CheckLine{
		{Kind: "ok", Text: "machine machine-a, network lan"},
		{Kind: "error", Text: "service not running – systemctl --user enable --now seamwalk"},
		{Kind: "note", Text: "seamwalk.service still runs an old command", Fix: "run seamwalk setup --service"},
		{Kind: "note", Text: "no machine paired yet – seamwalk pair"},
		{Kind: "info", Text: "emergency brake while passing on: Pause"},
		{Kind: "head", Text: "Limits"},
		{Kind: "info", Text: "Sway is not tried"},
	}
	if len(got) != len(want) {
		t.Fatalf("%d lines, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d: %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestTrayLook(t *testing.T) {
	cases := []struct {
		name string
		s    gui.State
		down bool
		rem  bool
		tip  string
	}{
		{"service off", gui.State{Name: "a"}, true, false, "Service not running"},
		{"mouse here", gui.State{Running: true, Name: "a", Active: "a"}, false, false, "Mouse is here"},
		{"mouse not known yet", gui.State{Running: true, Name: "a"}, false, false, "Mouse is here"},
		{"mouse there", gui.State{Running: true, Name: "a", Active: "b"}, false, true, "Mouse is on b"},
	}
	for _, c := range cases {
		l := trayLook(c.s)
		if l.Down != c.down || l.Remote != c.rem || l.Tooltip != c.tip {
			t.Errorf("%s: %+v", c.name, l)
		}
	}
}

func TestTrayMenu(t *testing.T) {
	be := &guiBackend{}
	opened := 0
	open := func() error { opened++; return nil }
	quits := 0
	quit := func() { quits++ }
	run := gui.State{Running: true, Name: "a", Active: "b", Dictation: node.DictReady, Neighbors: []gui.Neighbor{
		{Name: "b", Side: "left", Online: true}, {Name: "c", Side: "right"}}}
	items := trayMenu(run, open, quit, be)
	ids := map[int32]bool{}
	var labels []string
	for _, it := range items {
		if ids[it.ID] || it.ID <= 0 {
			t.Errorf("ID %d duplicate or invalid", it.ID)
		}
		ids[it.ID] = true
		labels = append(labels, it.Label)
	}
	joined := strings.Join(labels, "|")
	for _, want := range []string{"Open seamwalk", "Mouse is on b", "● b · left", "○ c · right", "Start dictation", "Lock neighbors", "Quit tray"} {
		if !strings.Contains(joined, want) {
			t.Errorf("menu without %q: %s", want, joined)
		}
	}
	for _, it := range items {
		if strings.HasPrefix(it.Label, "●") || strings.HasPrefix(it.Label, "○") || strings.HasPrefix(it.Label, "Mouse") {
			if !it.Disabled {
				t.Errorf("%q should be grayed out", it.Label)
			}
		}
	}
	items[0].Run()
	if opened != 1 {
		t.Errorf("\"Open\" does not call the interface")
	}
	if last := items[len(items)-1]; last.Label != "Quit tray" || last.Disabled {
		t.Errorf("last item %q, want an enabled \"Quit tray\"", last.Label)
	} else if last.Run(); quits != 1 {
		t.Errorf("\"Quit tray\" does not end the tray")
	}
	rec := run
	rec.Dictation = node.DictRecording
	if !strings.Contains(joinLabels(trayMenu(rec, open, quit, be)), "Stop dictation and paste") {
		t.Errorf("menu does not show \"Stop\" while recording")
	}
	down := gui.State{Name: "a"}
	dj := joinLabels(trayMenu(down, open, quit, be))
	if !strings.Contains(dj, "Service not running") || !strings.Contains(dj, "Start service") || strings.Contains(dj, "dictation") || strings.Contains(dj, "Lock") || !strings.Contains(dj, "Quit tray") {
		t.Errorf("menu when off: %s", dj)
	}
}

func joinLabels(items []tray.Item) string {
	var s []string
	for _, it := range items {
		s = append(s, it.Label)
	}
	return strings.Join(s, "|")
}

func TestTrayMenuKeyChangesWithWhatTheMenuShows(t *testing.T) {
	base := gui.State{Running: true, Name: "a", Active: "a", Neighbors: []gui.Neighbor{{Name: "b", Side: "left", Online: true}}}
	if trayMenuKey(base) != trayMenuKey(base) {
		t.Fatal("key not stable")
	}
	for name, f := range map[string]func(s *gui.State){
		"mouse moves":    func(s *gui.State) { s.Active = "b" },
		"service off":    func(s *gui.State) { s.Running = false },
		"neighbor off":   func(s *gui.State) { s.Neighbors = []gui.Neighbor{{Name: "b", Side: "left"}} },
		"neighbor moves": func(s *gui.State) { s.Neighbors = []gui.Neighbor{{Name: "b", Side: "right", Online: true}} },
		"dictation":      func(s *gui.State) { s.Dictation = node.DictRecording },
	} {
		s := base
		f(&s)
		if trayMenuKey(s) == trayMenuKey(base) {
			t.Errorf("%s: menu key unchanged", name)
		}
	}
}

func TestReadGUIInfoFindsOnlyLivingServers(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SEAMWALK_HOME", dir)
	if _, ok := readGUIInfo(); ok {
		t.Fatal("found without a file")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "run", "gui.json")
	os.MkdirAll(filepath.Dir(path), 0o700)
	b, _ := json.Marshal(guiInfo{Addr: ln.Addr().String(), Token: "abc", PID: 1})
	os.WriteFile(path, b, 0o600)
	gi, ok := readGUIInfo()
	if !ok || gi.Token != "abc" {
		t.Fatalf("living server not found: %+v %v", gi, ok)
	}
	ln.Close() // crashed: the file stays, the server is gone
	if _, ok := readGUIInfo(); ok {
		t.Fatal("dead server found")
	}
	os.WriteFile(path, []byte("{broken"), 0o600)
	if _, ok := readGUIInfo(); ok {
		t.Fatal("broken file read")
	}
}

func TestWriteLauncherPutsEntryAndIconWhereLaunchersLook(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	apps, icon, err := writeLauncher("/opt/sw/seamwalk")
	if err != nil {
		t.Fatal(err)
	}
	if apps != filepath.Join(dir, "applications", "seamwalk.desktop") || icon != filepath.Join(dir, "icons", "hicolor", "scalable", "apps", "seamwalk.svg") {
		t.Fatalf("places: %s %s", apps, icon)
	}
	d, _ := os.ReadFile(apps)
	if !strings.Contains(string(d), "\nExec=/opt/sw/seamwalk gui\n") || !strings.Contains(string(d), "\nIcon=seamwalk\n") {
		t.Errorf("launcher entry: %s", d)
	}
	ic, _ := os.ReadFile(icon)
	if !strings.HasPrefix(strings.TrimSpace(string(ic)), "<svg") {
		t.Errorf("icon is not SVG: %.40q", ic)
	}
	// The entry in the package and the written one differ only in the program path.
	pkg, err := os.ReadFile("../../contrib/desktop/seamwalk.desktop")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Replace(string(d), "/opt/sw/seamwalk gui", "seamwalk gui", 1) != string(pkg) {
		t.Errorf("launcher entry differs from the package:\n%s\n---\n%s", d, pkg)
	}
}

// The browser gets only the path of the start page; the key is in a file that only the owner can read.
func TestLauncherKeepsTokenOutOfArgv(t *testing.T) {
	t.Setenv("SEAMWALK_HOME", t.TempDir())
	url := `http://127.0.0.1:4711/?t=secret"<x>`
	p, err := launcherFile(url)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(p, "secret") {
		t.Fatalf("key in the path: %s", p)
	}
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("start page %v %v", fi.Mode(), err)
	}
	data, _ := os.ReadFile(p)
	if !strings.Contains(string(data), "secret&#34;&lt;x&gt;") || strings.Contains(string(data), `secret"<x>`) {
		t.Fatalf("start page: %s", data)
	}
}

func TestSettingWordsMatchTheInterface(t *testing.T) {
	for in, want := range map[string]string{"target": "machine with the mouse", "": "machine with the mouse", "seat": "seat machine", "machine-b": "machine-b"} {
		if got := micWord(in); got != want {
			t.Errorf("micWord(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"lan": "home network", "": "home network", "tailscale": "Tailscale"} {
		if got := netWord(in); got != want {
			t.Errorf("netWord(%q) = %q, want %q", in, got, want)
		}
	}
}

// For an unreachable target the GUI names the way in the interface, not a terminal command in backticks.
func TestGuiJoinErrSpeaksGUI(t *testing.T) {
	_, err := net.Dial("tcp", "127.0.0.1:1")
	if err == nil {
		t.Skip("port 1 is open")
	}
	msg := guiJoinErr(context.Background(), err, "machine-b", "192.0.2.10:4244").Error()
	if strings.Contains(msg, "`") || !strings.Contains(msg, `"Show code"`) || !strings.Contains(msg, "4244/tcp") {
		t.Fatalf("GUI error: %q", msg)
	}
}

// The reason why a neighbor is unreachable travels from the service into the page's state.
func TestStateCarriesUnreachableReason(t *testing.T) {
	t.Setenv("SEAMWALK_HOME", t.TempDir())
	st := &node.Status{Name: "machine-a", Neighbors: []node.Neighbor{{Name: "machine-b", Side: "left", Why: "service not running there", Drift: "machine-b sees the layout differently"}}}
	b, err := json.Marshal(stateFrom(st))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"reason":"service not running there"`) {
		t.Fatalf("reason missing from the state: %s", b)
	}
	if !strings.Contains(string(b), `"drift":"machine-b sees the layout differently"`) {
		t.Fatalf("drift missing from the state: %s", b)
	}
}

// The end of a pairing attempt stays only briefly: whoever closes the window and comes back later sees "Show code"
// again instead of an old "Paired with …".
func TestFinishedPairingIsForgottenLater(t *testing.T) {
	run := &pairRun{}
	run.set(func(v *gui.PairView) { v.State = "waiting" })
	if run.stale(time.Now().Add(time.Hour)) {
		t.Fatal("waiting attempt expires")
	}
	run.set(func(v *gui.PairView) { v.State, v.Peer = "paired", "machine-c" })
	if run.stale(time.Now()) {
		t.Fatal("success forgotten at once")
	}
	if !run.stale(time.Now().Add(pairShown + time.Second)) {
		t.Fatal("success still there after pairShown")
	}
	// And the page no longer gets it after that.
	run.ended = time.Now().Add(-pairShown - time.Second)
	b := &guiBackend{pair: run}
	if v := b.PairWaitView(); v.State != "" || b.pair != nil {
		t.Fatalf("old success still visible: %+v", v)
	}
}

// `send` prints own and foreign names without control characters.
func TestSentLineIsCleaned(t *testing.T) {
	got := sentWhere(node.SendResult{File: "/tmp/a\x1b[2Jb.txt", To: "machine-b", Remote: "/dl/c\x1b]0;x\x07.txt"})
	if strings.ContainsAny(got, "\x1b\x07") || got != "a[2Jb.txt → machine-b:/dl/c]0;x.txt" {
		t.Fatalf("%q", got)
	}
}
