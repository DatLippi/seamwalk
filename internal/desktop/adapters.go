package desktop

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ErrSecret meldet eine Kopie, die ihr Programm als geheim markiert hat (Passwortverwalter). Sie wird weder
// gelesen noch weitergegeben.
var ErrSecret = errors.New("als geheim markierte Kopie (Passwortverwalter) wird nicht geteilt")

// IsSecret sagt, ob die angebotenen Typen eine geheime Kopie anzeigen: KeePassXC, KDE und andere hängen
// x-kde-passwordManagerHint an, was KDE Connect und GSConnect ebenfalls beachten.
func IsSecret(types []string) bool {
	for _, t := range types {
		if strings.TrimSpace(t) == "x-kde-passwordManagerHint" {
			return true
		}
	}
	return false
}

// PreferMime wählt aus den angebotenen Typen den, der übertragen wird: Text vor Bild (eine Tabellenzelle bietet beides an und soll als Text ankommen), Bild vor dem Rest;
// interne Ziele des Desktops (TARGETS, SAVE_TARGETS, x-special/…) nie.
func PreferMime(types []string) string {
	clean := types[:0:0]
	for _, t := range types {
		t = strings.TrimSpace(t)
		// text/uri-list sind Pfade dieses Rechners – drüben gibt es sie nicht.
		if t == "" || strings.ToUpper(t) == t || strings.HasPrefix(t, "x-special/") || strings.HasPrefix(t, "x-kde-") || t == "text/uri-list" {
			continue
		}
		clean = append(clean, t)
	}
	for _, want := range []string{"text/plain;charset=utf-8", "text/plain", "image/png", "image/", "text/"} {
		for _, t := range clean {
			if t == want || (strings.HasSuffix(want, "/") && strings.HasPrefix(t, want)) {
				return t
			}
		}
	}
	if len(clean) > 0 {
		return clean[0]
	}
	return ""
}

// wlClipboard nutzt wl-clipboard (Wayland).
type wlClipboard struct{}

func (wlClipboard) Read(ctx context.Context) (Item, error) {
	out, err := exec.CommandContext(ctx, "wl-paste", "--list-types").Output()
	if err != nil {
		return Item{}, fmt.Errorf("Zwischenablage leer oder wl-paste fehlt: %w", err)
	}
	types := strings.Split(string(out), "\n")
	if IsSecret(types) {
		return Item{}, ErrSecret
	}
	mime := PreferMime(types)
	if mime == "" {
		return Item{}, fmt.Errorf("kein übertragbarer Typ in der Zwischenablage")
	}
	data, err := exec.CommandContext(ctx, "wl-paste", "--no-newline", "--type", mime).Output()
	return Item{Mime: mime, Data: data}, err
}

func (wlClipboard) Write(ctx context.Context, it Item) error {
	cmd := exec.CommandContext(ctx, "wl-copy", "--type", it.Mime)
	cmd.Stdin = bytes.NewReader(it.Data)
	return cmd.Run()
}

func (wlClipboard) Watch(ctx context.Context, changed func()) error {
	// wl-paste --watch startet den Befehl bei jeder Änderung; echo liefert je Änderung eine Zeile.
	cmd := exec.CommandContext(ctx, "wl-paste", "--watch", "echo")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		changed()
	}
	return cmd.Wait()
}

// xClipboard nutzt xclip; X11 meldet Änderungen nicht, darum wird alle 700 ms verglichen.
type xClipboard struct{}

func (xClipboard) Read(ctx context.Context) (Item, error) {
	out, err := exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-o", "-t", "TARGETS").Output()
	if err != nil {
		return Item{}, err
	}
	types := strings.Split(string(out), "\n")
	if IsSecret(types) {
		return Item{}, ErrSecret
	}
	mime := PreferMime(types)
	if mime == "" {
		mime = "UTF8_STRING"
	}
	data, err := exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-o", "-t", mime).Output()
	if mime == "UTF8_STRING" {
		mime = "text/plain;charset=utf-8"
	}
	return Item{Mime: mime, Data: data}, err
}

func (xClipboard) Write(ctx context.Context, it Item) error {
	cmd := exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-i", "-t", it.Mime)
	cmd.Stdin = bytes.NewReader(it.Data)
	return cmd.Run()
}

func (c xClipboard) Watch(ctx context.Context, changed func()) error {
	var last [32]byte
	t := time.NewTicker(700 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			it, err := c.Read(ctx)
			if err != nil {
				continue
			}
			h := sha256.Sum256(append([]byte(it.Mime), it.Data...))
			if h != last {
				last = h
				changed()
			}
		}
	}
}

// cmdTyper schreibt Text über ein Werkzeug, das ihn auf stdin liest.
type cmdTyper struct {
	bin  string
	args []string
}

func (c cmdTyper) Type(ctx context.Context, text string) error {
	cmd := exec.CommandContext(ctx, c.bin, c.args...)
	cmd.Stdin = strings.NewReader(text)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %v %s", c.bin, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// cmdRecorder nimmt mit pw-record oder parecord auf und beendet mit SIGINT, damit die WAV-Datei sauber endet.
type cmdRecorder struct {
	bin  string
	args []string
}

func (c cmdRecorder) Start(ctx context.Context, path string) (func() error, error) {
	cmd := exec.Command(c.bin, append(append([]string{}, c.args...), path)...)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() error {
		cmd.Process.Signal(syscall.SIGINT)
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			cmd.Process.Kill()
		}
		if st, err := os.Stat(path); err != nil || st.Size() <= 44 {
			return fmt.Errorf("Aufnahme leer (%s)", c.bin)
		}
		return nil
	}, nil
}

// hyprPointer nutzt hyprctl.
type hyprPointer struct{}

func (p *hyprPointer) Monitors(ctx context.Context) ([]Rect, error) {
	out, err := exec.CommandContext(ctx, "hyprctl", "monitors", "-j").Output()
	if err != nil {
		return nil, err
	}
	return ParseHyprMonitors(out)
}

// ParseHyprMonitors liest `hyprctl monitors -j` in logische Rechtecke (Größe geteilt durch Skalierung,
// bei 90°/270° gedreht).
func ParseHyprMonitors(data []byte) ([]Rect, error) {
	var ms []struct {
		X, Y          int
		Width, Height int
		Scale         float64
		Transform     int
		Disabled      bool
	}
	if err := json.Unmarshal(data, &ms); err != nil {
		return nil, err
	}
	var out []Rect
	for _, m := range ms {
		if m.Disabled {
			continue
		}
		s := m.Scale
		if s <= 0 {
			s = 1
		}
		w, h := int(float64(m.Width)/s+0.5), int(float64(m.Height)/s+0.5)
		if m.Transform%2 == 1 {
			w, h = h, w
		}
		out = append(out, Rect{X: m.X, Y: m.Y, W: w, H: h})
	}
	return out, nil
}

// xPointer nutzt xdotool; der ganze Bildschirm gilt als ein Monitor.
type xPointer struct{}

func (xPointer) Monitors(ctx context.Context) ([]Rect, error) {
	out, err := exec.CommandContext(ctx, "xdotool", "getdisplaygeometry").Output()
	if err != nil {
		return nil, err
	}
	f := strings.Fields(string(out))
	if len(f) != 2 {
		return nil, fmt.Errorf("xdotool getdisplaygeometry: %q", out)
	}
	w, _ := strconv.Atoi(f[0])
	h, _ := strconv.Atoi(f[1])
	return []Rect{{W: w, H: h}}, nil
}
