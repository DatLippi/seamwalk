package portal

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/input/ei/eistest"
	"github.com/datlippi/seamwalk/internal/input/ei/frame"
	"github.com/datlippi/seamwalk/internal/input/portal/portaltest"
)

var rightEdge = portaltest.Barrier{ID: rightID, X1: 1280, Y1: 0, X2: 1280, Y2: 799}

func grabAt(s input.Side) map[input.Side]input.EdgeKind {
	return map[input.Side]input.EdgeKind{s: input.EdgeGrab}
}

// leaving opens a backend whose right edge leads to a neighbor.
func leaving(t *testing.T, opt portaltest.Options) (*portaltest.Desktop, *Backend) {
	t.Helper()
	d, b := ready(t, opt)
	b.SetEdges(grabAt(input.Right))
	watching(t, d, rightEdge)
	return d, b
}

var out = input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.25}

// leave crosses the right edge and takes the first two events.
func leave(t *testing.T, d *portaltest.Desktop, b *Backend) {
	t.Helper()
	touch(t, d)
	expect(t, b, out, mods(0))
}

// touch hits the right edge as soon as it stands; after a visit it may be set once more.
func touch(t *testing.T, d *portaltest.Desktop) {
	t.Helper()
	eventually(t, "a capture", func() bool { return d.Touch(rightID, 1280, 200) })
}

func expect(t *testing.T, b *Backend, want ...input.Event) {
	t.Helper()
	for i, w := range want {
		if e := next(t, b); e != w {
			t.Fatalf("event %d: %+v, want %+v", i, e, w)
		}
	}
}

// hand is what the user does on the captured devices.
type hand struct{ s *eistest.Server }

func (h hand) key(code uint32, down uint32) {
	h.s.Event("keyboard", "ei_keyboard", 2, eistest.Code(code, down))
}
func (h hand) button(code uint32, down uint32) {
	h.s.Event("pointer", "ei_button", 1, eistest.Code(code, down))
}
func (h hand) move(x, y float32)   { h.s.Event("pointer", "ei_pointer", 1, eistest.Two(x, y)) }
func (h hand) scroll(x, y float32) { h.s.Event("pointer", "ei_scroll", 1, eistest.Two(x, y)) }
func (h hand) wheel(x, y int32) {
	h.s.Event("pointer", "ei_scroll", 2, func(w *frame.Writer) { w.Uint(uint32(x)).Uint(uint32(y)) })
}

func handOf(d *portaltest.Desktop) hand { return hand{d.EIS(captureK)} }

func move(x, y float64) input.Event { return input.Event{Kind: input.Move, DX: x, DY: y} }

var lost = input.Event{Kind: input.Lost}

func freed(t *testing.T, d *portaltest.Desktop) {
	t.Helper()
	eventually(t, "released", func() bool { return !d.Capturing() })
}

func TestVisitFromHere(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d, b := leaving(t, portaltest.Options{GNOME: gnome})
		h := handOf(d)
		for i := range 10 {
			leave(t, d, b)
			h.move(3, -2)
			h.key(30, 1)
			h.key(30, 1) // GNOME repeats a held key
			h.key(30, 0)
			h.key(48, 0) // held since before the capture
			h.button(272, 1)
			h.button(272, 0)
			h.wheel(0, 120)
			h.wheel(-240, 0)
			h.scroll(1.5, -4)
			expect(t, b, move(3, -2), press(30), release(30), input.Event{Kind: input.Button, Code: 272, State: 1},
				input.Event{Kind: input.Button, Code: 272}, input.Event{Kind: input.Axis, Value: 15},
				input.Event{Kind: input.Axis, AxisID: 1, Value: -30}, input.Event{Kind: input.Axis, Value: -4},
				input.Event{Kind: input.Axis, AxisID: 1, Value: 1.5})
			if i == 0 {
				time.Sleep(fast.release + fast.stall) // no clock runs during a visit
			}
			if !d.Capturing() {
				t.Fatal("the visit ended by itself")
			}
			h.key(31, 1) // still held when the visit ends; must not count as held in the next one
			expect(t, b, press(31))
			b.Ungrab(input.Right, 0.5)
			expect(t, b, lost)
			freed(t, d)
			if got := d.Released(); len(got) != i+1 || got[i] != (portaltest.Release{X: 1260.8, Y: 400}) {
				t.Fatalf("released to %+v", got)
			}
			watching(t, d, rightEdge)
		}
		quiet(t, b)
		if ok, why := b.Ready(); !ok {
			t.Error(why)
		}
	})
}

