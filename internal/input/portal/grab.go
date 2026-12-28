package portal

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/input/ei"
)

// maxEarly is how much input may arrive before the D-Bus signal of its capture.
const maxEarly = 1024

// modifier are the keys (evdev) that usually change the modifiers. A keyboard layout may use others; then the next key
// just does not wait for them.
var modifier = map[uint32]bool{29: true, 42: true, 54: true, 56: true, 58: true, 69: true, 97: true, 100: true,
	125: true, 126: true}

// outbox is the way to the core. It never waits: if the core is stuck, the desktop must not be.
type outbox struct {
	ch   chan input.Event
	sent atomic.Uint64
}

// spare places are only for Lost, which must always get through.
const spare = 64

func newOutbox() *outbox { return &outbox{ch: make(chan input.Event, 4096)} }

// put says whether the event found a place.
func (o *outbox) put(e input.Event) bool {
	if e.Kind != input.Lost && len(o.ch) >= cap(o.ch)-spare {
		return false
	}
	o.sent.Add(1)
	select {
	case o.ch <- e:
		return true
	default:
		o.sent.Add(^uint64(0))
		return false
	}
}

// taken counts the events the core has taken; waiting says whether some still lie there.
func (o *outbox) taken() (n uint64, waiting bool) {
	left := len(o.ch)
	return o.sent.Load() - uint64(left), left > 0
}

// grab passes the input of a visit from this machine on to the core: from the touch of the edge until the capture is
// over, whoever ends it. Each capture that began ends with exactly one Lost, so that the core never believes in one
// that is gone; after its own Ungrab it does not care.
//
// The modifiers: KDE reports them with the captured keys. GNOME reports them only over the remote control connection,
// which hears them all the time. That also gives the state at the start on both.
type grab struct {
	out  *outbox
	wake func()        // the worker, see broken
	slow time.Duration // see timing.mods

	mu      sync.Mutex
	id      uint32 // the capture whose input goes to the core, 0 = none
	over    uint32 // the last capture that ended: its late input counts for nothing
	early   []ei.Event
	earlyOf uint32
	down    map[uint32]bool
	lag     bool // the core did not take something

	// drag: buttons let go over there that went down over here before. This desktop has not seen that, and to it the
	// drag goes on.
	drag []uint32

	desk [4]uint32 // modifiers from the remote control connection
	sent [4]uint32 // the ones the core knows
	own  bool      // the capture reports them itself
	owed int       // keys that change modifiers, minus the changes reported
	at   time.Time // of the last such key or change
	came chan struct{}
}

func newGrab(out *outbox, wake func(), slow time.Duration) *grab {
	return &grab{out: out, wake: wake, slow: slow, down: map[uint32]bool{}, came: make(chan struct{}, 1)}
}

// reset is for a new capture session, whose numbers start again.
func (g *grab) reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.over, g.early, g.earlyOf, g.own = 0, nil, 0, false
}

func (g *grab) put(e input.Event) {
	if !g.out.put(e) && !g.lag {
		g.lag = true
		g.wake()
	}
}

// begin reports the touch and lets the input of capture id through; false = that capture is over already, or the core
// does not listen.
func (g *grab) begin(id uint32, cross input.Event) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if id == 0 || id == g.over || !g.out.put(cross) {
		return false
	}
	g.id, g.lag, g.owed = id, false, 0
	clear(g.down)
	g.drag = nil
	g.sent = g.desk
	g.put(input.Event{Kind: input.Mods, Mods: g.sent})
	early := g.early
	g.early = nil
	if g.earlyOf == id {
		for _, e := range early {
			g.pass(e)
		}
	}
	return true
}

// end stops passing input on, if there is any.
func (g *grab) end() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.finish()
}

func (g *grab) finish() {
	if g.id != 0 {
		g.over, g.id = g.id, 0
		g.out.put(input.Event{Kind: input.Lost})
	}
}

