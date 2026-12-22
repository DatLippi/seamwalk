// Tool adapters: wl-clipboard and xclip (clipboard), wtype, ydotool and xdotool (typing), pw-record and parecord
// (recording), hyprctl and xdotool (monitors). The clipboard is read with a size and time limit (readTool); a copy
// counts only if its type list did not change while it was read.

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

// ErrSecret reports a copy its program marked as secret (password manager). It is neither read nor passed on.
var ErrSecret = errors.New("copy marked as secret (password manager) is not shared")

// ErrTooBig reports a copy above the limit Read gets; it reads only to just past the limit.
var ErrTooBig = errors.New("clipboard too big")

// ErrChanged reports that the clipboard changed while it was read. The copy is dropped; the watcher reports the new
// content anyway.
var ErrChanged = errors.New("clipboard changed while it was read")

// ErrNotTypable reports text the typing tool cannot type correctly (ydotool: ASCII only).
var ErrNotTypable = errors.New("types ASCII only, no accented letters")

// readTimeout is the deadline for every clipboard query: a program that holds the selection and does not answer
// would otherwise hold up Read (and sharing with it) until a restart.
var readTimeout = 10 * time.Second

// maxTypes limits the type list of a copy.
const maxTypes = 64 << 10

// IsSecret says whether the offered types mark a secret copy: KeePassXC, KDE and others add
// x-kde-passwordManagerHint, which KDE Connect and GSConnect respect too.
func IsSecret(types []string) bool {
	for _, t := range types {
		if strings.TrimSpace(t) == "x-kde-passwordManagerHint" {
			return true
		}
	}
	return false
}

// Transferable says whether a type is carried between machines: only text and images (text/…, image/…) as a valid
// MIME type. File lists (text/uri-list, x-special/gnome-copied-files) name paths of one machine; pasted in a file
// manager they would move files there. Internal desktop targets (TARGETS, x-kde-…) are dropped as well. Sender
// (PreferMime) and receiver check with the same rule.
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

// PreferMime picks the offered type that is carried: text before image (a table cell offers both and should arrive
// as text), otherwise the first transferable one (Transferable).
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

// wlClipboard uses wl-clipboard (Wayland).
type wlClipboard struct{}

func (wlClipboard) Read(ctx context.Context, max int64) (Item, error) {
	list := func() ([]string, error) {
		out, err := readTool(ctx, maxTypes, "wl-paste", "--list-types")
		if err != nil {
			return nil, fmt.Errorf("clipboard empty or wl-paste missing: %w", err)
		}
		return strings.Split(string(out), "\n"), nil
	}
	return readChecked(list, func(types []string) (Item, error) {
		mime := PreferMime(types)
		if mime == "" {
			return Item{}, fmt.Errorf("no transferable type in the clipboard")
		}
		data, err := readTool(ctx, max, "wl-paste", "--no-newline", "--type", mime)
		return Item{Mime: mime, Data: data}, err
	})
}

// readChecked reads a copy between two queries of the type list. If one of them shows a secret copy, or they differ
// (the clipboard changed while read ran), the copy does not count: types and data come from separate queries, and a
// password manager can copy in between.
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

// readTool runs a tool and returns its output, at most max bytes and within readTimeout. If the output grows larger,
// the tool ends at once and readTool reports ErrTooBig without reading the rest.
func readTool(ctx context.Context, max int64, bin string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	out := &cappedBuffer{max: max, over: cancel}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdout = out
	cmd.WaitDelay = time.Second // a child process that keeps stdout open does not hold up Wait
	err := cmd.Run()
	data, exceeded := out.result()
	switch {
	case exceeded:
		return nil, fmt.Errorf("%w: more than %.0f MB", ErrTooBig, float64(max)/(1<<20))
	case err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, fmt.Errorf("%s does not answer (deadline %s)", bin, readTimeout)
	case err != nil:
		return nil, err
	}
	return data, nil
}

// cappedBuffer takes at most max bytes; at the first byte beyond it calls over and refuses the rest. After result it
// takes nothing more: the copy goroutine of os/exec can still run after WaitDelay has passed.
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
	// wl-paste --watch starts the command on every change; echo gives one line per change.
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

// xClipboard uses xclip; X11 does not report changes, so it compares every 700 ms.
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
				// Report once so the service can show "too big"; the content itself is not read.
				it = Item{Mime: "too big"}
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

// cmdTyper writes text through a tool that reads it on stdin. asciiOnly: the tool knows only ASCII (ydotool 1.0.x
// looks up bytes from 0x80 as signed in its key table, so accented letters were silently lost or became wrong keys);
// such text is not typed but refused with ErrNotTypable.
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

// cmdRecorder records with pw-record or parecord and ends with SIGINT so the WAV file ends cleanly. If seamwalk dies,
// the recorder gets SIGTERM (Pdeathsig): started by hand, no systemd unit cleans up after it, and the microphone
// would stay open.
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
			return fmt.Errorf("recording empty (%s)", c.bin)
		}
		return nil
	}, nil
}

// hyprPointer uses hyprctl.
type hyprPointer struct{}

func (p *hyprPointer) Monitors(ctx context.Context) ([]Rect, error) {
	out, err := exec.CommandContext(ctx, "hyprctl", "monitors", "-j").Output()
	if err != nil {
		return nil, err
	}
	return ParseHyprMonitors(out)
}

// ParseHyprMonitors reads `hyprctl monitors -j` into logical rectangles (size divided by scale, swapped at
// 90°/270°).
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

// xPointer uses xdotool; the whole screen counts as one monitor.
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
