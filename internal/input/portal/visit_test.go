package portal

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/input/ei/eistest"
	"github.com/datlippi/seamwalk/internal/input/portal/portaltest"
)

// ready opens a backend and waits until the mouse can cross.
func ready(t *testing.T, opt portaltest.Options) (*portaltest.Desktop, *Backend) {
	t.Helper()
	d := portaltest.Start(t, opt)
	b := open(t, d, tokens(t))
	waitWhy(t, b, "")
	return d, b
}

// played waits until the desktop got n inputs (without start and stop) and returns them in short form.
// An entry has to jump twice to the same point (GNOME's hot corner swallows part of the first one): both together are
// one "jump".
func played(t *testing.T, d *portaltest.Desktop, n int) []string {
	t.Helper()
	var got []string
	const once = "motion_absolute"
	ok := d.EIS(remoteK).Wait(func(v eistest.View) bool {
		got = nil
		for _, i := range v.Inputs {
			if i.What == "start" || i.What == "stop" {
				continue
			}
			at := fmt.Sprintf(" %g %g", math.Round(i.A*100)/100, math.Round(i.B*100)/100)
			if n := len(got); i.What == once && n > 0 && got[n-1] == once+at {
				got[n-1] = "jump" + at
				continue
			}
			got = append(got, i.What+at)
		}
		return len(got) >= n && !strings.HasPrefix(got[len(got)-1], once)
	})
	if v := d.EIS(remoteK).View(); !ok || len(v.Wrong) > 0 {
		t.Fatalf("got %v, want %d inputs; against the protocol: %v", got, n, v.Wrong)
	}
	return got
}

func inject(t *testing.T, b *Backend, es ...input.Event) {
	t.Helper()
	for _, e := range es {
		if err := b.Inject(e); err != nil {
			t.Fatalf("%+v: %v", e, err)
		}
	}
}

func mods(depressed uint32) input.Event {
	return input.Event{Kind: input.Mods, Mods: [4]uint32{depressed}}
}

func press(code uint32) input.Event   { return input.Event{Kind: input.Key, Code: code, State: 1} }
func release(code uint32) input.Event { return input.Event{Kind: input.Key, Code: code} }

func same(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func TestInputArrives(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d, b := ready(t, portaltest.Options{GNOME: gnome})
		if err := b.Warp(input.Left, 0.5); err != nil {
			t.Fatal(err)
		}
		inject(t, b, input.Event{Kind: input.Move, DX: 3, DY: -2.5}, press(30), release(30),
			input.Event{Kind: input.Button, Code: 272, State: 1}, input.Event{Kind: input.Button, Code: 272})
		same(t, played(t, d, 6), "jump 19.2 400", "motion 3 -2.5", "key 30 1", "key 30 0", "button 272 1", "button 272 0")
		if b.Inject(input.Event{Kind: input.Cross}) == nil {
			t.Error("an edge event is no input")
		}
	})
}

func TestScrolling(t *testing.T) {
	t.Parallel()
	d, b := ready(t, portaltest.Options{})
	axis := func(id uint32, v float64) input.Event { return input.Event{Kind: input.Axis, AxisID: id, Value: v} }
	inject(t, b, axis(0, 15), axis(0, -45), axis(1, 15), axis(0, 3.25), axis(1, -7), axis(0, 0))
	same(t, played(t, d, 6), "scroll_discrete 0 120", "scroll_discrete 0 -360", "scroll_discrete 120 0",
		"scroll 0 3.25", "scroll -7 0", "scroll 0 0")
	if b.Inject(axis(0, 15e12)) == nil {
		t.Error("a number out of range must not wrap around")
	}
}

// The pointer enters at the outermost monitor of the side, never outside any monitor.
func TestEntryPoint(t *testing.T) {
	t.Parallel()
	d, b := ready(t, portaltest.Options{Zones: []portaltest.Zone{{W: 1000, H: 800}, {W: 2000, H: 1000, X: 1000}}})
	for _, w := range []struct {
		side input.Side
		frac float64
	}{{input.Left, 0}, {input.Right, 0.5}, {input.Top, 1}, {input.Bottom, 0}, {input.Right, 1}, {input.Left, 7}} {
		if err := b.Warp(w.side, w.frac); err != nil {
			t.Fatalf("%v: %v", w, err)
		}
	}
	same(t, played(t, d, 6), "jump 15 48", "jump 2970 500", "jump 2952 15",
		"jump 1048 985", "jump 2970 952", "jump 15 752")
}

