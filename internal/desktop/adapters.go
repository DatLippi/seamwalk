// Adapter der Werkzeuge: wl-clipboard und xclip (Zwischenablage), wtype, ydotool und xdotool (Tippen), pw-record und
// parecord (Aufnahme), hyprctl und xdotool (Monitore). Gelesen wird die Zwischenablage mit Größen- und Zeitgrenze
// (readTool); eine Kopie gilt nur, wenn sich ihre Typenliste beim Lesen nicht geändert hat.

package desktop

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ErrSecret meldet eine Kopie, die ihr Programm als geheim markiert hat (Passwortverwalter). Sie wird weder
// gelesen noch weitergegeben.
var ErrSecret = errors.New("als geheim markierte Kopie (Passwortverwalter) wird nicht geteilt")

// ErrTooBig meldet eine Kopie über der Grenze, die Read bekommt; gelesen wird nur bis knapp über die Grenze.
var ErrTooBig = errors.New("Zwischenablage zu groß")

// ErrChanged meldet, dass sich die Zwischenablage während des Lesens geändert hat. Die Kopie wird verworfen; der
// Beobachter meldet den neuen Inhalt ohnehin.
var ErrChanged = errors.New("Zwischenablage hat sich beim Lesen geändert")

// ErrNotTypable meldet Text, den das Werkzeug zum Tippen nicht richtig tippen kann (ydotool: nur ASCII).
var ErrNotTypable = errors.New("tippt nur ASCII, keine Umlaute")

// readTimeout ist die Frist für jede Abfrage der Zwischenablage: Ein Programm, das die Auswahl hält und nicht
// antwortet, hält sonst Read (und mit ihm das Teilen) bis zum Neustart auf.
var readTimeout = 10 * time.Second

// maxTypes begrenzt die Typenliste einer Kopie.
const maxTypes = 64 << 10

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

// Transferable sagt, ob ein Typ zwischen Rechnern übertragen wird: nur Text und Bilder (text/…, image/…) als gültiger
// MIME-Typ. Dateilisten (text/uri-list, x-special/gnome-copied-files) nennen Pfade eines Rechners; eingefügt im
// Dateimanager verschöben sie dort Dateien. Interne Ziele des Desktops (TARGETS, x-kde-…) fallen ebenso weg. Absender
// (PreferMime) und Empfänger prüfen mit derselben Regel.
func Transferable(t string) bool {
	if len(t) > 255 {
		return false
	}
	base, _, err := mime.ParseMediaType(t)
	if err != nil || base == "text/uri-list" {
		return false
	}
	return strings.HasPrefix(base, "text/") || strings.HasPrefix(base, "image/")
}

// PreferMime wählt aus den angebotenen Typen den, der übertragen wird: Text vor Bild (eine Tabellenzelle bietet beides
// an und soll als Text ankommen), sonst der erste übertragbare (Transferable).
func PreferMime(types []string) string {
	clean := types[:0:0]
	for _, t := range types {
		if t = strings.TrimSpace(t); Transferable(t) {
			clean = append(clean, t)
		}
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

func (wlClipboard) Read(ctx context.Context, max int64) (Item, error) {
	list := func() ([]string, error) {
		out, err := readTool(ctx, maxTypes, "wl-paste", "--list-types")
		if err != nil {
			return nil, fmt.Errorf("Zwischenablage leer oder wl-paste fehlt: %w", err)
		}
		return strings.Split(string(out), "\n"), nil
	}
	return readChecked(list, func(types []string) (Item, error) {
		mime := PreferMime(types)
		if mime == "" {
			return Item{}, fmt.Errorf("kein übertragbarer Typ in der Zwischenablage")
		}
		data, err := readTool(ctx, max, "wl-paste", "--no-newline", "--type", mime)
		return Item{Mime: mime, Data: data}, err
	})
}

// readChecked liest eine Kopie zwischen zwei Abfragen der Typenliste. Zeigt eine davon eine geheime Kopie, oder
// unterscheiden sie sich (die Zwischenablage wechselte, während read lief), gilt die Kopie nicht: Typen und Daten
// kommen aus getrennten Abfragen, und ein Passwortverwalter kann dazwischen kopieren.
func readChecked(list func() ([]string, error), read func(types []string) (Item, error)) (Item, error) {
	types, err := list()
	if err != nil {
		return Item{}, err
	}
	if IsSecret(types) {
		return Item{}, ErrSecret
	}
	it, err := read(types)
	if err != nil {
		return Item{}, err
	}
	again, err := list()
	if err != nil {
		return Item{}, err
	}
	if IsSecret(again) {
		return Item{}, ErrSecret
	}
	if !slices.Equal(types, again) {
		return Item{}, ErrChanged
	}
	return it, nil
}

// readTool führt ein Werkzeug aus und liefert seine Ausgabe, höchstens max Bytes und innerhalb von readTimeout.
// Wird die Ausgabe größer, endet das Werkzeug sofort und readTool meldet ErrTooBig, ohne den Rest zu lesen.
func readTool(ctx context.Context, max int64, bin string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	out := &cappedBuffer{max: max, over: cancel}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdout = out
	cmd.WaitDelay = time.Second // ein Kindprozess, der stdout offen hält, hält Wait nicht auf
	err := cmd.Run()
	data, exceeded := out.result()
	switch {
	case exceeded:
		return nil, fmt.Errorf("%w: mehr als %.0f MB", ErrTooBig, float64(max)/(1<<20))
	case err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, fmt.Errorf("%s antwortet nicht (Frist %s)", bin, readTimeout)
	case err != nil:
		return nil, err
	}
	return data, nil
}

// cappedBuffer nimmt höchstens max Bytes an; beim ersten Byte darüber ruft es over auf und verweigert den Rest. Nach
// result nimmt es nichts mehr an: Die Kopier-Goroutine von os/exec kann nach Ablauf von WaitDelay noch laufen.
type cappedBuffer struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	max      int64
	over     func()
	exceeded bool
	closed   bool
}

func (c *cappedBuffer) result() ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	return c.buf.Bytes(), c.exceeded
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return 0, os.ErrClosed
	}
	if int64(c.buf.Len())+int64(len(p)) > c.max {
		c.exceeded = true
		c.over()
		return 0, ErrTooBig
	}
	return c.buf.Write(p)
}

