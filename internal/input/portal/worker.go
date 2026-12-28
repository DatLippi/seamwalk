package portal

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/input/ei"
	"github.com/godbus/dbus/v5"
)

// timing of the worker.
type timing struct {
	// settle: how long the lock state may lag behind. GNOME closes the sessions 10 to 300 ms before it says that the
	// screen is locked, so why a session ended is judged only after this time. After an unlock it is the pause before
	// the sessions come back (never right beside a monitor change, mutter #5327).
	settle time.Duration
	// restore: a stored permission needs no longer than this; after it the desktop is showing its dialog after all.
	restore time.Duration
	// retry is the pause after a failure; it doubles up to retryMax.
	retry, retryMax time.Duration
	// steady: a connection that held this long clears the count of failures.
	steady time.Duration
	// release: the desktop must end a capture within this time after we released it, or we cut the connection.
	release time.Duration
	// rearm is the pause before the edges are set again after the desktop dropped them; it doubles per refusal.
	rearm time.Duration
	// edge: a visitor waits at most this long for the way back before entering.
	edge time.Duration
	// stall: if the core takes nothing for this long during a visit, the mouse comes back without it.
	stall time.Duration
	// mods: how long the modifiers may lag behind the key that changed them. GNOME sends them over the other
	// connection, a few milliseconds before or after the key.
	mods time.Duration
	// entry: a touch this soon after an entry comes from the entry itself, no hand is that fast.
	entry time.Duration
}

var defaultTiming = timing{settle: time.Second, restore: 3 * time.Second, retry: 5 * time.Second, retryMax: 5 * time.Minute, steady: time.Minute,
	release: time.Second, rearm: 100 * time.Millisecond, edge: time.Second, entry: 100 * time.Millisecond,
	stall: 2 * time.Second, mods: 30 * time.Millisecond}

// maxFails in a row, then we stop: every try may show a dialog, and GNOME leaks a little per try.
const maxFails = 6

// Reasons for Ready, one sentence each.
const (
	whyNew      = "not allowed yet"
	whyStarting = "waiting for the desktop"
	whyLocked   = "the screen is locked"
	whyUnknown  = "the desktop does not say whether the screen is locked"
	whyAsking   = "waiting for the desktop to allow it (look for its dialog)"
	whyNoInput  = "the desktop offers no mouse and keyboard to control right now"
	whyRefused  = "not allowed in the desktop's dialog"
	whySwitched = "switched off in the desktop"
)

type lockState int

const (
	lockUnknown lockState = iota
	unlocked
	locked
)

// trouble is an end we did not ask for: a session is gone or did not come up. Its cause shows only after a while.
type trouble struct {
	at     time.Time
	err    error
	closed bool              // the desktop closed the session (not only the connection)
	paths  []dbus.ObjectPath // sessions that may still stand
}

// worker keeps both sessions. Everything but the published state belongs to the goroutine of run; other goroutines
// hand it functions over post.
type worker struct {
	o       Options
	tokens  *tokenFile
	changed chan struct{}
	out     *outbox
	inj     injector
	grab    *grab

	mu     sync.Mutex
	ok     bool
	why    string
	need   input.Consent
	ask    bool                          // Ask was called and not looked at yet
	kinds  map[input.Side]input.EdgeKind // the wish of the core
	stand  [4]bool                       // the sides whose barrier stands
	give   *place                        // the core wants the mouse back, here
	keymap []byte                        // of the desktop

	post chan func()
	poke chan struct{} // a device came or went: look again

	// over all connections
	off   string // we stay off, and why
	fails int
	said  string // the last error in the log

	// per connection to the bus
	b          *bus
	ctx        context.Context
	wg         sync.WaitGroup
	lock       lockState
	lockGen    int       // counts the lock signals: an older answer to GetActive does not overwrite them
	lockAsked  int       // lockGen+1 while GetActive is under way for it
	lockKnown  bool      // the lock state was known once
	lastLocked time.Time // the last moment it was not surely unlocked
	up         [kinds]*session
	upSince    time.Time
	opening    bool
	dialog     bool // the desktop asks the user for the session being opened
	openSince  time.Time
	openPath   dbus.ObjectPath // the session being opened; under mu
	openEnd    context.CancelCauseFunc
	notBefore  time.Time
	bad        *trouble
	asked      bool // this connection asked for a session
	edges      edges
}