// The desktop computes modifiers from keys. One the visitor arrives with gets its key pressed, once, until let go.
func TestModifiersHeldOnArrival(t *testing.T) {
	t.Parallel()
	d, b := ready(t, portaltest.Options{})
	enter := func() {
		t.Helper()
		if err := b.Warp(input.Left, 0); err != nil {
			t.Fatal(err)
		}
	}
	const at = "jump 19.2 48"
	enter()
	inject(t, b, mods(1|64), mods(1|64), mods(64), press(30), mods(0)) // Shift and Super, Shift let go first
	want := []string{at, "key 42 1", "key 125 1", "key 42 0", "key 30 1", "key 125 0"}
	same(t, played(t, d, len(want)), want...)

	inject(t, b, release(30)) // the visit ends …
	enter()                   // … and the next visitor holds nothing, but presses Ctrl over here
	inject(t, b, mods(0), press(29), mods(4), press(46), release(46), release(29), mods(0))
	want = append(want, "key 30 0", at, "key 29 1", "key 46 1", "key 46 0", "key 29 0")
	same(t, played(t, d, len(want)), want...)

	enter() // CapsLock and NumLock are locked, not held: they stay as they are here
	inject(t, b, input.Event{Kind: input.Mods, Mods: [4]uint32{0, 0, 2 | 16}}, mods(4|8|128))
	want = append(want, at, "key 29 1", "key 56 1", "key 100 1")
	same(t, played(t, d, len(want)), want...)
	enter() // a new visit without an end of the last one: nothing stays down
	got := played(t, d, len(want)+4)
	lifted := slices.Sorted(slices.Values(got[len(want) : len(want)+3])) // in any order
	same(t, append(lifted, got[len(want)+3:]...), "key 100 0", "key 29 0", "key 56 0", at)
	want = got

	inject(t, b, mods(1))
	enter() // the next visitor holds Shift as well
	inject(t, b, mods(1))
	want = append(want, "key 42 1", "key 42 0", at, "key 42 1")
	same(t, played(t, d, len(want)), want...)
	enter() // Control on the CapsLock key: the desktop makes it from that key, no second one
	inject(t, b, press(58), mods(4), release(58), mods(0))
	want = append(want, "key 42 0", at, "key 58 1", "key 58 0")
	same(t, played(t, d, len(want)), want...)
}

// When the access goes, whatever is held is let go at once, and nothing gets through any more: KDE would type it into
// the password field of its lock screen.
func TestNothingHeldOrTypedWhileLocked(t *testing.T) {
	t.Parallel()
	d, b := ready(t, portaltest.Options{})
	inject(t, b, mods(1), press(30), input.Event{Kind: input.Button, Code: 272, State: 1})
	played(t, d, 3)
	d.Lock()
	waitWhy(t, b, "locked")
	got := played(t, d, 6)
	slices.Sort(got[3:])
	same(t, got, "key 42 1", "key 30 1", "button 272 1", "button 272 0", "key 30 0", "key 42 0")
	for _, e := range []input.Event{press(31), {Kind: input.Move, DX: 1}, {Kind: input.Axis, Value: 15}, mods(1),
		{Kind: input.Button, Code: 272, State: 1}} {
		if err := b.Inject(e); err == nil || !strings.Contains(err.Error(), "locked") {
			t.Errorf("%+v while locked: %v", e, err)
		}
	}
	if err := b.Warp(input.Left, 0.5); err == nil {
		t.Error("entry while locked")
	}
	inject(t, b, release(30), mods(0), input.Event{Kind: input.Button, Code: 272}) // the end of the visit is no error
	d.Unlock()
	waitWhy(t, b, "")
	inject(t, b, press(32))
	same(t, played(t, d, 7)[6:], "key 32 1")
}