// A drag does not cross: over there nobody knows of it, and this desktop never sees the button go up. So letting go
// brings the mouse back, and the drag ends where it left.
func TestDragEndsAtTheEdge(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d, b := leaving(t, portaltest.Options{GNOME: gnome})
		h := handOf(d)
		leave(t, d, b)
		h.move(1, 1)
		h.button(273, 1) // over there as usual
		h.button(273, 0)
		expect(t, b, move(1, 1), input.Event{Kind: input.Button, Code: 273, State: 1}, input.Event{Kind: input.Button, Code: 273})
		h.button(272, 0)
		expect(t, b, lost)
		freed(t, d)
		same(t, played(t, d, 2), "button 272 1", "button 272 0")
		if got := d.Released()[0]; got != (portaltest.Release{X: 1260.8, Y: 200}) {
			t.Errorf("released to %+v", got)
		}
		watching(t, d, rightEdge)
		leave(t, d, b) // the next visit is a normal one
		b.Ungrab(input.Right, 0.5)
		expect(t, b, lost)
		freed(t, d)
		stays(t, "nothing more is clicked", func() bool { return len(played(t, d, 2)) == 2 })
	})
}

// The input may be faster than the signal that says what was touched. It must neither get lost nor come first.
func TestInputBeforeTheSignal(t *testing.T) {
	t.Parallel()
	d, b := leaving(t, portaltest.Options{})
	h := handOf(d)
	early := func(n int) {
		t.Helper()
		eventually(t, "early input", func() bool { b.w.grab.mu.Lock(); defer b.w.grab.mu.Unlock(); return len(b.w.grab.early) == n })
	}
	b.w.do(b.w.ctx, func() { // the worker hears of the touch only afterwards
		d.Touch(rightID, 1280, 200)
		d.EIS(captureK).Mods(1, 0, 0, 0)
		h.move(1, 1)
		h.key(30, 1)
		early(3)
	})
	expect(t, b, out, mods(0), mods(1), move(1, 1), press(30))
	b.Ungrab(input.Right, 0.5)
	expect(t, b, lost)
	freed(t, d)

	watching(t, d, rightEdge)
	b.w.do(b.w.ctx, func() { // and it may be over before we hear that it began
		d.Touch(rightID, 1280, 200)
		h.move(1, 1)
		early(1)
		d.Brake()
		eventually(t, "the end", func() bool { return b.w.up[capture].stopped.Load() == 2 })
	})
	quiet(t, b)
	watching(t, d, rightEdge)
	leave(t, d, b)
}

// GNOME reports modifiers only over the remote control connection, a moment before or after the key.
func TestModifiersFromTheDesktop(t *testing.T) {
	t.Parallel()
	d, b := leaving(t, portaltest.Options{GNOME: true})
	slow := func(d time.Duration) { b.w.grab.mu.Lock(); b.w.grab.slow = d; b.w.grab.mu.Unlock() }
	slow(5 * time.Second)
	owed := func() { // the two connections are independent: the key must be through before its modifiers
		t.Helper()
		eventually(t, "a key that waits for modifiers", func() bool { b.w.grab.mu.Lock(); defer b.w.grab.mu.Unlock(); return b.w.grab.owed > 0 })
	}
	h, desk := handOf(d), d.EIS(remoteK)
	desk.Mods(1, 2, 0, 1) // Shift held, CapsLock on, second layout
	eventually(t, "known", func() bool { b.w.grab.mu.Lock(); defer b.w.grab.mu.Unlock(); return b.w.grab.desk[0] == 1 })
	touch(t, d)
	expect(t, b, out, input.Event{Kind: input.Mods, Mods: [4]uint32{1, 0, 2, 1}})
	h.key(42, 0) // held since before, so only the modifiers change
	h.key(30, 1)
	owed()
	desk.Mods(0, 2, 0, 1)
	desk.Mods(0, 2, 0, 1) // nothing new
	expect(t, b, input.Event{Kind: input.Mods, Mods: [4]uint32{0, 0, 2, 1}}, press(30))
	h.key(100, 1)
	h.key(16, 1)
	h.key(16, 0)
	h.key(100, 0)
	h.key(18, 1)
	owed()
	desk.Mods(128, 0, 0, 0)
	expect(t, b, press(100), mods(128), press(16), release(16), release(100))
	desk.Mods(0, 0, 0, 0)
	expect(t, b, mods(0), press(18))
	desk.Mods(1, 0, 0, 0) // now the modifiers are first
	expect(t, b, mods(1))
	h.key(42, 1)
	h.key(20, 1)
	start := time.Now()
	expect(t, b, press(42), press(20))
	if took := time.Since(start); took > 4*time.Second {
		t.Errorf("waited %v although the modifiers were there", took)
	}
	slow(fast.mods)
	h.key(54, 1) // changes nothing, for example because the other Shift is held
	h.key(19, 1)
	expect(t, b, press(54), press(19)) // the next key waits only a moment
	b.Ungrab(input.Right, 0.5)
	expect(t, b, lost)
	desk.Mods(4, 0, 0, 0)
	quiet(t, b) // over here nobody asks
}