func (wlClipboard) Write(ctx context.Context, it Item) error {
	cmd := exec.CommandContext(ctx, "wl-copy", "--type", it.Mime)
	cmd.Stdin = bytes.NewReader(it.Data)
	return cmd.Run()
}

func (wlClipboard) Watch(ctx context.Context, _ int64, changed func()) error {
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

func (xClipboard) Read(ctx context.Context, max int64) (Item, error) {
	list := func() ([]string, error) {
		out, err := readTool(ctx, maxTypes, "xclip", "-selection", "clipboard", "-o", "-t", "TARGETS")
		if err != nil {
			return nil, err
		}
		return strings.Split(string(out), "\n"), nil
	}
	return readChecked(list, func(types []string) (Item, error) {
		mime := PreferMime(types)
		if mime == "" {
			mime = "UTF8_STRING"
		}
		data, err := readTool(ctx, max, "xclip", "-selection", "clipboard", "-o", "-t", mime)
		if mime == "UTF8_STRING" {
			mime = "text/plain;charset=utf-8"
		}
		return Item{Mime: mime, Data: data}, err
	})
}

func (xClipboard) Write(ctx context.Context, it Item) error {
	cmd := exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-i", "-t", it.Mime)
	cmd.Stdin = bytes.NewReader(it.Data)
	return cmd.Run()
}

func (c xClipboard) Watch(ctx context.Context, max int64, changed func()) error {
	var last [32]byte
	t := time.NewTicker(700 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			it, err := c.Read(ctx, max)
			if errors.Is(err, ErrTooBig) {
				// Einmal melden, damit der Dienst „zu groß“ zeigen kann; der Inhalt selbst wird nicht gelesen.
				it = Item{Mime: "zu groß"}
			} else if err != nil {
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

// cmdTyper schreibt Text über ein Werkzeug, das ihn auf stdin liest. asciiOnly: das Werkzeug kennt nur ASCII
// (ydotool 1.0.x schlägt Bytes ab 0x80 vorzeichenbehaftet in seiner Tastentabelle nach, Umlaute gingen still verloren
// oder würden zu falschen Tasten); solcher Text wird nicht getippt, sondern mit ErrNotTypable abgelehnt.
type cmdTyper struct {
	bin       string
	args      []string
	asciiOnly bool
}

func (c cmdTyper) Type(ctx context.Context, text string) error {
	if c.asciiOnly && !isASCII(text) {
		return fmt.Errorf("%s: %w", c.bin, ErrNotTypable)
	}
	cmd := exec.CommandContext(ctx, c.bin, c.args...)
	cmd.Stdin = strings.NewReader(text)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %v %s", c.bin, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// cmdRecorder nimmt mit pw-record oder parecord auf und beendet mit SIGINT, damit die WAV-Datei sauber endet. Stirbt
// seamwalk, bekommt der Rekorder SIGTERM (Pdeathsig): Von Hand gestartet räumt keine systemd-Unit hinter ihm auf, und
// das Mikrofon bliebe offen.
type cmdRecorder struct {
	bin  string
	args []string
}

func (c cmdRecorder) Start(ctx context.Context, path string) (func() error, error) {
	cmd := exec.Command(c.bin, append(append([]string{}, c.args...), path)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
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
