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

// fakeTool puts a shell script as a tool into dir; PATH then points there first.
func fakeTool(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
}

// A copy above the limit is not read whole: Read stops at the first byte beyond it and reports ErrTooBig.
func TestReadStopsAtSizeLimit(t *testing.T) {
	dir := t.TempDir()
	// 64 MiB of zeros; with a limit of 1 MiB Read must not read all of it.
	fakeTool(t, dir, "wl-paste", `case "$*" in *--list-types*) echo text/plain;; *) head -c 67108864 /dev/zero;; esac`+"\n")
	fakeTool(t, dir, "xclip", `case "$*" in *TARGETS*) echo text/plain;; *) head -c 67108864 /dev/zero;; esac`+"\n")
	for name, c := range map[string]Clipboard{"wayland": wlClipboard{}, "x11": xClipboard{}} {
		it, err := c.Read(context.Background(), 1<<20)
		if !errors.Is(err, ErrTooBig) || len(it.Data) != 0 {
			t.Errorf("%s: Read = %d bytes, %v; want ErrTooBig without data", name, len(it.Data), err)
		}
	}
	// Exactly at the limit it still works.
	fakeTool(t, dir, "wl-paste", `case "$*" in *--list-types*) echo text/plain;; *) head -c 1048576 /dev/zero;; esac`+"\n")
	if it, err := (wlClipboard{}).Read(context.Background(), 1<<20); err != nil || len(it.Data) != 1<<20 {
		t.Fatalf("copy exactly at the limit: %d bytes, %v", len(it.Data), err)
	}
}

// If the selection owner does not answer, Read ends after readTimeout with an error instead of stopping sharing.
func TestReadGivesUpOnSilentClipboardOwner(t *testing.T) {
	old := readTimeout
	readTimeout = 200 * time.Millisecond
	t.Cleanup(func() { readTimeout = old })
	dir := t.TempDir()
	fakeTool(t, dir, "xclip", `case "$*" in *TARGETS*) echo text/plain;; *) exec sleep 30;; esac`+"\n")
	_, err := (xClipboard{}).Read(context.Background(), 1<<20)
	if err == nil || !strings.Contains(err.Error(), "does not answer") {
		t.Fatalf("Read = %v, want \"does not answer\"", err)
	}
}

// If a password manager copies between the type list and the data query, its copy does not go out; if the clipboard
// changes in some other way while it is read, the copy does not count either.
func TestReadDropsCopyThatChangedWhileReading(t *testing.T) {
	for name, tc := range map[string]struct{ later, want string }{
		"password manager": {`printf 'text/plain\nx-kde-passwordManagerHint\n'`, "secret"},
		"other content":    {`printf 'image/png\n'`, "changed"},
	} {
		dir := t.TempDir()
		state := filepath.Join(dir, "read")
		// The first type list is plain text; after the data query something else is in the clipboard.
		fakeTool(t, dir, "wl-paste", `case "$*" in
  *--list-types*) if [ -f "`+state+`" ]; then `+tc.later+`; else printf 'text/plain\n'; fi;;
  *) touch "`+state+`"; printf 'copy';;
esac
`)
		it, err := (wlClipboard{}).Read(context.Background(), 1<<20)
		if err == nil || !strings.Contains(err.Error(), tc.want) || len(it.Data) != 0 {
			t.Errorf("%s: Read = %q, %v; want an error with %q", name, it.Data, err, tc.want)
		}
	}
	// If the copy is secret from the start, its data is never read.
	dir := t.TempDir()
	read := filepath.Join(dir, "read")
	fakeTool(t, dir, "wl-paste", `case "$*" in
  *--list-types*) printf 'text/plain\nx-kde-passwordManagerHint\n';;
  *) touch "`+read+`"; printf 'secret';;
esac
`)
	if _, err := (wlClipboard{}).Read(context.Background(), 1<<20); !errors.Is(err, ErrSecret) {
		t.Fatalf("secret copy: %v", err)
	}
	if _, err := os.Stat(read); err == nil {
		t.Fatal("data of a secret copy was read")
	}
	// If the type list stays the same, the copy counts.
	dir = t.TempDir()
	fakeTool(t, dir, "xclip", `case "$*" in *TARGETS*) printf 'TARGETS\nUTF8_STRING\ntext/plain\n';; *) printf 'copy';; esac`+"\n")
	if it, err := (xClipboard{}).Read(context.Background(), 1<<20); err != nil || string(it.Data) != "copy" {
		t.Fatalf("unchanged copy: %q, %v", it.Data, err)
	}
}

// ydotool types only ASCII correctly; other text is refused instead of being silently mangled. The adapter for KDE
// and GNOME sets this, the other tools type Unicode.
func TestYdotoolRefusesNonASCII(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "typed")
	fakeTool(t, dir, "ydotool", `cat >> "`+out+`"`+"\n")
	typer := cmdTyper{bin: "ydotool", args: []string{"type", "--file", "-"}, asciiOnly: true}
	for _, text := range []string{"Grüße", "a\x80"} { // german-ok: a non-ASCII input; a single byte 0x80 is not ASCII either
		if err := typer.Type(context.Background(), text); !errors.Is(err, ErrNotTypable) {
			t.Fatalf("Type(%q) = %v, want ErrNotTypable", text, err)
		}
	}
	if err := typer.Type(context.Background(), "hello world"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(out); string(b) != "hello world" {
		t.Fatalf("ydotool got %q", b)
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
			t.Errorf("%s: asciiOnly = %v, want %v", kind, got, want)
		}
	}
}
