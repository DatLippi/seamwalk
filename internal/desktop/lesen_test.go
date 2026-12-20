package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeTool legt ein Shell-Skript als Werkzeug in dir an; PATH zeigt danach zuerst dorthin.
func fakeTool(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
}

// Eine Kopie über der Grenze wird nicht ganz gelesen: Read bricht beim ersten Byte darüber ab und meldet ErrTooBig.
func TestReadStopsAtSizeLimit(t *testing.T) {
	dir := t.TempDir()
	// 64 MiB Nullen; mit einer Grenze von 1 MiB darf Read das nicht ganz einlesen.
	fakeTool(t, dir, "wl-paste", `case "$*" in *--list-types*) echo text/plain;; *) head -c 67108864 /dev/zero;; esac`+"\n")
	fakeTool(t, dir, "xclip", `case "$*" in *TARGETS*) echo text/plain;; *) head -c 67108864 /dev/zero;; esac`+"\n")
	for name, c := range map[string]Clipboard{"wayland": wlClipboard{}, "x11": xClipboard{}} {
		it, err := c.Read(context.Background(), 1<<20)
		if !errors.Is(err, ErrTooBig) || len(it.Data) != 0 {
			t.Errorf("%s: Read = %d Bytes, %v; erwartet ErrTooBig ohne Daten", name, len(it.Data), err)
		}
	}
	// Genau an der Grenze geht es noch.
	fakeTool(t, dir, "wl-paste", `case "$*" in *--list-types*) echo text/plain;; *) head -c 1048576 /dev/zero;; esac`+"\n")
	if it, err := (wlClipboard{}).Read(context.Background(), 1<<20); err != nil || len(it.Data) != 1<<20 {
		t.Fatalf("Kopie genau an der Grenze: %d Bytes, %v", len(it.Data), err)
	}
}

// Antwortet der Besitzer der Auswahl nicht, endet Read nach readTimeout mit einem Fehler, statt das Teilen anzuhalten.
func TestReadGivesUpOnSilentClipboardOwner(t *testing.T) {
	old := readTimeout
	readTimeout = 200 * time.Millisecond
	t.Cleanup(func() { readTimeout = old })
	dir := t.TempDir()
	fakeTool(t, dir, "xclip", `case "$*" in *TARGETS*) echo text/plain;; *) exec sleep 30;; esac`+"\n")
	_, err := (xClipboard{}).Read(context.Background(), 1<<20)
	if err == nil || !strings.Contains(err.Error(), "antwortet nicht") {
		t.Fatalf("Read = %v, erwartet „antwortet nicht“", err)
	}
}

// Kopiert ein Passwortverwalter zwischen Typenliste und Datenabfrage, geht seine Kopie nicht hinaus; ändert sich die
// Zwischenablage sonst beim Lesen, gilt die Kopie ebenfalls nicht.
func TestReadDropsCopyThatChangedWhileReading(t *testing.T) {
	for name, tc := range map[string]struct{ later, want string }{
		"Passwortverwalter": {`printf 'text/plain\nx-kde-passwordManagerHint\n'`, "geheim"},
		"anderer Inhalt":    {`printf 'image/png\n'`, "geändert"},
	} {
		dir := t.TempDir()
		state := filepath.Join(dir, "gelesen")
		// Die erste Typenliste ist gewöhnlicher Text; nach der Datenabfrage liegt etwas anderes in der Zwischenablage.
		fakeTool(t, dir, "wl-paste", `case "$*" in
  *--list-types*) if [ -f "`+state+`" ]; then `+tc.later+`; else printf 'text/plain\n'; fi;;
  *) touch "`+state+`"; printf 'kopie';;
esac
`)
		it, err := (wlClipboard{}).Read(context.Background(), 1<<20)
		if err == nil || !strings.Contains(err.Error(), tc.want) || len(it.Data) != 0 {
			t.Errorf("%s: Read = %q, %v; erwartet Fehler mit „%s“", name, it.Data, err, tc.want)
		}
	}
	// Ist die Kopie von Anfang an geheim, werden ihre Daten gar nicht erst gelesen.
	dir := t.TempDir()
	read := filepath.Join(dir, "gelesen")
	fakeTool(t, dir, "wl-paste", `case "$*" in
  *--list-types*) printf 'text/plain\nx-kde-passwordManagerHint\n';;
  *) touch "`+read+`"; printf 'geheim';;
esac
`)
	if _, err := (wlClipboard{}).Read(context.Background(), 1<<20); !errors.Is(err, ErrSecret) {
		t.Fatalf("geheime Kopie: %v", err)
	}
	if _, err := os.Stat(read); err == nil {
		t.Fatal("Daten einer geheimen Kopie gelesen")
	}
	// Bleibt die Typenliste gleich, gilt die Kopie.
	dir = t.TempDir()
	fakeTool(t, dir, "xclip", `case "$*" in *TARGETS*) printf 'TARGETS\nUTF8_STRING\ntext/plain\n';; *) printf 'kopie';; esac`+"\n")
	if it, err := (xClipboard{}).Read(context.Background(), 1<<20); err != nil || string(it.Data) != "kopie" {
		t.Fatalf("unveränderte Kopie: %q, %v", it.Data, err)
	}
}

// ydotool tippt nur ASCII richtig; anderer Text wird abgelehnt, statt still verstümmelt zu werden. Der Adapter für
// KDE und GNOME setzt das, die anderen Werkzeuge tippen Unicode.
func TestYdotoolRefusesNonASCII(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "getippt")
	fakeTool(t, dir, "ydotool", `cat >> "`+out+`"`+"\n")
	typer := cmdTyper{bin: "ydotool", args: []string{"type", "--file", "-"}, asciiOnly: true}
	for _, text := range []string{"Grüße", "a\x80"} { // auch ein einzelnes Byte 0x80 ist kein ASCII
		if err := typer.Type(context.Background(), text); !errors.Is(err, ErrNotTypable) {
			t.Fatalf("Type(%q) = %v, erwartet ErrNotTypable", text, err)
		}
	}
	if err := typer.Type(context.Background(), "hallo welt"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(out); string(b) != "hallo welt" {
		t.Fatalf("an ydotool ging %q", b)
	}
	env := Env{Getenv: func(k string) string {
		return map[string]string{"WAYLAND_DISPLAY": "wayland-1", "XDG_CURRENT_DESKTOP": "KDE"}[k]
	}, LookPath: func(string) (string, error) { return "", nil }}
	for kind, want := range map[string]bool{"kde": true, "gnome": true, "wlroots": false, "x11": false} {
		d, err := Detect(kind, env)
		if err != nil {
			t.Fatal(err)
		}
		if got := d.Typer.(cmdTyper).asciiOnly; got != want {
			t.Errorf("%s: asciiOnly = %v, erwartet %v", kind, got, want)
		}
	}
}
