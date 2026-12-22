package desktop

import (
	"context"
	"encoding/binary"
	"os"
	"sync"
)

// Fake is a desktop in memory: clipboard, inserted text, pointer and recordings can be read back. For tests and
// `seamwalk demo`; it opens neither microphone nor speaker.
type Fake struct {
	Name     string
	mu       sync.Mutex
	clip     Item
	watchers []chan struct{}
	Typed    []string
	X, Y     int
	Screens  []Rect
	Notes    []string
	Recorded int
	Locked   int
	// Speech is what the fake microphone "hears" (written as a marker into the WAV file).
	Speech string
	// ASCIIOnly makes Type refuse text outside ASCII with ErrNotTypable, as ydotool does.
	ASCIIOnly bool
}

// NewFake returns a fake with one full-HD monitor.
func NewFake(name string) *Fake {
	return &Fake{Name: name, Screens: []Rect{{W: 1920, H: 1080}}, Speech: "hello"}
}

// Desktop wraps the fake as an adapter.
func (f *Fake) Desktop() *Desktop {
	return &Desktop{Name: "fake", Clipboard: f, Typer: f, Pointer: f, Recorder: f, Notify: f.notify, Lock: f.lock}
}

func (f *Fake) notify(title, body string) {
	f.mu.Lock()
	f.Notes = append(f.Notes, title+": "+body)
	f.mu.Unlock()
}

func (f *Fake) lock(context.Context) error {
	f.mu.Lock()
	f.Locked++
	f.mu.Unlock()
	return nil
}

// LockCount returns how often the session was locked.
func (f *Fake) LockCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Locked
}

// Notices returns the notifications shown so far.
func (f *Fake) Notices() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.Notes...)
}

// Copy simulates Ctrl+C.
func (f *Fake) Copy(it Item) { f.Write(context.Background(), it) }

// Clip returns the current content.
func (f *Fake) Clip() Item {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.clip
}

func (f *Fake) Read(_ context.Context, max int64) (Item, error) {
	it := f.Clip()
	if int64(len(it.Data)) > max {
		return Item{}, ErrTooBig
	}
	return it, nil
}

func (f *Fake) Write(_ context.Context, it Item) error {
	f.mu.Lock()
	f.clip = Item{Mime: it.Mime, Data: append([]byte(nil), it.Data...)}
	ws := append([]chan struct{}(nil), f.watchers...)
	f.mu.Unlock()
	for _, w := range ws {
		select {
		case w <- struct{}{}:
		default:
		}
	}
	return nil
}

func (f *Fake) Watch(ctx context.Context, _ int64, changed func()) error {
	ch := make(chan struct{}, 16)
	f.mu.Lock()
	f.watchers = append(f.watchers, ch)
	f.mu.Unlock()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ch:
			changed()
		}
	}
}

func (f *Fake) Type(_ context.Context, text string) error {
	f.mu.Lock()
	if f.ASCIIOnly && !isASCII(text) {
		f.mu.Unlock()
		return ErrNotTypable
	}
	f.Typed = append(f.Typed, text)
	f.mu.Unlock()
	return nil
}

// TypedText returns everything inserted.
func (f *Fake) TypedText() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.Typed...)
}

func (f *Fake) Monitors(context.Context) ([]Rect, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Rect(nil), f.Screens...), nil
}

// Start writes a short, silent WAV file; Speech sits as a marker in the LIST chunk so a fake backend "hears" what
// was said.
func (f *Fake) Start(_ context.Context, path string) (func() error, error) {
	f.mu.Lock()
	f.Recorded++
	speech := f.Speech
	f.mu.Unlock()
	return func() error { return os.WriteFile(path, FakeWAV(speech), 0o600) }, nil
}

// FakeWAV builds a valid WAV file (16 kHz, mono, 0.1 s of silence) with text as a marker.
func FakeWAV(text string) []byte {
	samples := make([]byte, 3200)
	info := append([]byte("INFOICMT"), le32(uint32(len(text)))...)
	info = append(info, text...)
	if len(text)%2 == 1 {
		info = append(info, 0)
	}
	var b []byte
	b = append(b, "RIFF"...)
	b = append(b, le32(uint32(4+8+16+8+len(info)+8+len(samples)))...)
	b = append(b, "WAVEfmt "...)
	b = append(b, le32(16)...)
	b = append(b, 1, 0, 1, 0)
	b = append(b, le32(16000)...)
	b = append(b, le32(32000)...)
	b = append(b, 2, 0, 16, 0)
	b = append(b, "LIST"...)
	b = append(b, le32(uint32(len(info)))...)
	b = append(b, info...)
	b = append(b, "data"...)
	b = append(b, le32(uint32(len(samples)))...)
	return append(b, samples...)
}

// FakeWAVText reads the marker from FakeWAV back ("" if there is none).
func FakeWAVText(wav []byte) string {
	i := indexOf(wav, []byte("ICMT"))
	if i < 0 || i+8 > len(wav) {
		return ""
	}
	n := int(binary.LittleEndian.Uint32(wav[i+4 : i+8]))
	if i+8+n > len(wav) {
		return ""
	}
	return string(wav[i+8 : i+8+n])
}

func le32(v uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return b
}

func indexOf(b, sub []byte) int {
	for i := 0; i+len(sub) <= len(b); i++ {
		if string(b[i:i+len(sub)]) == string(sub) {
			return i
		}
	}
	return -1
}

// Watching returns the number of clipboard watchers.
func (f *Fake) Watching() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.watchers)
}
