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
// way back of a visitor is a capture that we release at once.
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
	active uint32 // the capture that runs (activation id), 0 = none
	by     time.Time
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

// wanted are the sides that need a barrier now: only the ways back (leaving through an edge comes with step 4), and
// none while locked, because KDE captures on the lock screen too and would take the password.
func (w *worker) wanted() []input.Side {
	var r []input.Side
	if w.off != "" || w.lock != unlocked {
		return nil
	}
	for _, s := range sides {
		if w.edgeKind(s) == input.EdgeWatch {
			r = append(r, s)
		}
	}
	return r
}

// watch brings the barriers in line with the wish. It returns after which time it wants to look again, 0 = only after
// the next event.
func (w *worker) watch(now time.Time) time.Duration {
	s, e := w.up[capture], &w.edges
	if s == nil || e.busy {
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

// activated: the pointer touched a barrier, and the desktop captures now. We give mouse and keyboard back at once and
// report the way back, if the core still waits for one there.
func (w *worker) activated(path dbus.ObjectPath, o options) {
	e := &w.edges
	var id, barrier uint32
	var at point
	read(o, "activation_id", &id)
	read(o, "barrier_id", &barrier)
	placed := read(o, "cursor_position", &at) == nil
	give := options{"activation_id": dbus.MakeVariant(id)}
	side := input.Side(barrier) - 1
	known := barrier >= 1 && int(barrier) <= len(sides)
	frac := 0.5
	if known && placed && e.zones != nil {
		if n := input.OuterScreen(side, e.zones.screens); n >= 0 {
			s := e.zones.screens[n]
			frac = s.Share(side, at.X, at.Y)
			give["cursor_position"] = dbus.MakeVariant(inside(s, side, frac))
		}
	}
	// GNOME also reports the jump of an entry as a touch if the pointer lay on the edge before. That is no way back.
	since, to := w.inj.entry()
	jump := time.Since(since) < w.o.times.entry
	if jump {
		give["cursor_position"] = dbus.MakeVariant(to)
	}
	e.active, e.by = max(id, 1), time.Now().Add(w.o.times.release)
	w.b.o.Go(captureIf+".Release", dbus.FlagNoReplyExpected, nil, path, give)
	if known && !jump && w.lock == unlocked && w.edgeKind(side) == input.EdgeWatch {
		w.emit(input.Event{Kind: input.Cross, Side: side, Frac: frac, Watch: true})
	}
}

// errHolds: only cutting the connection helps now.
var errHolds = errors.New("the desktop did not give mouse and keyboard back in time")

// holds says how long the desktop may still take to end the capture we released; an error if that time is over. The
// proof is the end of the input itself: after our own Release the portal sends no Deactivated.
func (w *worker) holds(now time.Time) (time.Duration, error) {
	s := w.up[capture]
	if s != nil && w.edges.active == s.stopped.Load() {
		w.edges.active = 0
	}
	if w.edges.active == 0 || s == nil {
		return 0, nil
	}
	if d := w.edges.by.Sub(now); d > 0 {
		return d, nil
	}
	return 0, errHolds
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
