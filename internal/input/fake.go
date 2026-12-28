package input

import (
	"errors"
	"sync"
)

// Fake is a backend for tests: it remembers every call, and tests push events in.
type Fake struct {
	mu       sync.Mutex
	events   chan Event
	closed   bool
	Edges    map[Side]EdgeKind
	Injected []Event
	Warps    []Event  // Side, Frac
	Ungrabs  []Event  // Side, Frac
	Own      []byte   // own keymap (Keymapper)
	Used     [][]byte // calls of UseKeymap, nil = back to the own one
	notReady string   // why the backend is not ready; "" = ready (Readier)
	ready    chan struct{}
	consent  Consent
	Asked    int  // calls of Ask
	Lenient  bool // takes Warp and Inject even while not ready, as a locked KDE does
}

var (
	_ Keymapper = (*Fake)(nil)
	_ Asker     = (*Fake)(nil)
)

// Ready see Readier.
func (f *Fake) Ready() (bool, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.notReady == "", f.notReady
}

// ReadyChanged see Readier.
func (f *Fake) ReadyChanged() <-chan struct{} { return f.ready }

// SetReady makes the backend ready (why "") or not; then Warp and Inject fail, as with a real one.
func (f *Fake) SetReady(why string) {
	f.mu.Lock()
	f.notReady = why
	f.mu.Unlock()
	select {
	case f.ready <- struct{}{}:
	default:
	}
}

// SetConsent sets what Consent returns.
func (f *Fake) SetConsent(c Consent) { f.mu.Lock(); f.consent = c; f.mu.Unlock() }

// Consent see Asker.
func (f *Fake) Consent() Consent { f.mu.Lock(); defer f.mu.Unlock(); return f.consent }

// Ask see Asker.
func (f *Fake) Ask() { f.mu.Lock(); f.Asked++; f.mu.Unlock() }

// Keymap see Keymapper.
func (f *Fake) Keymap() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Own
}

// UseKeymap see Keymapper.
func (f *Fake) UseKeymap(km []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Used = append(f.Used, km)
	return nil
}

// Keymaps returns the calls of UseKeymap as a copy.
func (f *Fake) Keymaps() [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]byte(nil), f.Used...)
}

// Lock and Unlock lock the fake for direct access to Edges in tests.
func (f *Fake) Lock()   { f.mu.Lock() }
func (f *Fake) Unlock() { f.mu.Unlock() }

// NewFake creates a fake.
func NewFake() *Fake {
	return &Fake{events: make(chan Event, 256), Edges: map[Side]EdgeKind{}, ready: make(chan struct{}, 1)}
}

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
	if f.notReady != "" && !f.Lenient {
		return errors.New(f.notReady)
	}
	f.Warps = append(f.Warps, Event{Kind: Cross, Side: side, Frac: frac})
	return nil
}

func (f *Fake) Inject(e Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e.Kind == Cross || e.Kind == Lost {
		return errors.New("input: Cross and Lost cannot be injected")
	}
	if f.notReady != "" && !f.Lenient {
		return errors.New(f.notReady)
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

// Push lets an event arrive from the desktop.
func (f *Fake) Push(e Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.events <- e
	}
}

// Snapshot returns the injected events as a copy.
func (f *Fake) Snapshot() (injected, warps, ungrabs []Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Event(nil), f.Injected...), append([]Event(nil), f.Warps...), append([]Event(nil), f.Ungrabs...)
}
