package portal

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/datlippi/seamwalk/internal/input"
	"github.com/godbus/dbus/v5"
)

// The desktop watches an edge through a pointer barrier. A barrier always captures; there is no "only watch". So the
// way back of a visitor is a capture that we release at once, and the way out one that we keep until the core wants the
// mouse back (Ungrab) or cannot have it any longer.
//
// Changing barriers follows one order on both desktops: Disable, GetZones, SetPointerBarriers, Enable. GNOME refuses
// barriers on an enabled session. KDE (6.8) does not disable on Disable at all, only SetPointerBarriers does, so an
// empty list is what really switches the edges off there.

// maxArm is how often the desktop may refuse our barriers in a row before the session is given up.
const maxArm = 4

var sides = []input.Side{input.Left, input.Right, input.Top, input.Bottom}

// zones are the monitors as the capture portal names them; set is its number for this state.
type zones struct {
	set     uint32
	screens []input.Screen
}

// edges is what the worker knows about the barriers of the capture session that stands.
type edges struct {
	zones  *zones // nil = ask (KDE sends one more ZonesChanged per GetZones, so we ask only when we must)
	armed  string // the sides with a barrier, see key
	stale  bool   // the desktop dropped the barriers, or may have
	busy   bool   // arm is running
	placed bool   // and the desktop has taken the new barriers: from now on Disabled is news
	moved  bool   // the monitors changed since arm began
	after  time.Time
	fails  int
	active uint32    // the capture that runs (activation id), 0 = none
	by     time.Time // it must be over by then; zero = its input goes to the core
	cut    time.Time // the desktop ended the input itself; if it says nothing more until then, we give the rest back
	from   place     // where it began
	jumped bool      // by the entry of a visitor, whose jump it may have swallowed
	taken  uint64    // how much the core had taken …
	alive  time.Time // … and when that last changed
}

// place is a spot on an edge.
type place struct {
	side input.Side
	frac float64
}

// ungrab notes that the core wants the mouse back. It never waits.
func (w *worker) ungrab(side input.Side, frac float64) {
	w.mu.Lock()
	w.give = &place{side, frac}
	w.mu.Unlock()
	w.look()
}

// setEdges notes the wish of the core. It never waits: the core calls it under its own lock.
func (w *worker) setEdges(kinds map[input.Side]input.EdgeKind) {
	w.mu.Lock()
	w.kinds = map[input.Side]input.EdgeKind{}
	for s, k := range kinds {
		w.kinds[s] = k
	}
	w.mu.Unlock()
	w.look()
}

func (w *worker) edgeKind(s input.Side) input.EdgeKind {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.kinds[s]
}

// showEdges tells the other goroutines which barriers stand.
func (w *worker) showEdges() {
	w.mu.Lock()
	defer w.mu.Unlock()
	e := &w.edges
	for _, s := range sides {
		w.stand[s] = w.up[capture] != nil && !e.busy && !e.stale && slices.Contains(strings.Split(e.armed, ","), s.String())
	}
}

// waitEdge waits until the way back at side stands, if the core wants one. Entering earlier is no good: GNOME does not
// notice a pointer that already lies on a barrier when it is set, and then the visitor cannot get back.
func (w *worker) waitEdge(side input.Side) error {
	for end := time.Now().Add(w.o.times.edge); ; time.Sleep(time.Millisecond) {
		w.mu.Lock()
		ok := w.kinds[side] != input.EdgeWatch || w.stand[side]
		w.mu.Unlock()
		if ok {
			return nil
		}
		if time.Now().After(end) {
			return errors.New("the desktop does not watch the edge yet")
		}
	}
}

// key names a set of sides.
func key(sides []input.Side) string {
	var r []string
	for _, s := range sides {
		r = append(r, s.String())
	}
	return strings.Join(r, ",")
}

// wanted are the sides that need a barrier now: none while locked, because KDE captures on the lock screen too and
// would take the password.
func (w *worker) wanted() []input.Side {
	var r []input.Side
	if w.off != "" || w.lock != unlocked {
		return nil
	}
	for _, s := range sides {
		if w.edgeKind(s) != input.EdgeOff {
			r = append(r, s)
		}
	}
	return r
}

// watch brings the barriers in line with the wish. It returns after which time it wants to look again, 0 = only after
// the next event.
func (w *worker) watch(now time.Time) time.Duration {
	s, e := w.up[capture], &w.edges
	if s == nil || e.busy || e.active != 0 { // new barriers end a capture
		return 0
	}
	want := w.wanted()
	if key(want) == e.armed && (!e.stale || len(want) == 0) {
		return 0
	}
	if d := e.after.Sub(now); d > 0 {
		return d
	}
	e.busy, e.placed, e.stale, e.moved = true, false, false, false
	ctx, z := w.ctx, e.zones
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		err := w.b.arm(ctx, s.path, z, want, func(z *zones) {
			w.do(ctx, func() { // before the first touch can arrive
				if w.up[capture] == s {
					e.placed = true
					if !e.moved {
						e.zones = z
					}
				}
			})
		})
		w.do(ctx, func() {
			if w.up[capture] == s {
				w.armedNow(s, want, err)
			}
		})
	}()
	return 0
}

