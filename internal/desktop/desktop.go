// Package desktop bundles everything that depends on the desktop: clipboard, inserting text, setting the pointer,
// recording the microphone and notifying. The rest of seamwalk knows only the interfaces here; Detect decides at
// start which adapter applies. A new desktop is a new adapter, not a special case in the core.
package desktop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"

	"github.com/datlippi/seamwalk/internal/ui"
)

// Item is clipboard content in one MIME type.
type Item struct {
	Mime string
	Data []byte
}

// Clipboard reads, writes and watches the clipboard.
type Clipboard interface {
	// Read reads at most max bytes; a larger copy reports ErrTooBig, a secret one ErrSecret.
	Read(ctx context.Context, max int64) (Item, error)
	Write(ctx context.Context, it Item) error
	// Watch calls changed on every change until ctx ends. A watcher that has to read for that (X11) reads at most
	// max bytes and reports a copy that is too big once as a change.
	Watch(ctx context.Context, max int64, changed func()) error
}

// Typer inserts text at the cursor. If the tool cannot type the text correctly, Type reports ErrNotTypable and
// types nothing.
type Typer interface {
	Type(ctx context.Context, text string) error
}

// Rect is a monitor in logical pixels.
type Rect struct{ X, Y, W, H int }

// Pointer reads the monitors (for hints in `seamwalk check`); the input backend sets the pointer.
type Pointer interface {
	Monitors(ctx context.Context) ([]Rect, error)
}

// Recorder records from the default microphone as WAV (16 kHz, mono); stop ends the recording.
type Recorder interface {
	Start(ctx context.Context, path string) (stop func() error, err error)
}

// Desktop is an adapter. Pointer may be nil (then seamwalk does not know the monitors).
type Desktop struct {
	Name      string
	Clipboard Clipboard
	Typer     Typer
	Pointer   Pointer
	Recorder  Recorder
	Notify    func(title, body string)
	// Lock locks the session (default: loginctl lock-session).
	Lock func(ctx context.Context) error
	// Missing names tools this desktop lacks.
	Missing []string
}

// ErrUnavailable means: a tool for this capability is missing.
var ErrUnavailable = errors.New("not available on this desktop")

// Env is the environment Detect recognizes the desktop from.
type Env struct {
	Getenv   func(string) string
	LookPath func(string) (string, error)
}

// OSEnv reads the real environment.
func OSEnv() Env { return Env{Getenv: os.Getenv, LookPath: exec.LookPath} }

// Kind recognizes the kind of desktop: hyprland, wlroots, kde, gnome, x11 or "".
func Kind(env Env) string {
	if env.Getenv("HYPRLAND_INSTANCE_SIGNATURE") != "" {
		return "hyprland"
	}
	cur := strings.ToLower(env.Getenv("XDG_CURRENT_DESKTOP"))
	wayland := env.Getenv("WAYLAND_DISPLAY") != ""
	switch {
	case wayland && strings.Contains(cur, "kde"):
		return "kde"
	case wayland && strings.Contains(cur, "gnome"):
		return "gnome"
	case wayland:
		return "wlroots"
	case env.Getenv("DISPLAY") != "":
		return "x11"
	}
	return ""
}

// NotifyArgs are the arguments for notify-send. Title and body can come from the neighbor: cleaned (ui.Clean) and
// after "--", so a text like "-u critical" does not count as an option. Notification servers read the body as markup
// (body-markup: bold, links); so <, > and & are escaped, and a foreign text appears literally. By the specification
// the title is plain text and stays unescaped, otherwise a server would show "&amp;".
func NotifyArgs(title, body string) []string {
	return []string{"-a", "seamwalk", "--", ui.Clean(title), escapeMarkup(ui.Clean(body))}
}

var markupEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func escapeMarkup(s string) string { return markupEscaper.Replace(s) }

// Detect builds the adapter for kind ("" = detect).
func Detect(kind string, env Env) (*Desktop, error) {
	if kind == "" {
		kind = Kind(env)
	}
	need := func(tools ...string) []string {
		var miss []string
		for _, t := range tools {
			if _, err := env.LookPath(t); err != nil {
				miss = append(miss, t)
			}
		}
		return miss
	}
	notify := func(title, body string) {
		if _, err := env.LookPath("notify-send"); err == nil {
			exec.Command("notify-send", NotifyArgs(title, body)...).Run()
		}
	}
	rec := pickRecorder(env)
	d := &Desktop{Name: kind, Notify: notify, Recorder: rec, Lock: func(ctx context.Context) error {
		return exec.CommandContext(ctx, "loginctl", "lock-session").Run()
	}}
	if rec == nil {
		d.Missing = append(d.Missing, "pw-record or parecord")
	}
	switch kind {
	case "hyprland":
		d.Clipboard = wlClipboard{}
		d.Typer = cmdTyper{bin: "wtype", args: []string{"-"}}
		d.Pointer = &hyprPointer{}
		d.Missing = append(d.Missing, need("wl-copy", "wl-paste", "wtype", "hyprctl")...)
	case "wlroots":
		d.Clipboard = wlClipboard{}
		d.Typer = cmdTyper{bin: "wtype", args: []string{"-"}}
		d.Missing = append(d.Missing, need("wl-copy", "wl-paste", "wtype")...)
	case "kde", "gnome":
		d.Clipboard = wlClipboard{}
		d.Typer = cmdTyper{bin: "ydotool", args: []string{"type", "--file", "-"}, asciiOnly: true}
		d.Missing = append(d.Missing, need("wl-copy", "wl-paste", "ydotool")...)
	case "x11":
		d.Clipboard = &xClipboard{}
		d.Typer = cmdTyper{bin: "xdotool", args: []string{"type", "--clearmodifiers", "--file", "-"}}
		d.Pointer = xPointer{}
		d.Missing = append(d.Missing, need("xclip", "xdotool")...)
	case "fake":
		return NewFake("fake").Desktop(), nil
	default:
		return nil, ErrNoSession
	}
	return d, nil
}

// ErrNoSession: neither Wayland nor X11 is visible, usually because the service does not see the session variables.
// Its text is one sentence; NoSessionFix is the fix, which `seamwalk check` prints on a line of its own.
var ErrNoSession = errors.New("no desktop detected: the service does not see the session variables of Wayland or X11")

// NoSessionFix says how to hand the session variables to the service.
const NoSessionFix = "run `systemctl --user import-environment WAYLAND_DISPLAY HYPRLAND_INSTANCE_SIGNATURE XDG_CURRENT_DESKTOP DISPLAY` once in the session (on Hyprland without uwsm as exec-once in hyprland.conf), then restart the service"

func pickRecorder(env Env) Recorder {
	if _, err := env.LookPath("pw-record"); err == nil {
		return cmdRecorder{"pw-record", []string{"--rate", "16000", "--channels", "1", "--format", "s16"}}
	}
	if _, err := env.LookPath("parecord"); err == nil {
		return cmdRecorder{"parecord", []string{"--file-format=wav", "--rate=16000", "--channels=1"}}
	}
	return nil
}
