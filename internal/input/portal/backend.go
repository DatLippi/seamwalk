// Package portal is the input backend for KDE and GNOME through the desktop portals: InputCapture (capturing) and
// RemoteDesktop (injecting), both over the EI protocol (internal/input/ei).
//
// Both portals ask the user once, and only after Ask: seamwalk explains the dialogs first. The desktop then hands out a restore token that is valid for one start; the next
// one comes with that start (tokens.go). The sessions go away whenever the desktop wants: GNOME closes them when the
// screen locks, both close them when the user switches remote control off. worker.go decides what to do then;
// Ready tells the core whether the mouse can cross right now.
//
// inject.go plays a visitor's input, edges.go watches the edges (the way out and a visitor's way back), grab.go passes
// on what the desktop captures while this machine's mouse is on a visit.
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

// Backend implements input.Backend, input.Asker and input.KeymapSource. It takes no foreign keymap: both desktops
// play a visitor's keys with their own one.
type Backend struct {
	w      *worker
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
}

var (
	_ input.Backend      = (*Backend)(nil)
	_ input.Asker        = (*Backend)(nil)
	_ input.KeymapSource = (*Backend)(nil)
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
	b := &Backend{w: newWorker(o), cancel: cancel, done: make(chan struct{})}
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

// Consent see input.Asker.
func (b *Backend) Consent() input.Consent { b.w.mu.Lock(); defer b.w.mu.Unlock(); return b.w.need }

// Ask see input.Asker. The agreement is stored, so later starts of the service do not wait for it again; a "no" in the
// desktop's dialog takes it back.
func (b *Backend) Ask() { b.w.askUser() }

// SetEdges see input.Backend. It only notes the wish; the barriers follow a moment later,
// during a visit only after it.
func (b *Backend) SetEdges(kinds map[input.Side]input.EdgeKind) error {
	b.w.setEdges(kinds)
	return nil
}

// Events see input.Backend. It stays open when a session is lost and closes only on Close.
func (b *Backend) Events() <-chan input.Event { return b.w.out.ch }

// Ungrab see input.Backend. It does not wait: the desktop gives the mouse back a moment later, or loses the connection.
func (b *Backend) Ungrab(side input.Side, frac float64) error {
	b.w.ungrab(side, frac)
	return nil
}

// Keymap see input.KeymapSource.
func (b *Backend) Keymap() []byte { b.w.mu.Lock(); defer b.w.mu.Unlock(); return b.w.keymap }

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
		close(b.w.out.ch)
	})
	return nil
}