// watching waits until exactly these sides have a barrier.
func watching(t *testing.T, d *portaltest.Desktop, want ...portaltest.Barrier) {
	t.Helper()
	eventually(t, fmt.Sprintf("barriers %v", want), func() bool { return slices.Equal(d.Barriers(), want) })
}

func next(t *testing.T, b *Backend) input.Event {
	t.Helper()
	select {
	case e := <-b.Events():
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
		panic("")
	}
}

func quiet(t *testing.T, b *Backend) {
	t.Helper()
	select {
	case e := <-b.Events():
		t.Fatalf("event %+v", e)
	case <-time.After(50 * time.Millisecond):
	}
}

func watchAt(s input.Side) map[input.Side]input.EdgeKind {
	return map[input.Side]input.EdgeKind{s: input.EdgeWatch}
}

const (
	leftID  = uint32(input.Left) + 1
	rightID = uint32(input.Right) + 1
)

var leftEdge = portaltest.Barrier{ID: leftID, X1: 0, Y1: 0, X2: 0, Y2: 799}

// The way back: the desktop captures, we release at once and report where.
func TestWayBack(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d, b := ready(t, portaltest.Options{GNOME: gnome})
		b.SetEdges(watchAt(input.Left))
		watching(t, d, leftEdge)
		for i := range 20 {
			if !d.Touch(leftID, -80, 200) { // the place may lie outside the monitor
				t.Fatalf("no capture %d", i)
			}
			if e := next(t, b); e != (input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.25, Watch: true}) {
				t.Fatalf("event %+v", e)
			}
			eventually(t, "released", func() bool { return !d.Capturing() })
		}
		stays(t, "ready", func() bool { ok, _ := b.Ready(); return ok }) // the desktop has let go in time
		if got := d.Released()[0]; got != (portaltest.Release{X: 19.2, Y: 200}) {
			t.Errorf("released to %+v", got)
		}
		b.SetEdges(nil)
		watching(t, d)
		b.SetEdges(watchAt(input.Right)) // the next visitor comes from the other side
		watching(t, d, portaltest.Barrier{ID: rightID, X1: 1280, Y1: 0, X2: 1280, Y2: 799})
	})
}

func TestBarriersOnOuterMonitors(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d, b := ready(t, portaltest.Options{GNOME: gnome, Zones: []portaltest.Zone{{W: 1000, H: 800}, {W: 2000, H: 1000, X: 1000, Y: 100}}})
		b.SetEdges(map[input.Side]input.EdgeKind{input.Left: input.EdgeWatch, input.Right: input.EdgeWatch,
			input.Top: input.EdgeWatch, input.Bottom: input.EdgeWatch})
		watching(t, d, leftEdge, portaltest.Barrier{ID: rightID, X1: 3000, Y1: 100, X2: 3000, Y2: 1099},
			portaltest.Barrier{ID: uint32(input.Top) + 1, X1: 0, Y1: 0, X2: 999, Y2: 0},
			portaltest.Barrier{ID: uint32(input.Bottom) + 1, X1: 1000, Y1: 1100, X2: 2999, Y2: 1100})
		d.Touch(rightID, 3000, 850)
		if e := next(t, b); e.Side != input.Right || e.Frac != 0.75 {
			t.Errorf("event %+v", e)
		}
	})
}

// A touch the core no longer waits for is given back all the same, and nobody hears of it.
func TestLateTouchIsReleasedSilently(t *testing.T) {
	t.Parallel()
	d, b := ready(t, portaltest.Options{})
	b.SetEdges(watchAt(input.Left))
	watching(t, d, leftEdge)
	done := make(chan struct{})
	b.w.do(b.w.ctx, func() { // the worker sees both only afterwards, the touch first
		defer close(done)
		b.SetEdges(nil)
		d.Touch(leftID, 0, 0)
	})
	<-done
	eventually(t, "released", func() bool { return !d.Capturing() && len(d.Barriers()) == 0 })
	quiet(t, b)
}

// KDE would go on capturing on the lock screen and hand us the password.
func TestLockTakesTheEdgesAway(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d, b := ready(t, portaltest.Options{GNOME: gnome})
		b.SetEdges(watchAt(input.Left))
		watching(t, d, leftEdge)
		d.Lock()
		watching(t, d)
		stays(t, "no barrier while locked", func() bool { return len(d.Barriers()) == 0 })
		d.Unlock()
		waitWhy(t, b, "")
		watching(t, d, leftEdge)
	})
}

