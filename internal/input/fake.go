package input

import (
	"errors"
	"sync"
)

// Fake ist ein Backend für Tests: Es merkt sich alle Aufrufe, und Tests schieben Ereignisse hinein.
type Fake struct {
	mu       sync.Mutex
	events   chan Event
	closed   bool
	Edges    map[Side]EdgeKind
	Injected []Event
	Warps    []Event  // Side, Frac
	Ungrabs  []Event  // Side, Frac
	Own      []byte   // eigene Belegung (Keymapper)
	Used     [][]byte // Aufrufe von UseKeymap, nil = eigene zurück
}

var _ Keymapper = (*Fake)(nil)

// Keymap siehe Keymapper.
func (f *Fake) Keymap() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Own
}

// UseKeymap siehe Keymapper.
func (f *Fake) UseKeymap(km []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Used = append(f.Used, km)
	return nil
}

// Keymaps liefert die Aufrufe von UseKeymap als Kopie.
func (f *Fake) Keymaps() [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]byte(nil), f.Used...)
}

// Lock und Unlock sperren das Fake für direkten Zugriff auf Edges in Tests.
func (f *Fake) Lock()   { f.mu.Lock() }
func (f *Fake) Unlock() { f.mu.Unlock() }

// NewFake legt ein Fake an.
func NewFake() *Fake { return &Fake{events: make(chan Event, 256), Edges: map[Side]EdgeKind{}} }

func (f *Fake) SetEdges(k map[Side]EdgeKind) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Edges = map[Side]EdgeKind{}
	for s, v := range k {
		f.Edges[s] = v
	}
	return nil
}

func (f *Fake) Events() <-chan Event { return f.events }

func (f *Fake) Ungrab(side Side, frac float64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Ungrabs = append(f.Ungrabs, Event{Kind: Cross, Side: side, Frac: frac})
	return nil
}

func (f *Fake) Warp(side Side, frac float64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Warps = append(f.Warps, Event{Kind: Cross, Side: side, Frac: frac})
	return nil
}

func (f *Fake) Inject(e Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e.Kind == Cross || e.Kind == Lost {
		return errors.New("input: Cross und Lost lassen sich nicht einspielen")
	}
	f.Injected = append(f.Injected, e)
	return nil
}

func (f *Fake) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.closed = true
		close(f.events)
	}
	return nil
}

// Push lässt ein Ereignis vom Desktop eintreffen.
func (f *Fake) Push(e Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.events <- e
	}
}

// Snapshot liefert die eingespielten Ereignisse als Kopie.
func (f *Fake) Snapshot() (injected, warps, ungrabs []Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Event(nil), f.Injected...), append([]Event(nil), f.Warps...), append([]Event(nil), f.Ungrabs...)
}