// armedNow takes the result of arm.
func (w *worker) armedNow(s *session, want []input.Side, err error) {
	e := &w.edges
	e.busy = false
	if err == nil {
		e.armed, e.fails = key(want), 0
		return
	}
	e.zones, e.armed, e.stale = nil, "", true
	if e.fails++; e.fails < maxArm {
		e.after = time.Now().Add(w.o.times.rearm << e.fails)
		return
	}
	// Without the edge there is no way back, so nobody may come in either.
	w.up[capture] = nil
	s.conn.Close()
	w.broke(fmt.Errorf("the desktop does not watch the edge: %w", err), false, s.path)
}

// captureSignal handles what the desktop reports about the capture session.
func (w *worker) captureSignal(name string, body []any) {
	var path dbus.ObjectPath
	var o options
	if dbus.Store(body, &path, &o) != nil || w.up[capture] == nil || w.up[capture].path != path {
		return
	}
	e := &w.edges
	switch name {
	case "Activated":
		w.activated(path, o)
	case "Deactivated":
		e.active = 0
	case "Disabled": // the desktop's brake, or KDE's answer to our own SetPointerBarriers (it comes before the reply)
		e.active = 0
		if !e.busy || e.placed {
			w.rearm()
		}
	case "ZonesChanged": // both desktops have dropped the barriers
		e.zones, e.moved, e.active = nil, true, 0
		w.rearm()
	}
}

// rearm sets the barriers again in a moment; monitor changes come in bursts.
func (w *worker) rearm() {
	w.edges.stale = true
	w.edges.after = time.Now().Add(w.o.times.rearm)
}

// activated: the pointer touched a barrier, and the desktop captures now. At an edge out the input goes to the core
// from here on. Anywhere else we give mouse and keyboard back at once and report the way back, if the core still waits
// for one there.
func (w *worker) activated(path dbus.ObjectPath, o options) {
	e := &w.edges
	var id, barrier uint32
	var at point
	read(o, "activation_id", &id)
	read(o, "barrier_id", &barrier)
	placed := read(o, "cursor_position", &at) == nil
	side := input.Side(barrier) - 1
	known := barrier >= 1 && int(barrier) <= len(sides)
	from := place{side, 0.5}
	if s := w.outer(from); placed && known && s != nil {
		from.frac = s.Share(side, at.X, at.Y)
	}
	// GNOME also reports the jump of an entry as a touch if the pointer lay on the edge before. No hand did that.
	since, to := w.inj.entry()
	jump := time.Since(since) < w.o.times.entry
	kind := input.EdgeOff
	if known && !jump && w.lock == unlocked {
		kind = w.edgeKind(side)
	}
	e.active, e.by, e.cut, e.from, e.jumped = max(id, 1), time.Time{}, time.Time{}, from, jump
	cross := input.Event{Kind: input.Cross, Side: side, Frac: from.frac}
	if kind == input.EdgeGrab && w.reason() == "" && w.grab.begin(id, cross) {
		e.alive = time.Now()
		return
	}
	switch {
	case jump:
		w.letGo(path, id, &to)
	case known:
		w.letGo(path, id, w.back(from))
	default:
		w.letGo(path, id, nil)
	}
	if kind == input.EdgeWatch {
		cross.Watch = true
		w.out.put(cross)
	}
}

// outer is the monitor of an edge; nil = unknown.
func (w *worker) outer(p place) *input.Screen {
	if z := w.edges.zones; z != nil {
		if n := input.OuterScreen(p.side, z.screens); n >= 0 {
			return &z.screens[n]
		}
	}
	return nil
}

// back is where the pointer returns to; nil = unknown.
func (w *worker) back(p place) *point {
	s := w.outer(p)
	if s == nil {
		return nil
	}
	at := inside(*s, p.side, p.frac)
	return &at
}

// letGo gives mouse and keyboard back, with the pointer at a place. From here on the clock of holds runs.
func (w *worker) letGo(path dbus.ObjectPath, id uint32, at *point) {
	w.edges.by = time.Now().Add(w.o.times.release)
	w.grab.end()
	o := options{"activation_id": dbus.MakeVariant(id)}
	if at != nil {
		o["cursor_position"] = dbus.MakeVariant(*at)
	}
	w.b.o.Go(captureIf+".Release", dbus.FlagNoReplyExpected, nil, path, o)
}

// errHolds: only cutting the connection helps now.
var errHolds = errors.New("the desktop did not give mouse and keyboard back in time")