func newWorker(o Options) *worker {
	out := newOutbox()
	w := &worker{o: o, out: out, tokens: openTokens(o.TokenFile, o.Log), changed: make(chan struct{}, 1), why: whyStarting,
		post: make(chan func()), poke: make(chan struct{}, 1)}
	w.grab = newGrab(out, w.look, o.times.mods)
	if !w.tokens.agreed() {
		w.why, w.need = whyNew, input.ConsentNeeded
	}
	return w
}

func (w *worker) ready() (bool, string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ok, w.why
}

// look wakes the worker.
func (w *worker) look() {
	select {
	case w.poke <- struct{}{}:
	default:
	}
}

// publish says whether the mouse can cross. Injecting opens before the core hears it, and once it is shut nothing is
// held or gets through any more.
func (w *worker) publish(why string) {
	var conn *ei.Conn
	if s := w.up[remote]; s != nil {
		conn = s.conn
	}
	w.inj.set(conn, why)
	need := input.ConsentNone
	switch {
	case w.off != "" || !w.tokens.agreed():
		need = input.ConsentNeeded
	case w.opening && w.dialog:
		need = input.ConsentAsking
	}
	w.mu.Lock()
	if w.ask && need == input.ConsentNeeded { // what Ask said holds until step has seen it
		why, need = whyStarting, input.ConsentNone
	}
	changed := w.why != why || w.need != need
	w.ok, w.why, w.need = why == "", why, need
	w.mu.Unlock()
	if changed {
		w.tell()
	}
}

func (w *worker) tell() {
	select {
	case w.changed <- struct{}{}:
	default:
	}
}

// askUser lets the desktop ask, or ask again. The state changes at once, so nobody takes the old "no" for the answer.
func (w *worker) askUser() {
	w.mu.Lock()
	needed := w.need == input.ConsentNeeded
	if needed {
		w.ask, w.why, w.need = true, whyStarting, input.ConsentNone
	}
	w.mu.Unlock()
	if needed {
		w.tell()
		w.look()
	}
}

// takeAsk takes the order of askUser: from here on the user has agreed, and what was refused or given up starts anew.
func (w *worker) takeAsk() {
	w.mu.Lock()
	ask := w.ask
	w.ask = false
	w.mu.Unlock()
	if ask {
		w.tokens.agree(true)
		w.off, w.fails, w.notBefore = "", 0, time.Time{}
	}
}

func (w *worker) askWaits() bool { w.mu.Lock(); defer w.mu.Unlock(); return w.ask }

// run keeps a connection to the bus until ctx ends.
func (w *worker) run(ctx context.Context) {
	pause := w.o.times.retry
	for {
		start := time.Now()
		err := w.life(ctx)
		if ctx.Err() != nil {
			w.publish("seamwalk is ending")
			return
		}
		if time.Since(start) > w.o.times.steady {
			pause = w.o.times.retry
		}
		if err.Error() != w.said {
			w.said = err.Error()
			w.o.Log("mouse sharing: %v", err)
		}
		if w.asked { // the portal went away while we used it
			w.failed(err)
		}
		w.takeAsk()
		switch {
		case w.off != "":
			w.publish(w.off)
		case !w.tokens.agreed():
			w.publish(whyNew)
		default:
			w.publish(fmt.Sprintf("%v – trying again", err))
		}
		for wait, on := time.After(pause), true; on && !w.askWaits(); {
			select {
			case <-ctx.Done():
				on = false
			case <-wait:
				on = false
			case <-w.poke:
			}
		}
		pause = min(2*pause, w.o.times.retryMax)
	}
}