func TestTouchWhileLockingIsNoWayBack(t *testing.T) {
	t.Parallel()
	d, b := ready(t, portaltest.Options{})
	b.SetEdges(watchAt(input.Left))
	watching(t, d, leftEdge)
	b.w.do(b.w.ctx, func() { // the touch arrives before the barrier is gone
		b.w.setLock(true)
		d.Touch(leftID, 0, 0)
	})
	eventually(t, "released", func() bool { return !d.Capturing() && len(d.Barriers()) == 0 })
	quiet(t, b)
}

func TestEdgesFollowTheMonitors(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d, b := ready(t, portaltest.Options{GNOME: gnome})
		b.SetEdges(watchAt(input.Right))
		watching(t, d, portaltest.Barrier{ID: rightID, X1: 1280, Y1: 0, X2: 1280, Y2: 799})
		for _, w := range []uint32{1000, 1100, 1200, 1900} { // changes come in bursts
			d.SetZones(portaltest.Zone{W: w, H: 600})
		}
		watching(t, d, portaltest.Barrier{ID: rightID, X1: 1900, Y1: 0, X2: 1900, Y2: 599})
		if !d.Touch(rightID, 1900, 300) || next(t, b).Frac != 0.5 {
			t.Error("the way back does not follow")
		}
	})
}

// KDE's own shortcut against captures also drops the barriers.
func TestEdgesComeBackAfterTheBrake(t *testing.T) {
	t.Parallel()
	d, b := ready(t, portaltest.Options{})
	b.SetEdges(watchAt(input.Left))
	watching(t, d, leftEdge)
	for range 20 { // also right while the edges are being set
		d.Brake()
		watching(t, d, leftEdge)
	}
	if ok, why := b.Ready(); !ok {
		t.Error(why)
	}
	done := make(chan struct{})
	b.w.do(b.w.ctx, func() {
		defer close(done)
		e, disabled := &b.w.edges, func() { b.w.captureSignal("Disabled", []any{b.w.up[capture].path, options{}}) }
		e.busy, e.placed, e.stale = true, false, false
		if disabled(); e.stale { // KDE's answer to our own SetPointerBarriers
			t.Error("our own switching off counts as the brake")
		}
		e.placed = true
		if disabled(); !e.stale {
			t.Error("the brake right after the barriers were set is missed")
		}
		e.busy = false
	})
	<-done
	watching(t, d, leftEdge)
}

// If the desktop holds on to the mouse, we cut the connection: then it must let go.
func TestStuckCaptureCutsTheConnection(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d, b := ready(t, portaltest.Options{GNOME: gnome})
		b.SetEdges(watchAt(input.Left))
		watching(t, d, leftEdge)
		apps := len(d.App())
		d.SetStuck(true)
		d.Touch(leftID, 0, 0)
		start := time.Now()
		eventually(t, "the capture is over", func() bool { return !d.Capturing() })
		if took := time.Since(start); took < fast.release/2 {
			t.Errorf("cut after %v", took)
		}
		d.SetStuck(false)
		eventually(t, "a new connection", func() bool { return len(d.App()) > apps })
		waitWhy(t, b, "")
		watching(t, d, leftEdge) // and the wish of the core still holds
	})
}

// If our connection breaks while the desktop captures, the session must end at once, not only when we know why it broke.
func TestBrokenConnectionGivesTheMouseBackAtOnce(t *testing.T) {
	t.Parallel()
	d, b := ready(t, portaltest.Options{Stuck: true})
	b.w.do(b.w.ctx, func() { b.w.o.times.settle, b.w.o.times.release = time.Minute, time.Minute })
	b.SetEdges(watchAt(input.Left))
	watching(t, d, leftEdge)
	d.Touch(leftID, 0, 0)
	next(t, b)
	d.BreakConnection(captureK)
	eventually(t, "the session is over", func() bool { return d.Sessions()[captureK] == 0 })
}

