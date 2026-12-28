// Package portal is the input backend for KDE and GNOME through the desktop portals: InputCapture (capturing) and
// RemoteDesktop (injecting), both over the EI protocol (internal/input/ei).
//
// Both portals ask the user once. The desktop then hands out a restore token that is valid for one start; the next
// one comes with that start (tokens.go). The sessions go away whenever the desktop wants: GNOME closes them when the
// screen locks, both close them when the user switches remote control off. worker.go decides what to do then;
// Ready tells the core whether the mouse can cross right now.
//
// State: the sessions stand and are kept. Capturing at an edge and injecting come next
// (docs/plans/2026-12-28-kde-gnome-backend.md, steps 3 and 4).
package portal

import (
	"context"
	"errors"
	"sync"

	"github.com/datlippi/seamwalk/internal/input"
)

// AppID is the name under which the desktop knows seamwalk; it needs the installed seamwalk.desktop.
const AppID = "seamwalk"

// Options for Open.
type Options struct {
	// Address of the D-Bus; "" = the session bus.
	Address string
	// TokenFile keeps the restore tokens (portal.json in the settings folder).
	TokenFile string
	// Log may be nil.
	Log func(format string, args ...any)

	times timing // tests are faster; zero = defaultTiming
}

// Backend implements input.Backend and input.Readier.
type Backend struct {
	w      *worker
	events chan input.Event
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
}

var (
	_ input.Backend = (*Backend)(nil)
	_ input.Readier = (*Backend)(nil)
)

// Open starts the backend and returns at once, also while the desktop still asks the user.
func Open(o Options) *Backend {
	if o.Log == nil {
		o.Log = func(string, ...any) {}
	}
	if o.times == (timing{}) {
		o.times = defaultTiming
	}
	ctx, cancel := context.WithCancel(context.Background())
	b := &Backend{w: newWorker(o), events: make(chan input.Event, 4096), cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(b.done)
		b.w.run(ctx)
	}()
	return b
}

// Ready see input.Readier.
func (b *Backend) Ready() (bool, string) { return b.w.ready() }

// ReadyChanged see input.Readier.
func (b *Backend) ReadyChanged() <-chan struct{} { return b.w.changed }

// errStill is what the parts answer that are still to come.
var errStill = errors.New("the mouse does not move on this desktop yet")

// SetEdges see input.Backend. No edge captures yet.
func (b *Backend) SetEdges(map[input.Side]input.EdgeKind) error { return nil }

// Events see input.Backend. It stays open when a session is lost and closes only on Close.
func (b *Backend) Events() <-chan input.Event { return b.events }

// Ungrab see input.Backend.
func (b *Backend) Ungrab(input.Side, float64) error { return nil }

// Warp see input.Backend.
func (b *Backend) Warp(input.Side, float64) error { return errStill }

// Inject see input.Backend.
func (b *Backend) Inject(input.Event) error { return errStill }

// Close ends both sessions. The consent stays: the next start uses the stored tokens.
func (b *Backend) Close() error {
	b.once.Do(func() {
		b.cancel()
		<-b.done
		close(b.events)
	})
	return nil
}
