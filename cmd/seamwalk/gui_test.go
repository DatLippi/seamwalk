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

	"github.com/lippistudio/seamwalk/internal/gui"
	"github.com/lippistudio/seamwalk/internal/node"
	"github.com/lippistudio/seamwalk/internal/tray"
)

func TestParseCheckReadsMarkers(t *testing.T) {
	out := `
  ✓ Rechner rechner-a, Netz lan
  ✗ Dienst läuft nicht – systemctl --user enable --now seamwalk
  ! noch kein Rechner gekoppelt – seamwalk koppeln
  · Notbremse beim Weitergeben: Pause

  Grenzen
  · Sway ist nicht erprobt

  1 Punkt offen
`
	got := parseCheck(out)
	want := []gui.CheckLine{
		{Kind: "ok", Text: "Rechner rechner-a, Netz lan"},
		{Kind: "fehler", Text: "Dienst läuft nicht – systemctl --user enable --now seamwalk"},
		{Kind: "hinweis", Text: "noch kein Rechner gekoppelt – seamwalk koppeln"},
		{Kind: "info", Text: "Notbremse beim Weitergeben: Pause"},
		{Kind: "kopf", Text: "Grenzen"},
		{Kind: "info", Text: "Sway ist nicht erprobt"},
	}
	if len(got) != len(want) {
		t.Fatalf("%d Zeilen, erwartet %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Zeile %d: %+v, erwartet %+v", i, got[i], want[i])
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
		{"Dienst aus", gui.State{Name: "a"}, true, false, "Dienst läuft nicht"},
		{"Maus hier", gui.State{Running: true, Name: "a", Active: "a"}, false, false, "Maus ist hier"},
		{"Maus noch unbekannt", gui.State{Running: true, Name: "a"}, false, false, "Maus ist hier"},
		{"Maus dort", gui.State{Running: true, Name: "a", Active: "b"}, false, true, "Maus bei b"},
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
	run := gui.State{Running: true, Name: "a", Active: "b", Dictation: "bereit", Neighbours: []gui.Neighbour{
		{Name: "b", Side: "links", Online: true}, {Name: "c", Side: "rechts"}}}
	items := trayMenu(run, open, be)
	ids := map[int32]bool{}
	var labels []string
	for _, it := range items {
		if ids[it.ID] || it.ID <= 0 {
			t.Errorf("ID %d doppelt oder ungültig", it.ID)
		}
		ids[it.ID] = true
		labels = append(labels, it.Label)
	}
	joined := strings.Join(labels, "|")
	for _, want := range []string{"seamwalk öffnen", "Maus ist bei b", "● b · links", "○ c · rechts", "Diktat starten", "Andere Rechner sperren"} {
		if !strings.Contains(joined, want) {
			t.Errorf("Menü ohne %q: %s", want, joined)
		}
	}
	for _, it := range items {
		if strings.HasPrefix(it.Label, "●") || strings.HasPrefix(it.Label, "○") || strings.HasPrefix(it.Label, "Maus") {
			if !it.Disabled {
				t.Errorf("%q müsste ausgegraut sein", it.Label)
			}
		}
	}
	items[0].Run()
	if opened != 1 {
		t.Errorf("„öffnen“ ruft die Oberfläche nicht")
	}
	rec := run
	rec.Dictation = "nimmt auf"
	if !strings.Contains(joinLabels(trayMenu(rec, open, be)), "Diktat beenden und einfügen") {
		t.Errorf("Menü zeigt beim Aufnehmen nicht „beenden“")
	}
	down := gui.State{Name: "a"}
	dj := joinLabels(trayMenu(down, open, be))
	if !strings.Contains(dj, "Dienst läuft nicht") || !strings.Contains(dj, "Dienst starten") || strings.Contains(dj, "Diktat") || strings.Contains(dj, "sperren") {
		t.Errorf("Menü bei aus: %s", dj)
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
	base := gui.State{Running: true, Name: "a", Active: "a", Neighbours: []gui.Neighbour{{Name: "b", Side: "links", Online: true}}}
	if trayMenuKey(base) != trayMenuKey(base) {
		t.Fatal("Schlüssel nicht stabil")
	}
	for name, f := range map[string]func(s *gui.State){
		"Maus wechselt":   func(s *gui.State) { s.Active = "b" },
		"Dienst aus":      func(s *gui.State) { s.Running = false },
		"Nachbar aus":     func(s *gui.State) { s.Neighbours = []gui.Neighbour{{Name: "b", Side: "links"}} },
		"Nachbar wandert": func(s *gui.State) { s.Neighbours = []gui.Neighbour{{Name: "b", Side: "rechts", Online: true}} },
		"Diktat":          func(s *gui.State) { s.Dictation = "nimmt auf" },
	} {
		s := base
		f(&s)
		if trayMenuKey(s) == trayMenuKey(base) {
			t.Errorf("%s: Menü-Schlüssel gleich", name)
		}
	}
}

func TestReadGUIInfoFindsOnlyLivingServers(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SEAMWALK_HOME", dir)
	if _, ok := readGUIInfo(); ok {
		t.Fatal("ohne Datei gefunden")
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
		t.Fatalf("lebender Server nicht gefunden: %+v %v", gi, ok)
	}
	ln.Close() // abgestürzt: die Datei bleibt, der Server ist weg
	if _, ok := readGUIInfo(); ok {
		t.Fatal("toter Server gefunden")
	}
	os.WriteFile(path, []byte("{kaputt"), 0o600)
	if _, ok := readGUIInfo(); ok {
		t.Fatal("kaputte Datei gelesen")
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
		t.Fatalf("Orte: %s %s", apps, icon)
	}
	d, _ := os.ReadFile(apps)
	if !strings.Contains(string(d), "\nExec=/opt/sw/seamwalk gui\n") || !strings.Contains(string(d), "\nIcon=seamwalk\n") {
		t.Errorf("Starter-Eintrag: %s", d)
	}
	ic, _ := os.ReadFile(icon)
	if !strings.HasPrefix(strings.TrimSpace(string(ic)), "<svg") {
		t.Errorf("Symbol ist kein SVG: %.40q", ic)
	}
	// Der Eintrag im Paket und der geschriebene unterscheiden sich nur im Programmpfad.
	pkg, err := os.ReadFile("../../contrib/desktop/seamwalk.desktop")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Replace(string(d), "/opt/sw/seamwalk gui", "seamwalk gui", 1) != string(pkg) {
		t.Errorf("Starter-Eintrag weicht vom Paket ab:\n%s\n---\n%s", d, pkg)
	}
}

// Der Browser bekommt nur den Pfad der Startseite; der Schlüssel steht in einer Datei, die nur der Eigentümer lesen kann.
func TestLauncherKeepsTokenOutOfArgv(t *testing.T) {
	t.Setenv("SEAMWALK_HOME", t.TempDir())
	url := `http://127.0.0.1:4711/?t=geheim"<x>`
	p, err := launcherFile(url)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(p, "geheim") {
		t.Fatalf("Schlüssel im Pfad: %s", p)
	}
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("Startseite %v %v", fi.Mode(), err)
	}
	data, _ := os.ReadFile(p)
	if !strings.Contains(string(data), "geheim&#34;&lt;x&gt;") || strings.Contains(string(data), `geheim"<x>`) {
		t.Fatalf("Startseite: %s", data)
	}
}

func TestSettingWordsMatchTheInterface(t *testing.T) {
	for in, want := range map[string]string{"ziel": "Rechner mit der Maus", "": "Rechner mit der Maus", "platz": "Platz-Rechner", "rechner-b": "rechner-b"} {
		if got := micWord(in); got != want {
			t.Errorf("micWord(%q) = %q, erwartet %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"lan": "Heimnetz", "": "Heimnetz", "tailscale": "Tailscale"} {
		if got := netWord(in); got != want {
			t.Errorf("netWord(%q) = %q, erwartet %q", in, got, want)
		}
	}
}

// Die GUI nennt beim nicht erreichbaren Ziel den Weg in der Oberfläche, keinen Terminal-Befehl in Backticks.
func TestGuiJoinErrSpeaksGUI(t *testing.T) {
	_, err := net.Dial("tcp", "127.0.0.1:1")
	if err == nil {
		t.Skip("Port 1 ist offen")
	}
	msg := guiJoinErr(context.Background(), err, "rechner-b", "192.0.2.10:4244").Error()
	if strings.Contains(msg, "`") || !strings.Contains(msg, "„Code anzeigen“") || !strings.Contains(msg, "4244/tcp") {
		t.Fatalf("GUI-Fehler: %q", msg)
	}
}

// Der Grund, warum ein Nachbar nicht erreichbar ist, kommt vom Dienst bis in den Zustand der Seite.
func TestStateCarriesUnreachableReason(t *testing.T) {
	t.Setenv("SEAMWALK_HOME", t.TempDir())
	st := &node.Status{Name: "rechner-a", Neighbours: []node.Neighbour{{Name: "rechner-b", Side: "links", Why: "Dienst läuft dort nicht", Drift: "rechner-b sieht die Anordnung anders"}}}
	b, err := json.Marshal(stateFrom(st))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"grund":"Dienst läuft dort nicht"`) {
		t.Fatalf("Grund fehlt im Zustand: %s", b)
	}
	if !strings.Contains(string(b), `"abgleich":"rechner-b sieht die Anordnung anders"`) {
		t.Fatalf("Abgleich fehlt im Zustand: %s", b)
	}
}

// Das Ende eines Kopplungsversuchs bleibt nur kurz stehen: Wer das Fenster schließt und später wiederkommt, sieht
// wieder „Code zeigen“ statt eines alten „Gekoppelt mit …“.
func TestFinishedPairingIsForgottenLater(t *testing.T) {
	run := &pairRun{}
	run.set(func(v *gui.PairView) { v.State = "wartet" })
	if run.stale(time.Now().Add(time.Hour)) {
		t.Fatal("wartender Versuch verfällt")
	}
	run.set(func(v *gui.PairView) { v.State, v.Peer = "gekoppelt", "rechner-c" })
	if run.stale(time.Now()) {
		t.Fatal("Erfolg sofort vergessen")
	}
	if !run.stale(time.Now().Add(pairShown + time.Second)) {
		t.Fatal("Erfolg steht nach pairShown noch da")
	}
	// Und die Seite bekommt ihn danach nicht mehr.
	run.ended = time.Now().Add(-pairShown - time.Second)
	b := &guiBackend{pair: run}
	if v := b.PairWaitView(); v.State != "" || b.pair != nil {
		t.Fatalf("alter Erfolg noch sichtbar: %+v", v)
	}
}

// `senden` druckt eigene und fremde Namen ohne Steuerzeichen.
func TestSentLineIsCleaned(t *testing.T) {
	got := sentWhere(node.SendResult{File: "/tmp/a\x1b[2Jb.txt", To: "rechner-b", Remote: "/dl/c\x1b]0;x\x07.txt"})
	if strings.ContainsAny(got, "\x1b\x07") || got != "a[2Jb.txt → rechner-b:/dl/c]0;x.txt" {
		t.Fatalf("%q", got)
	}
}
