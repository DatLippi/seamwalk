package desktop

import (
	"context"
	"encoding/binary"
	"os"
	"sync"
)

// Fake ist ein Desktop im Speicher: Zwischenablage, eingefügter Text, Zeiger und Aufnahmen lassen sich
// nachlesen. Für Tests und `seamwalk vorfuehren`; er öffnet weder Mikrofon noch Lautsprecher.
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
	// Speech ist, was das Fake-Mikrofon „hört“ (wird als Marke in die WAV-Datei geschrieben).
	Speech string
	// ASCIIOnly lässt Type wie ydotool Text außerhalb von ASCII mit ErrNotTypable ablehnen.
	ASCIIOnly bool
}

// NewFake liefert einen Fake mit einem Full-HD-Monitor.
func NewFake(name string) *Fake {
	return &Fake{Name: name, Screens: []Rect{{W: 1920, H: 1080}}, Speech: "hallo"}
}

// Desktop verpackt den Fake als Adapter.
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

// LockCount liefert, wie oft gesperrt wurde.
func (f *Fake) LockCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Locked
}

// Notices liefert die bisher gezeigten Meldungen.
func (f *Fake) Notices() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.Notes...)
}

// Copy simuliert Strg+C.
func (f *Fake) Copy(it Item) { f.Write(context.Background(), it) }

// Clip liefert den aktuellen Inhalt.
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

// TypedText liefert alles Eingefügte.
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

// Start schreibt eine kurze, stille WAV-Datei; Speech steht als Marke im LIST-Block, damit ein Fake-Backend
// „hört“, was gesagt wurde.
func (f *Fake) Start(_ context.Context, path string) (func() error, error) {
	f.mu.Lock()
	f.Recorded++
	speech := f.Speech
	f.mu.Unlock()
	return func() error { return os.WriteFile(path, FakeWAV(speech), 0o600) }, nil
}

// FakeWAV baut eine gültige WAV-Datei (16 kHz, mono, 0,1 s Stille) mit text als Marke.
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

// FakeWAVText liest die Marke aus FakeWAV wieder aus ("" wenn keine da ist).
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

// Watching liefert die Zahl der Beobachter der Zwischenablage.
func (f *Fake) Watching() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.watchers)
}
