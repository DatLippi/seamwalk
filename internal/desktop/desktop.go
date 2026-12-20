// Package desktop bündelt alles, was vom Desktop abhängt: Zwischenablage, Text einfügen, Zeiger setzen,
// Mikrofon aufnehmen und Benachrichtigen. Der Rest von seamwalk kennt nur die Interfaces hier; welcher Adapter
// gilt, entscheidet Detect beim Start. Ein neuer Desktop ist ein neuer Adapter, kein Sonderfall im Kern.
package desktop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"

	"github.com/datlippi/seamwalk/internal/ui"
)

// Item ist ein Zwischenablage-Inhalt in einem MIME-Typ.
type Item struct {
	Mime string
	Data []byte
}

// Clipboard liest, schreibt und beobachtet die Zwischenablage.
type Clipboard interface {
	// Read liest höchstens max Bytes; eine größere Kopie meldet ErrTooBig, eine geheime ErrSecret.
	Read(ctx context.Context, max int64) (Item, error)
	Write(ctx context.Context, it Item) error
	// Watch ruft changed bei jeder Änderung auf, bis ctx endet. Ein Beobachter, der dafür lesen muss (X11), liest
	// höchstens max Bytes und meldet eine zu große Kopie einmal als Änderung.
	Watch(ctx context.Context, max int64, changed func()) error
}

// Typer fügt Text an der Schreibmarke ein. Kann das Werkzeug den Text nicht richtig tippen, meldet Type
// ErrNotTypable und tippt nichts.
type Typer interface {
	Type(ctx context.Context, text string) error
}

// Rect ist ein Monitor in logischen Pixeln.
type Rect struct{ X, Y, W, H int }

// Pointer liest die Monitore (für Hinweise in `seamwalk pruefen`); den Zeiger setzt das Eingabe-Backend.
type Pointer interface {
	Monitors(ctx context.Context) ([]Rect, error)
}

// Recorder nimmt vom Standard-Mikrofon als WAV (16 kHz, mono) auf; stop beendet die Aufnahme.
type Recorder interface {
	Start(ctx context.Context, path string) (stop func() error, err error)
}

// Desktop ist ein Adapter. Pointer darf nil sein (dann kennt seamwalk die Monitore nicht).
type Desktop struct {
	Name      string
	Clipboard Clipboard
	Typer     Typer
	Pointer   Pointer
	Recorder  Recorder
	Notify    func(title, body string)
	// Lock sperrt die Sitzung (Standard: loginctl lock-session).
	Lock func(ctx context.Context) error
	// Missing nennt Werkzeuge, die für diesen Desktop fehlen.
	Missing []string
}

// ErrUnavailable heißt: für diese Fähigkeit fehlt ein Werkzeug.
var ErrUnavailable = errors.New("auf diesem Desktop nicht verfügbar")

// Env ist die Umgebung, aus der Detect den Desktop erkennt.
type Env struct {
	Getenv   func(string) string
	LookPath func(string) (string, error)
}

// OSEnv liest die echte Umgebung.
func OSEnv() Env { return Env{Getenv: os.Getenv, LookPath: exec.LookPath} }

// Kind erkennt die Art des Desktops: hyprland, wlroots, kde, gnome, x11 oder "".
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

// NotifyArgs sind die Argumente für notify-send. Titel und Text können vom Nachbarn stammen: gesäubert (ui.Clean) und
// hinter „--“, damit ein Text wie „-u critical“ nicht als Option zählt. Den Text deuten die Meldedienste als Markup
// (body-markup: Fett, Links); <, > und & werden darum maskiert, ein fremder Text erscheint wörtlich. Der Titel ist
// nach der Spezifikation reiner Text und bleibt unmaskiert, sonst zeigte ein Dienst „&amp;“.
func NotifyArgs(title, body string) []string {
	return []string{"-a", "seamwalk", "--", ui.Clean(title), escapeMarkup(ui.Clean(body))}
}

var markupEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func escapeMarkup(s string) string { return markupEscaper.Replace(s) }

// Detect baut den Adapter für kind ("" = erkennen).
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
		d.Missing = append(d.Missing, "pw-record oder parecord")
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
		return nil, errors.New("kein Desktop erkannt (weder Wayland noch X11): Der Dienst sieht die Sitzungsvariablen nicht. Einmal in der Sitzung `systemctl --user import-environment WAYLAND_DISPLAY HYPRLAND_INSTANCE_SIGNATURE XDG_CURRENT_DESKTOP DISPLAY` ausführen (bei Hyprland ohne uwsm gehört das in die hyprland.conf: exec-once), dann den Dienst neu starten; `\"desktop\"` in config.json legt nur die Art fest")
	}
	return d, nil
}

func pickRecorder(env Env) Recorder {
	if _, err := env.LookPath("pw-record"); err == nil {
		return cmdRecorder{"pw-record", []string{"--rate", "16000", "--channels", "1", "--format", "s16"}}
	}
	if _, err := env.LookPath("parecord"); err == nil {
		return cmdRecorder{"parecord", []string{"--file-format=wav", "--rate=16000", "--channels=1"}}
	}
	return nil
}