// life is one connection to the bus, from registering to its end.
func (w *worker) life(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	b, err := connect(ctx, w.o.Address, w.o.Log)
	if err != nil {
		w.asked = false
		return err
	}
	w.b, w.ctx = b, ctx
	w.lock, w.lockAsked, w.lockKnown, w.lastLocked, w.notBefore = lockUnknown, 0, false, time.Time{}, time.Time{}
	w.up, w.opening, w.bad, w.asked, w.edges = [kinds]*session{}, false, nil, false, edges{}
	defer func() {
		cancel() // whoever is opening gives up and cleans up
		w.dropAll()
		w.grab.end()
		w.publish(w.reason())
		w.wg.Wait()
		b.close()
	}()
	if b.owner(portalName) == "" {
		return errNoPortal
	}
	w.askLock()
	for {
		var timer <-chan time.Time
		now := time.Now()
		step := w.step(now) // first, so that whoever hears of a visit's end sees the reason too
		hold, err := w.holds(now)
		if err != nil {
			return err // the end of the connection ends the capture
		}
		if d := soonest(hold, step, w.watch(now)); d > 0 {
			timer = time.After(d)
		}
		w.showEdges()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case s, ok := <-b.sig:
			if !ok {
				return errors.New("the connection to the D-Bus is gone")
			}
			if err := w.signal(s); err != nil {
				return err
			}
		case f := <-w.post:
			f()
		case <-w.poke:
		case <-timer:
		}
	}
}

// soonest is the shortest of the waits; 0 = none.
func soonest(ds ...time.Duration) time.Duration {
	r := time.Duration(0)
	for _, d := range ds {
		if d > 0 && (r == 0 || d < r) {
			r = d
		}
	}
	return r
}

// do hands f to the worker and does not wait until it ran; false = this connection is over.
func (w *worker) do(ctx context.Context, f func()) bool {
	select {
	case w.post <- f:
		return true
	case <-ctx.Done():
		return false
	}
}

// step does what the state calls for and publishes it. It returns after which time it wants to look again, 0 = only
// after the next event.
func (w *worker) step(now time.Time) time.Duration {
	w.noteLock(now)
	if w.bad != nil {
		if d := w.bad.at.Add(w.o.times.settle).Sub(now); d > 0 {
			w.publish(w.reason())
			return d
		}
		w.judge(now)
	}
	if !w.opening { // a dialog that is being taken away ends first
		w.takeAsk()
	}
	wait := time.Duration(0)
	if w.opening && !w.dialog {
		wait = w.openSince.Add(w.o.times.restore).Sub(now)
		w.dialog = wait <= 0
	}
	if w.off == "" && w.tokens.agreed() && w.lock == unlocked && !w.opening {
		for k := range kinds {
			if w.up[k] != nil {
				continue
			}
			if wait = w.notBefore.Sub(now); wait <= 0 {
				w.open(k)
			}
			break
		}
	}
	w.publish(w.reason())
	return max(wait, 0)
}

// reason says why the mouse cannot cross; "" = it can.
func (w *worker) reason() string {
	switch {
	case w.off != "":
		return w.off
	case !w.tokens.agreed():
		return whyNew
	case w.lock == locked:
		return whyLocked
	case w.lock == lockUnknown && w.lockAsked != w.lockGen+1:
		return whyUnknown
	case w.opening && w.dialog:
		return whyAsking
	case w.lock == lockUnknown || w.up[remote] == nil || w.up[capture] == nil:
		return whyStarting
	case !w.up[remote].conn.Ready():
		return whyNoInput
	}
	return ""
}