// KDE reports them with the captured keys; what the other connection says then comes late and out of order.
func TestModifiersWithTheKeys(t *testing.T) {
	t.Parallel()
	d, b := leaving(t, portaltest.Options{})
	h, desk := handOf(d), d.EIS(remoteK)
	leave(t, d, b)
	h.key(42, 1)
	d.EIS(captureK).Mods(1, 0, 0, 0)
	h.key(30, 1)
	expect(t, b, press(42), mods(1), press(30))
	h.key(42, 0)
	d.EIS(captureK).Mods(0, 0, 0, 0)
	expect(t, b, release(42), mods(0))
	desk.Mods(1, 0, 0, 0)
	desk.Mods(0, 0, 0, 0)
	quiet(t, b)
	desk.Mods(4, 0, 0, 0) // Ctrl held at the next departure
	b.Ungrab(input.Right, 0.5)
	expect(t, b, lost)
	watching(t, d, rightEdge)
	eventually(t, "known", func() bool { b.w.grab.mu.Lock(); defer b.w.grab.mu.Unlock(); return b.w.grab.desk[0] == 4 })
	freed(t, d)
	touch(t, d)
	expect(t, b, out, mods(4))
}

// However a capture ends, the core hears it once, nothing follows, and the edge works again.
func TestTheDesktopEndsTheVisit(t *testing.T) {
	ends := map[string]func(d *portaltest.Desktop){
		"brake":              func(d *portaltest.Desktop) { d.Brake() },
		"monitors":           func(d *portaltest.Desktop) { d.SetZones(portaltest.Zone{W: 1280, H: 800}) },
		"device":             func(d *portaltest.Desktop) { d.EIS(captureK).Pause("keyboard"); d.EIS(captureK).Resume("keyboard") },
		"capture connection": func(d *portaltest.Desktop) { d.BreakConnection(captureK) },
		"remote connection":  func(d *portaltest.Desktop) { d.BreakConnection(remoteK) },
		"portal":             func(d *portaltest.Desktop) { d.StopPortal(); d.StartPortal() },
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			both(t, func(t *testing.T, gnome bool) {
				d, b := leaving(t, portaltest.Options{GNOME: gnome})
				leave(t, d, b)
				end(d)
				expect(t, b, lost)
				freed(t, d)
				b.Ungrab(input.Right, 0.5) // the core answers Lost with it; there is nothing to give back any more
				waitWhy(t, b, "")
				watching(t, d, rightEdge)
				quiet(t, b)
				leave(t, d, b)
				stays(t, "the next visit goes on", d.Capturing)
			})
		})
	}
}

// Nothing typed on the lock screen may reach the neighbor. KDE keeps capturing there, so we must end it.
func TestLockEndsTheVisit(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d, b := leaving(t, portaltest.Options{GNOME: gnome})
		h := handOf(d)
		leave(t, d, b)
		if !gnome { // even if the desktop never lets go
			d.SetStuck(true)
			b.w.do(b.w.ctx, func() { b.w.o.times.release = time.Minute })
		}
		d.Lock()
		expect(t, b, lost)
		if !gnome {
			h.key(30, 1)
			h.move(1, 1)
		}
		quiet(t, b)
		if !gnome {
			b.w.do(b.w.ctx, func() { b.w.o.times.release = fast.release })
			d.SetStuck(false)
			d.Brake()
		}
		freed(t, d)
		stays(t, "no edge", func() bool { return len(d.Barriers()) == 0 })
		d.Unlock()
		waitWhy(t, b, "")
		watching(t, d, rightEdge)
		leave(t, d, b)
	})
}

func TestNoDepartureWhileNotReady(t *testing.T) {
	t.Parallel()
	d, b := leaving(t, portaltest.Options{})
	b.w.do(b.w.ctx, func() {
		b.w.setLock(true)
		d.Touch(rightID, 1280, 200)
	})
	freed(t, d)
	quiet(t, b)
	watching(t, d)
	b.w.do(b.w.ctx, func() { b.w.setLock(false) })
	waitWhy(t, b, "")
	watching(t, d, rightEdge)
	d.EIS(remoteK).Pause("keyboard") // nobody could come in, so nobody leaves either
	waitWhy(t, b, "offers no mouse")
	n := len(d.Released())
	touch(t, d)
	freed(t, d)
	quiet(t, b)
	if got := d.Released(); len(got) != n+1 || got[n] != (portaltest.Release{X: 1260.8, Y: 200}) {
		t.Errorf("released %+v", got)
	}
}