// holds looks after the capture that runs. It ends a visit when the core wants that, or when it must not go on: the
// screen is locked, a session is gone, the core is stuck, or the user dragged something over the edge, which only this
// desktop can drop. It says after which time to look again, or returns an error if the desktop did not end a capture we
// gave back. The proof of that is the end of the input itself: after our own Release the portal sends no Deactivated.
func (w *worker) holds(now time.Time) (time.Duration, error) {
	s, e := w.up[capture], &w.edges
	w.mu.Lock()
	give := w.give
	w.give = nil
	w.mu.Unlock()
	if s != nil && e.active != 0 && e.active == s.stopped.Load() {
		if e.by.IsZero() { // not our doing, so the portal says Deactivated in a moment
			if e.cut.IsZero() {
				e.cut = now.Add(w.o.times.rearm)
			}
			if d := e.cut.Sub(now); d > 0 {
				return d, nil
			}
			// It does not: only one device went away, and the desktop still holds the others for us.
			w.letGo(s.path, e.active, w.back(e.from))
		}
		e.active = 0
		if e.jumped { // the place we gave with the release is again a single jump
			w.inj.landAgain()
		}
	}
	if e.active == 0 || s == nil {
		w.grab.end()
		w.inj.drop(w.grab.dropped())
		return 0, nil
	}
	if e.by.IsZero() {
		switch {
		case give != nil:
			w.letGo(s.path, e.active, w.back(*give))
		case w.reason() != "" || w.grab.broken() || w.stuck(now):
			w.letGo(s.path, e.active, w.back(e.from))
		default:
			return w.o.times.stall / 4, nil
		}
	}
	if d := e.by.Sub(now); d > 0 {
		return d, nil
	}
	return 0, errHolds
}

// stuck says whether the core has left its events lying for too long.
func (w *worker) stuck(now time.Time) bool {
	e := &w.edges
	taken, waiting := w.out.taken()
	if !waiting || taken != e.taken {
		e.taken, e.alive = taken, now
	}
	return now.Sub(e.alive) > w.o.times.stall
}

// read stores an option; godbus panics on one that is missing.
func read(o options, name string, to any) error {
	v, ok := o[name]
	if !ok {
		return fmt.Errorf("%s is missing", name)
	}
	return v.Store(to)
}

// arm puts barriers on the outermost monitor of each side, and none at all for no sides. It calls placed once the
// desktop has taken them, before they are enabled.
func (b *bus) arm(ctx context.Context, path dbus.ObjectPath, z *zones, want []input.Side, placed func(*zones)) error {
	b.call(ctx, b.o, captureIf+".Disable", path, options{}) // an error only says that it was not enabled
	if z == nil {
		var err error
		if z, err = b.zones(ctx, path); err != nil {
			return err
		}
	}
	barriers := []options{}
	for _, s := range want {
		n := input.OuterScreen(s, z.screens)
		if n < 0 {
			return errors.New("no monitor")
		}
		barriers = append(barriers, options{"barrier_id": dbus.MakeVariant(uint32(s) + 1),
			"position": dbus.MakeVariant(line(s, z.screens[n]))})
	}
	o := options{}
	r, err := b.request(ctx, false, captureIf+".SetPointerBarriers", o, path, o, barriers, z.set)
	if err != nil {
		return err
	}
	var failed []uint32
	if read(r, "failed_barriers", &failed) == nil && len(failed) > 0 {
		return fmt.Errorf("SetPointerBarriers: %d of %d refused", len(failed), len(barriers))
	}
	placed(z)
	if len(barriers) == 0 {
		return nil
	}
	if err := b.call(ctx, b.o, captureIf+".Enable", path, options{}).Err; err != nil {
		return fmt.Errorf("Enable: %w", err)
	}
	return nil
}

type rect struct{ X1, Y1, X2, Y2 int32 }

// line is the barrier along an edge: right and bottom lie just past the last pixel, the ends are inclusive.
func line(side input.Side, s input.Screen) rect {
	r := rect{s.X, s.Y, s.X + s.W - 1, s.Y + s.H - 1}
	switch side {
	case input.Left:
		r.X2 = r.X1
	case input.Right:
		r.X1, r.X2 = s.X+s.W, s.X+s.W
	case input.Top:
		r.Y2 = r.Y1
	default:
		r.Y1, r.Y2 = s.Y+s.H, s.Y+s.H
	}
	return r
}

func (b *bus) zones(ctx context.Context, path dbus.ObjectPath) (*zones, error) {
	o := options{}
	r, err := b.request(ctx, false, captureIf+".GetZones", o, path, o)
	if err != nil {
		return nil, err
	}
	z := &zones{}
	var list []struct {
		W, H uint32
		X, Y int32
	}
	if err := errors.Join(read(r, "zone_set", &z.set), read(r, "zones", &list)); err != nil {
		return nil, fmt.Errorf("GetZones: %w", err)
	}
	for _, m := range list {
		if m.W < math.MaxInt16 && m.H < math.MaxInt16 {
			z.screens = append(z.screens, input.Screen{X: m.X, Y: m.Y, W: int32(m.W), H: int32(m.H)})
		}
	}
	return z, nil
}
