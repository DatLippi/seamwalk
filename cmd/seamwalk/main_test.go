package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/node"
)

func TestSuggest(t *testing.T) {
	for in, want := range map[string]string{"koppel": "koppeln", "stauts": "status", "sendn": "senden", "xyz": ""} {
		if got := suggest(in); got != want {
			t.Errorf("suggest(%q) = %q, erwartet %q", in, got, want)
		}
	}
}

func TestWaybar(t *testing.T) {
	st := node.Status{Name: "rechner-a", Active: "rechner-b", Edge: config.EdgeSeamless, EdgeOpen: true, Dictation: "bereit"}
	if w := Waybar(st); w.Class != "dort" || w.Text != "rechner-b" {
		t.Fatalf("%+v", w)
	}
	st.Edge, st.EdgeOpen = config.EdgeHold, false
	if w := Waybar(st); w.Alt != "gesperrt" || !strings.Contains(w.Class, "gesperrt") {
		t.Fatalf("%+v", w)
	}
	st.Dictation = "nimmt auf"
	if w := Waybar(st); w.Alt != "diktat" || !strings.Contains(w.Text, "nimmt auf") {
		t.Fatalf("%+v", w)
	}
}

func TestFirewallHints(t *testing.T) {
	cfg := config.Default("rechner-a")
	has := func(n string) bool { return n == "ufw" }
	h := strings.Join(FirewallHints(cfg, has), "\n")
	if !strings.Contains(h, "4243,4244 proto tcp") || strings.Contains(h, "udp") {
		t.Fatal(h)
	}
	cfg.Net = config.NetTailscale
	if h := strings.Join(FirewallHints(cfg, has), "\n"); !strings.Contains(h, "tailscale0") {
		t.Fatal(h)
	}
}

func TestEveryCommandHasHelp(t *testing.T) {
	for _, c := range commands {
		if c.help == "" || c.run == nil {
			t.Errorf("%s ohne Hilfe oder Funktion", c.name)
		}
		if len(c.name)+len(c.args) > 37 {
			t.Errorf("%s: Spalte zu breit für die Hilfe", c.name)
		}
	}
}

func TestBrakeText(t *testing.T) {
	c := config.Default("a")
	if txt, ok := BrakeText(c); !ok || !strings.Contains(txt, "Pause") || !strings.Contains(txt, "dreimal Esc") {
		t.Fatalf("Standard: %q %v", txt, ok)
	}
	c.ReleaseEsc = false
	if txt, _ := BrakeText(c); strings.Contains(txt, "Esc") {
		t.Fatalf("Esc abgeschaltet, Text nennt es: %q", txt)
	}
	c.ReleaseKey = 0
	if txt, ok := BrakeText(c); ok || !strings.Contains(txt, "Keine Notbremse") {
		t.Fatalf("ohne Notbremse: %q %v", txt, ok)
	}
}

// Die Meldung des Tray (Transkript, Fehlertext des Dienstes) geht wie die des Dienstes durch desktop.NotifyArgs:
// Optionen enden mit „--“, Steuerzeichen fallen weg, Markup erscheint wörtlich.
func TestTrayNotifyEscapesAndEndsOptions(t *testing.T) {
	dir := t.TempDir()
	argv := filepath.Join(dir, "argv")
	script := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done > " + argv + "\n"
	if err := os.WriteFile(filepath.Join(dir, "notify-send"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	notify("-u critical", "eingefügt: <b>fett</b> & \x1b[2Jweg")
	b, err := os.ReadFile(argv)
	if err != nil {
		t.Fatal(err)
	}
	want := "-a\nseamwalk\n--\n-u critical\neingefügt: &lt;b&gt;fett&lt;/b&gt; &amp; [2Jweg\n"
	if string(b) != want {
		t.Fatalf("notify-send bekam %q", b)
	}
}

// Liegt ein Diktat in der Zwischenablage statt getippt, sagt die Rückmeldung das, nicht „eingefügt“.
func TestDictatedWordNamesClipboard(t *testing.T) {
	if w := dictatedWord(node.DictationResult{Text: "Grüße", Clipboard: true}); w != "in die Zwischenablage gelegt" {
		t.Fatal(w)
	}
	if w := dictatedWord(node.DictationResult{Text: "hallo"}); w != "eingefügt" {
		t.Fatal(w)
	}
}
