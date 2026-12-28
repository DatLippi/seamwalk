// Package portal is the input backend for KDE and GNOME through the desktop portals: InputCapture (capturing) and
// RemoteDesktop (injecting), both over the EI protocol (internal/input/ei).
//
// Both portals ask the user once. The desktop then hands out a restore token that is valid for one start; the next
// one comes with that start (tokens.go). The sessions go away whenever the desktop wants: GNOME closes them when the
// screen locks, both close them when the user switches remote control off. worker.go decides what to do then;
// Ready tells the core whether the mouse can cross right now.
//
// inject.go plays a visitor's input, edges.go watches the edge through which the visitor goes back.
//
// State: a visit can be received. Leaving through an edge comes next
// (docs/plans/2026-12-28-kde-gnome-backend.md, step 4).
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
	b := &Backend{events: make(chan input.Event, 4096), cancel: cancel, done: make(chan struct{})}
	b.w = newWorker(o, func(e input.Event) {
		select {
		case b.events <- e:
		default: // the core is stuck; the desktop must not be
		}
	})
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

// SetEdges see input.Backend. It only notes the wish; the barriers follow a moment later. EdgeGrab has no effect yet.
func (b *Backend) SetEdges(kinds map[input.Side]input.EdgeKind) error {
	b.w.setEdges(kinds)
	return nil
}

// Events see input.Backend. It stays open when a session is lost and closes only on Close.
func (b *Backend) Events() <-chan input.Event { return b.events }

// Ungrab see input.Backend. Nothing is captured yet.
func (b *Backend) Ungrab(input.Side, float64) error { return nil }

// Warp see input.Backend.
func (b *Backend) Warp(side input.Side, frac float64) error {
	if ok, why := b.Ready(); !ok {
		return errors.New(why)
	}
	if err := b.w.waitEdge(side); err != nil {
		return err
	}
	return b.w.inj.warp(side, frac)
}

// Inject see input.Backend.
func (b *Backend) Inject(e input.Event) error { return b.w.inj.inject(e) }

// Close ends both sessions. The consent stays: the next start uses the stored tokens.
func (b *Backend) Close() error {
	b.once.Do(func() {
		b.cancel()
		<-b.done
		close(b.events)
	})
	return nil
}