// Without a barrier there is no way back, so the machine must not stay ready.
func TestRefusedEdges(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d, b := ready(t, portaltest.Options{GNOME: gnome, NoBarriers: true})
		b.SetEdges(watchAt(input.Left))
		eventually(t, "not ready", func() bool { ok, _ := b.Ready(); return !ok })
		d.SetNoBarriers(false)
		waitWhy(t, b, "")
		watching(t, d, leftEdge)
		if n := len(d.Dialogs()); n != 2 {
			t.Errorf("%d dialogs", n)
		}
	})
}

func TestOldCaptureHasEdgesToo(t *testing.T) {
	t.Parallel()
	d, b := ready(t, portaltest.Options{OldCapture: true})
	b.SetEdges(watchAt(input.Left))
	watching(t, d, leftEdge)
}

// What a desktop leaves out must not stop us: the mouse still comes back.
func TestTouchWithoutDetails(t *testing.T) {
	t.Parallel()
	d, b := ready(t, portaltest.Options{})
	b.SetEdges(watchAt(input.Left))
	watching(t, d, leftEdge)
	b.w.do(b.w.ctx, func() {
		p := b.w.up[capture].path
		b.w.captureSignal("Activated", []any{p, options{}})
		if b.w.edges.active == 0 {
			t.Error("the capture is not noted")
		}
		b.w.captureSignal("Deactivated", []any{p, options{}})
		b.w.captureSignal("Activated", []any{"nonsense"})
		b.w.captureSignal("Activated", []any{p + "x", options{}})
		if b.w.edges.active != 0 {
			t.Error("a foreign signal counts")
		}
	})
	quiet(t, b)
	if ok, why := b.Ready(); !ok {
		t.Error(why)
	}
	d.Touch(leftID, 0, 400)
	if e := next(t, b); e.Frac != 0.5 {
		t.Errorf("%+v", e)
	}
}

// The visitor enters only once the way back stands, and is refused if it does not come.
func TestEntryWaitsForTheWayBack(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d, b := ready(t, portaltest.Options{GNOME: gnome})
		for i := range 20 {
			side := input.Side(i % 2)
			b.SetEdges(watchAt(side))
			if err := b.Warp(side, 0.5); err != nil {
				t.Fatal(err)
			}
			if bs := d.Barriers(); len(bs) != 1 || bs[0].ID != uint32(side)+1 {
				t.Fatalf("entered at %s with %v", side, bs)
			}
		}
	})
	t.Run("refused", func(t *testing.T) {
		t.Parallel()
		d, b := ready(t, portaltest.Options{NoBarriers: true})
		b.SetEdges(watchAt(input.Left))
		if err := b.Warp(input.Left, 0.5); err == nil {
			t.Error("entered without a way back")
		}
		d.SetNoBarriers(false)
	})
}

// The jump of the entry itself may touch the edge; the visitor stays, at the place of the entry. The capture may have
// swallowed the jump, so it comes again, and only then.
func TestEntryIsNoWayBack(t *testing.T) {
	t.Parallel()
	d, b := ready(t, portaltest.Options{GNOME: true})
	b.w.do(b.w.ctx, func() { b.w.o.times.entry = 300 * time.Millisecond })
	b.SetEdges(watchAt(input.Left))
	if err := b.Warp(input.Left, 0.5); err != nil {
		t.Fatal(err)
	}
	d.Touch(leftID, 0, 100)
	eventually(t, "released", func() bool { return !d.Capturing() })
	quiet(t, b)
	if got := d.Released(); got[0] != (portaltest.Release{X: 19.2, Y: 400}) {
		t.Errorf("released to %+v", got)
	}
	same(t, played(t, d, 2), "jump 19.2 400", "jump 19.2 400")
	time.Sleep(300 * time.Millisecond)
	d.Touch(leftID, 0, 100)
	if e := next(t, b); e.Kind != input.Cross {
		t.Errorf("%+v", e)
	}
	eventually(t, "released", func() bool { return !d.Capturing() })
	quiet(t, b)
	inject(t, b, press(30))
	same(t, played(t, d, 3), "jump 19.2 400", "jump 19.2 400", "key 30 1")
}