// If the core takes nothing any more, for example because the service hangs, the mouse comes back by itself.
func TestStuckCoreGivesTheMouseBack(t *testing.T) {
	t.Parallel()
	d, b := leaving(t, portaltest.Options{})
	h := handOf(d)
	start := time.Now()
	touch(t, d)
	freed(t, d)
	if took := time.Since(start); took < fast.stall || took > 10*fast.stall {
		t.Errorf("given back after %v", took)
	}
	expect(t, b, out, mods(0), lost)
	watching(t, d, rightEdge)

	b.w.do(b.w.ctx, func() { b.w.o.times.stall = time.Minute })
	touch(t, d)
	eventually(t, "the visit", func() bool { b.w.grab.mu.Lock(); defer b.w.grab.mu.Unlock(); return b.w.grab.id != 0 })
	for range cap(b.w.out.ch) + 100 { // more than fits
		h.move(1, 1)
	}
	freed(t, d)
	last, n := input.Event{}, 0
	for e := next(t, b); ; e = next(t, b) {
		if last = e; e.Kind == input.Lost {
			break
		}
		n++
	}
	if n < 1000 {
		t.Errorf("only %d events before %+v", n, last)
	}
	quiet(t, b)
}

func TestStuckDepartureCutsTheConnection(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d, b := leaving(t, portaltest.Options{GNOME: gnome})
		leave(t, d, b)
		d.SetStuck(true)
		b.Ungrab(input.Right, 0.5)
		expect(t, b, lost)
		handOf(d).move(1, 1)
		quiet(t, b)
		freed(t, d)
		d.SetStuck(false)
		waitWhy(t, b, "")
		watching(t, d, rightEdge)
	})
}

// The core changes the edges at the start of every visit. New barriers would end the capture, so they wait.
func TestEdgesWaitForTheEndOfTheVisit(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d, b := leaving(t, portaltest.Options{GNOME: gnome})
		leave(t, d, b)
		b.SetEdges(map[input.Side]input.EdgeKind{input.Left: input.EdgeWatch, input.Right: input.EdgeGrab})
		stays(t, "the visit goes on", func() bool { return d.Capturing() && slices.Equal(d.Barriers(), []portaltest.Barrier{rightEdge}) })
		b.Ungrab(input.Right, 0.5)
		expect(t, b, lost)
		watching(t, d, leftEdge, rightEdge)
	})
}

// An Ungrab without a capture must not end the next one.
func TestUngrabWithoutCapture(t *testing.T) {
	t.Parallel()
	d, b := leaving(t, portaltest.Options{})
	b.Ungrab(input.Right, 0.5)
	eventually(t, "taken", func() bool { b.w.mu.Lock(); defer b.w.mu.Unlock(); return b.w.give == nil })
	leave(t, d, b)
	stays(t, "the visit goes on", d.Capturing)
}

func TestKeymapOfTheDesktop(t *testing.T) {
	t.Parallel()
	_, b := ready(t, portaltest.Options{})
	eventually(t, "the keymap", func() bool { return string(b.Keymap()) == eistest.Keymap })
	if _, ok := any(b).(input.Keymapper); ok {
		t.Error("the backend cannot play foreign keymaps and must not say so")
	}
}

// Whatever order touches, signals, ends and answers of the core come in: every Cross has exactly one Lost after it,
// before the next Cross, and input only between them.
func TestPropEveryDepartureEnds(t *testing.T) {
	t.Parallel()
	d, b := leaving(t, portaltest.Options{})
	h := handOf(d)
	stop := make(chan struct{})
	seen := make(chan string, 1)
	go func() {
		on, n, bad := false, 0, ""
		for {
			select {
			case e := <-b.Events():
				if (e.Kind == input.Cross) == on {
					bad = fmt.Sprintf("%+v while on=%v", e, on)
				}
				if e.Kind == input.Cross {
					on = true
					if n++; n%2 == 0 {
						b.Ungrab(e.Side, e.Frac)
					}
				}
				if e.Kind == input.Lost {
					on = false
					b.Ungrab(input.Right, 0)
				}
			case <-stop:
				if on {
					bad = "no end"
				}
				if n < 10 {
					bad = fmt.Sprintf("only %d departures", n)
				}
				seen <- bad
				return
			}
		}
	}()
	for i := range 60 {
		d.Touch(rightID, 1280, 200)
		h.move(1, 0)
		h.key(30, 1)
		time.Sleep(time.Duration(i%7) * time.Millisecond)
		if i%3 == 0 {
			d.Brake()
		}
		eventually(t, "an edge", func() bool {
			if d.Capturing() {
				b.Ungrab(input.Right, 0)
			}
			return !d.Capturing() && len(d.Barriers()) == 1
		})
	}
	time.Sleep(100 * time.Millisecond)
	close(stop)
	if bad := <-seen; bad != "" {
		t.Error(bad)
	}
}