// open opens the session of k beside the worker.
func (w *worker) open(k kind) {
	ctx, end := context.WithCancelCause(w.ctx)
	w.opening, w.openEnd, w.asked, w.dialog = true, end, true, !w.tokens.has(k)
	w.openSince = time.Now()
	stopped := &atomic.Uint32{}
	op := opener{tokens: w.tokens, stopped: stopped,
		made: w.made,
		free: func() error {
			free := make(chan bool, 1)
			if w.do(ctx, func() { free <- w.lock == unlocked && w.bad == nil }) && <-free {
				return nil
			}
			return errHeld
		},
		event: func(e ei.Event) {
			switch e.Kind {
			case ei.Stop:
				stopped.Store(e.Seq)
				w.grab.take(e)
				w.look()
			case ei.Devices:
				w.look()
			case ei.Keymap:
				if k == capture {
					w.mu.Lock()
					w.keymap = e.Keymap
					w.mu.Unlock()
				}
			case ei.Mods:
				if k == remote {
					w.grab.deskMods(e.Mods)
				} else {
					w.grab.take(e)
				}
			default:
				w.grab.take(e)
			}
		},
	}
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		defer end(nil)
		s, err := w.b.open(ctx, k, op)
		if err != nil && context.Cause(ctx) == errClosed {
			err = errRefused // KDE closes the session before it answers "no"; a lock is told apart in judge
		}
		if !w.do(w.ctx, func() { w.opened(k, s, err) }) && s != nil {
			s.conn.Close()
			w.b.end(s.path)
		}
	}()
}

// opened takes the result of open.
func (w *worker) opened(k kind, s *session, err error) {
	w.opening = false
	w.made("")
	if w.off != "" { // switched off in the meantime
		if s != nil {
			s.conn.Close()
			w.b.end(s.path)
		}
		return
	}
	if err != nil {
		w.o.Log("mouse sharing: %s: %v", k, err)
		w.broke(err, false, "")
		return
	}
	w.up[k], w.upSince = s, time.Now()
	if k == capture {
		w.edges = edges{}
		w.grab.reset()
	}
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		err := s.conn.Run()
		w.do(w.ctx, func() { w.ended(k, s, err) })
	}()
}

func (w *worker) made(p dbus.ObjectPath) { w.mu.Lock(); w.openPath = p; w.mu.Unlock() }

// errClosed: the desktop closed the session.
var errClosed = errors.New("the desktop closed the session")

// ended is called when the EI connection of a session is over.
func (w *worker) ended(k kind, s *session, err error) {
	if w.up[k] != s {
		return
	}
	w.up[k] = nil
	w.o.Log("mouse sharing: %s: connection over: %v", k, err)
	if k == capture && w.edges.active != 0 { // never wait with this: the mouse is still held
		w.b.end(s.path)
	}
	w.broke(fmt.Errorf("the desktop ended the connection: %w", err), false, s.path)
}

// broke notes an end we did not ask for; judge looks at it once the lock state had time to follow.
func (w *worker) broke(err error, closed bool, path dbus.ObjectPath) {
	if w.bad == nil {
		w.bad = &trouble{at: time.Now(), err: err}
	}
	if closed || errors.Is(err, errRefused) { // these say more than a broken connection
		w.bad.err, w.bad.closed = err, closed
	}
	if path != "" {
		w.bad.paths = append(w.bad.paths, path)
	}
}

// judge decides what follows from trouble: the screen was locked – come back after the unlock; the user said no or
// switched it off – stay off; anything else – try again, but not forever.
func (w *worker) judge(now time.Time) {
	t := w.bad
	w.bad = nil
	for _, p := range t.paths {
		w.b.end(p)
	}
	switch {
	case w.off != "":
	case errors.Is(t.err, errHeld), w.lock != unlocked || w.lastLocked.After(t.at.Add(-w.o.times.settle)):
		w.after(now, w.o.times.settle)
	case errors.Is(t.err, errRefused):
		w.tokens.agree(false) // do not ask again at the next login
		w.stop(whyRefused)
	case t.closed:
		w.stop(whySwitched)
	case errors.Is(t.err, errNoPortal):
		w.stop(errNoPortal.Error())
	default:
		if !w.upSince.IsZero() && t.at.Sub(w.upSince) > w.o.times.steady {
			w.fails = 0
		}
		w.failed(t.err)
		w.after(now, min(w.o.times.retry<<(w.fails-1), w.o.times.retryMax))
	}
}

// failed counts a failure; after maxFails in a row we stay off.
func (w *worker) failed(err error) {
	if w.fails++; w.fails >= maxFails {
		w.stop(fmt.Sprintf("the desktop does not let seamwalk in: %v", err))
	}
}