// broken says why the visit should not go on: the core missed something, or a drag ended over there.
func (g *grab) broken() bool { g.mu.Lock(); defer g.mu.Unlock(); return g.lag || len(g.drag) > 0 }

// dropped returns the buttons of drags that ended over there, once.
func (g *grab) dropped() []uint32 {
	g.mu.Lock()
	defer g.mu.Unlock()
	d := g.drag
	g.drag = nil
	return d
}

// take gets the events of the capture connection, one after the other.
func (g *grab) take(e ei.Event) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case e.Kind == ei.Start:
	case e.Kind == ei.Stop:
		if g.id == e.Seq {
			g.finish()
		}
		g.over = e.Seq
	case e.Seq == g.over:
	case e.Seq == g.id:
		if e.Kind == ei.Key && e.Down && !modifier[e.Code] && !g.down[e.Code] {
			if g.await(); e.Seq != g.id {
				return
			}
		}
		g.pass(e)
	default:
		if e.Seq != g.earlyOf {
			g.early, g.earlyOf = nil, e.Seq
		}
		if len(g.early) < maxEarly {
			g.early = append(g.early, e)
		}
	}
}

// pass translates an input for the core; needs mu.
func (g *grab) pass(e ei.Event) {
	switch e.Kind {
	case ei.Move:
		g.put(input.Event{Kind: input.Move, DX: e.X, DY: e.Y})
	case ei.Key, ei.Button:
		if e.Down && g.down[e.Code] {
			return // key repeat; the other machine repeats itself
		}
		if e.Kind == ei.Key && modifier[e.Code] {
			g.owe(1)
		}
		if !e.Down && !g.down[e.Code] {
			if e.Kind == ei.Button {
				g.drag = append(g.drag, e.Code)
				g.wake()
			}
			return // pressed before the capture, so the other machine knows nothing of it
		}
		g.down[e.Code] = e.Down
		r := input.Event{Kind: input.Key, Code: e.Code}
		if e.Kind == ei.Button {
			r.Kind = input.Button
		}
		if e.Down {
			r.State = 1
		}
		g.put(r)
	case ei.Scroll:
		g.scroll(e.X, e.Y)
	case ei.ScrollSteps:
		g.scroll(e.X*notch/notchSteps, e.Y*notch/notchSteps)
	case ei.Mods:
		g.own = true
		g.mods(e.Mods)
	}
}

func (g *grab) scroll(x, y float64) {
	if y != 0 {
		g.put(input.Event{Kind: input.Axis, AxisID: 0, Value: y})
	}
	if x != 0 {
		g.put(input.Event{Kind: input.Axis, AxisID: 1, Value: x})
	}
}

func (g *grab) mods(m [4]uint32) {
	if m != g.sent {
		g.sent = m
		g.put(input.Event{Kind: input.Mods, Mods: m})
	}
}

// deskMods gets the modifiers from the remote control connection, which reports them at any time.
func (g *grab) deskMods(m [4]uint32) {
	g.mu.Lock()
	defer g.mu.Unlock()
	same := m == g.desk
	g.desk = m
	if g.id == 0 || g.own || same {
		return
	}
	g.owe(-1)
	g.mods(m)
	select {
	case g.came <- struct{}{}:
	default:
	}
}

// owe counts a key that changes the modifiers (1) or such a change (-1), in whichever order they come.
func (g *grab) owe(n int) {
	if time.Since(g.at) > g.slow {
		g.owed = 0
	}
	g.owed += n
	g.at = time.Now()
}

// await waits until the modifiers have caught up with the keys before; needs mu, which it lets go of meanwhile.
// Without it a keyboard that types Shift and a letter in the same moment would lose the Shift now and then.
func (g *grab) await() {
	for !g.own && g.owed > 0 {
		left := g.slow - time.Since(g.at)
		if left <= 0 {
			return
		}
		g.mu.Unlock()
		select {
		case <-g.came:
		case <-time.After(left):
		}
		g.mu.Lock()
	}
}
