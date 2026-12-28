package portal

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/input/ei"
)

// inset is how far inside the edge the pointer is put, as a share of the monitor: right at the edge the smallest
// tremble of the hand would trigger the way back.
const inset = 0.015

// corner is how far an entry keeps from the ends of the edge, in pixels: the corners belong to the desktop. GNOME's hot
// corner holds the pointer on the topmost 32 pixels at the left before our barrier sees it, so straight back would not
// lead back from there.
const corner = 48

// notch is the value of one wheel notch in input.Axis: what wlroots compositors report. EI counts 120 per notch.
const (
	notch      = 15.0
	notchSteps = 120
	maxNotches = 1000 // more in one event is no wheel
)

// modKeys: which key to press for a modifier the visitor arrives with (bit of the depressed mask in the usual
// keymaps, evdev code of the key).
var modKeys = []struct{ bit, key uint32 }{
	{1 << 0, 42},  // Shift
	{1 << 2, 29},  // Control
	{1 << 3, 56},  // Alt (Mod1)
	{1 << 6, 125}, // Super (Mod4)
	{1 << 7, 100}, // AltGr (Mod5)
}

// injector plays the visitor's input over the RemoteDesktop connection. The worker opens and shuts it: while the
// machine is not ready nothing gets through, and shutting lifts whatever is held. That matters on KDE, which takes
// injected keys even on its lock screen.
type injector struct {
	mu   sync.Mutex // held while sending, so that nothing slips through after set
	conn *ei.Conn
	open bool
	why  string
	// typed: the visitor pressed a key, so from now on modifiers come from the keys alone.
	typed bool
	// extra: the modifiers (bits) whose key we pressed for a visitor who arrived holding them.
	extra uint32
	// entered: when and where the last visitor came in.
	entered time.Time
	at      point
}

type point struct{ X, Y float64 }

// set opens (why "") or shuts the injector. conn may be nil.
func (i *injector) set(conn *ei.Conn, why string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	open := why == "" && conn != nil
	if i.conn != nil && (i.conn != conn || i.open && !open) {
		i.lift()
	}
	i.conn, i.open, i.why = conn, open, why
}

// lift releases everything held; needs mu.
func (i *injector) lift() error {
	i.typed = false
	i.extra = 0
	return i.conn.ReleaseAll()
}

func (i *injector) shut() error {
	if i.why == "" {
		return errors.New(whyStarting)
	}
	return errors.New(i.why)
}

// warp begins a visit: nothing is held any more, and the pointer is just past the edge.
func (i *injector) warp(side input.Side, frac float64) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if !i.open {
		return i.shut()
	}
	if err := i.lift(); err != nil {
		return err
	}
	var screens []input.Screen
	for _, r := range i.conn.Regions() {
		if r.X <= math.MaxInt32 && r.Y <= math.MaxInt32 && r.W <= math.MaxInt32 && r.H <= math.MaxInt32 {
			screens = append(screens, input.Screen{X: int32(r.X), Y: int32(r.Y), W: int32(r.W), H: int32(r.H)})
		}
	}
	n := input.OuterScreen(side, screens)
	if n < 0 {
		return errors.New(whyNoInput)
	}
	i.at, i.entered = inside(screens[n], side, frac), time.Now()
	return i.land()
}

// land puts the pointer where the visitor comes in; mu is held. GNOME holds a pointer that lies in its hot corner and
// lets the first jump move it along one axis only. There the visitor would find no way back, so the pointer jumps
// twice; the second time nothing holds it any more.
func (i *injector) land() error {
	return errors.Join(i.conn.MoveTo(i.at.X, i.at.Y), i.conn.MoveTo(i.at.X, i.at.Y))
}

// landAgain repeats the entry after a capture that swallowed it.
func (i *injector) landAgain() {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.open {
		i.land() // an error also shows at the visitor's next event
	}
}

// drop ends drags whose button was let go while the desktop did not look. A release alone it would ignore.
func (i *injector) drop(buttons []uint32) {
	i.mu.Lock()
	defer i.mu.Unlock()
	for _, b := range buttons {
		if i.open {
			i.conn.Button(b, true)
			i.conn.Button(b, false)
		}
	}
}

// entry says when and where the last visitor came in.
func (i *injector) entry() (time.Time, point) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.entered, i.at
}

// inside is the place just past the edge, away from the corners.
func inside(s input.Screen, side input.Side, frac float64) point {
	long := float64(s.H)
	if side == input.Top || side == input.Bottom {
		long = float64(s.W)
	}
	keep := min(corner/max(long, 1), 0.5)
	x, y := s.Point(side, min(max(frac, keep), 1-keep), inset)
	return point{x, y}
}

func (i *injector) inject(e input.Event) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if !i.open {
		// Everything held was lifted when the injector shut, so a release has nothing left to do.
		if (e.Kind == input.Key || e.Kind == input.Button) && e.State == 0 || e.Kind == input.Mods && e.Mods[0] == 0 {
			return nil
		}
		return i.shut()
	}
	switch e.Kind {
	case input.Move:
		return i.conn.Move(e.DX, e.DY)
	case input.Button:
		return i.conn.Button(e.Code, e.State != 0)
	case input.Key:
		if e.State != 0 {
			i.typed = true
		}
		return i.conn.Key(e.Code, e.State != 0)
	case input.Mods:
		return i.mods(e.Mods[0])
	case input.Axis:
		return i.scroll(e.AxisID, e.Value)
	}
	return fmt.Errorf("event %d cannot be injected", e.Kind)
}

// mods follows the visitor's modifiers. The desktop computes them itself from the keys we press; only those the
// visitor held on arrival have no key here yet. They are pressed now and lifted once the visitor lets go.
func (i *injector) mods(depressed uint32) error {
	for _, m := range modKeys {
		want := depressed&m.bit != 0
		if on := i.extra&m.bit != 0; on == want || want && i.typed {
			continue
		}
		i.extra ^= m.bit
		if err := i.conn.Key(m.key, want); err != nil {
			return err
		}
	}
	return nil
}

// scroll turns whole notches into wheel steps, as programs expect from a wheel, and passes the rest on smoothly.
func (i *injector) scroll(axis uint32, v float64) error {
	n := v / notch
	if n == math.Trunc(n) && n != 0 && math.Abs(n) <= maxNotches {
		steps := int32(n) * notchSteps
		if axis == 0 {
			return i.conn.ScrollSteps(0, steps)
		}
		return i.conn.ScrollSteps(steps, 0)
	}
	if axis == 0 {
		return i.conn.Scroll(0, v)
	}
	return i.conn.Scroll(v, 0)
}