// after sets the earliest time for the next session.
func (w *worker) after(now time.Time, d time.Duration) { w.notBefore = now.Add(d) }

// stop stays off until the user asks again or the service restarts, and gives back what still stands.
func (w *worker) stop(why string) {
	w.off = why
	if w.opening {
		w.openEnd(context.Canceled) // takes the dialog away
	}
	w.dropAll()
}

func (w *worker) dropAll() {
	for k, s := range w.up {
		if s != nil {
			w.up[k] = nil
			s.conn.Close() // lets go of held keys first
			w.b.end(s.path)
		}
	}
}

// ---- Signals ----

func (w *worker) signal(s *dbus.Signal) error {
	b := w.b
	switch {
	case s.Name == "org.freedesktop.DBus.NameOwnerChanged" && s.Sender == "org.freedesktop.DBus":
		return w.nameOwner(s)
	case s.Name == requestIf+".Response" && b.from(s, portalName):
		b.answer(s)
	case s.Name == sessionIf+".Closed" && b.from(s, portalName):
		w.closed(s.Path)
	case strings.HasPrefix(s.Name, captureIf+".") && b.from(s, portalName):
		w.captureSignal(strings.TrimPrefix(s.Name, captureIf+"."), s.Body)
	case strings.HasSuffix(s.Name, ".ActiveChanged") && len(s.Body) == 1:
		if name := b.saver(); name != "" && s.Name == name+".ActiveChanged" && b.from(s, name) {
			if on, ok := s.Body[0].(bool); ok {
				w.lockGen++
				w.setLock(on)
			}
		}
	}
	return nil
}

func (w *worker) nameOwner(s *dbus.Signal) error {
	var name, before, owner string
	if dbus.Store(s.Body, &name, &before, &owner) != nil {
		return nil
	}
	w.b.mu.Lock()
	was := w.b.owners[name]
	w.b.owners[name] = owner
	w.b.mu.Unlock()
	switch name {
	case portalName:
		if was != "" && owner != was {
			return errors.New("the desktop portal ended") // a new one needs a new registration
		}
	case gnomeSaver, fdoSaver:
		w.lockGen++
		w.lock = lockUnknown
		w.askLock()
	}
	return nil
}

// closed is called when the desktop closed a session.
func (w *worker) closed(path dbus.ObjectPath) {
	for k, s := range w.up {
		if s != nil && s.path == path {
			w.up[k] = nil
			s.conn.Close()
			w.broke(errClosed, true, "")
			return
		}
	}
	w.mu.Lock()
	opening := w.openPath == path
	w.mu.Unlock()
	switch {
	case opening:
		w.openEnd(errClosed) // open ends with it
	case w.bad != nil && slices.Contains(w.bad.paths, path): // the connection broke first
		w.broke(errClosed, true, "")
	}
}

// ---- Lock state ----

// askLock asks for the lock state beside the worker.
func (w *worker) askLock() {
	name := w.b.saver()
	if name == "" {
		return
	}
	ctx, gen := w.ctx, w.lockGen
	w.lockAsked = gen + 1
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		var on bool
		err := w.b.call(ctx, w.b.c.Object(name, saverPath[name]), name+".GetActive").Store(&on)
		w.do(ctx, func() {
			switch {
			case gen != w.lockGen: // a signal was faster
			case err != nil:
				w.lockAsked = 0
				w.o.Log("mouse sharing: lock state unknown: %v", err)
			default:
				w.setLock(on)
			}
		})
	}()
}

// noteLock notes until when the screen was locked, or may have been: a lock state that is lost again (the shell
// crashed) counts, one that was never known yet does not.
func (w *worker) noteLock(now time.Time) {
	if w.lock == locked || w.lock == lockUnknown && w.lockKnown {
		w.lastLocked = now
	}
}

func (w *worker) setLock(on bool) {
	was := w.lock
	w.noteLock(time.Now())
	w.lock, w.lockKnown = unlocked, true
	if on {
		w.lock = locked
	}
	if was == locked && !on {
		w.after(time.Now(), w.o.times.settle)
	}
}
