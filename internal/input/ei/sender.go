package ei

import (
	"errors"
	"math"
	"time"

	"github.com/datlippi/seamwalk/internal/input/ei/frame"
	"golang.org/x/sys/unix"
)

// ErrNoDevice says that the compositor offers no resumed device for this kind of input right now.
var ErrNoDevice = errors.New("ei: the desktop offers no device for this input")

// ErrOutside says that no monitor of the desktop holds the point.
var ErrOutside = errors.New("ei: the point lies outside every monitor")

// find returns the first resumed device with iface that ok accepts (nil = any); needs mu.
func (c *Conn) find(iface string, ok func(*device) bool) *device {
	if c.role != Sender {
		return nil
	}
	for _, d := range c.devices {
		if d.resumed && d.ifaces[iface] != 0 && (ok == nil || ok(d)) {
			return d
		}
	}
	return nil
}

// Ready says whether everything a visit needs can be injected: motion, entry at a point, buttons, scrolling and keys.
func (c *Conn) Ready() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, i := range c.wanted() {
		if c.find(i, nil) == nil {
			return false
		}
	}
	return true
}

// Regions returns what MoveTo can reach right now.
func (c *Conn) Regions() []Region {
	c.mu.Lock()
	defer c.mu.Unlock()
	var rs []Region
	for _, d := range c.devices {
		if d.resumed && d.ifaces[ifAbsolute] != 0 {
			rs = append(rs, d.regions...)
		}
	}
	return rs
}

// now is the clock the protocol wants: CLOCK_MONOTONIC in microseconds.
func now() uint64 {
	var ts unix.Timespec
	if unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts) != nil {
		return 0
	}
	return uint64(ts.Nano() / int64(time.Microsecond))
}

// send injects one event on d: starts emulating if needed, the event itself, and the frame that makes it count.
func (c *Conn) send(d *device, event func(w *frame.Writer)) error {
	if c.closed {
		return ErrClosed
	}
	if d == nil {
		return ErrNoDevice
	}
	var w frame.Writer
	if !d.emulating {
		c.seq++
		w.Begin(d.id, 1).Uint(c.serial).Uint(c.seq).End()
		d.emulating = true
	}
	event(&w)
	w.Begin(d.id, 3).Uint(c.serial).Long(now()).End()
	return c.write(&w)
}

func finite(vs ...float64) bool {
	for _, v := range vs {
		if math.IsNaN(v) || math.Abs(v) > math.MaxInt32 {
			return false
		}
	}
	return true
}

var errNumber = errors.New("ei: invalid number")

// Move moves the pointer by dx, dy.
func (c *Conn) Move(dx, dy float64) error { return c.pair(ifPointer, dx, dy) }

// Scroll scrolls smoothly by dx, dy pixels.
func (c *Conn) Scroll(dx, dy float64) error { return c.pair(ifScroll, dx, dy) }

// pair sends event 1 of iface with two numbers.
func (c *Conn) pair(iface string, x, y float64) error {
	if !finite(x, y) {
		return errNumber
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	d := c.find(iface, nil)
	return c.send(d, func(w *frame.Writer) {
		w.Begin(d.ifaces[iface], 1).Float(float32(x)).Float(float32(y)).End()
	})
}

// ScrollSteps turns the wheel: 120 is one notch.
func (c *Conn) ScrollSteps(dx, dy int32) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	d := c.find(ifScroll, nil)
	return c.send(d, func(w *frame.Writer) { w.Begin(d.ifaces[ifScroll], 2).Int(dx).Int(dy).End() })
}

// ScrollStop says that the fingers left the touchpad.
func (c *Conn) ScrollStop(x, y bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	d := c.find(ifScroll, nil)
	return c.send(d, func(w *frame.Writer) { w.Begin(d.ifaces[ifScroll], 3).Uint(bit(x)).Uint(bit(y)).Uint(0).End() })
}

// MoveTo puts the pointer at a point of the desktop.
func (c *Conn) MoveTo(x, y float64) error {
	if !finite(x, y) {
		return errNumber
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	d := c.find(ifAbsolute, func(d *device) bool {
		for _, r := range d.regions {
			if x >= float64(r.X) && x < float64(r.X)+float64(r.W) && y >= float64(r.Y) && y < float64(r.Y)+float64(r.H) {
				return true
			}
		}
		return false
	})
	if d == nil && c.find(ifAbsolute, nil) != nil {
		return ErrOutside
	}
	return c.send(d, func(w *frame.Writer) {
		w.Begin(d.ifaces[ifAbsolute], 1).Float(float32(x)).Float(float32(y)).End()
	})
}

// Button presses or releases a mouse button (evdev code).
func (c *Conn) Button(code uint32, down bool) error { return c.press(ifButton, code, down) }

// Key presses or releases a key (evdev code). The desktop repeats a held key itself.
func (c *Conn) Key(code uint32, down bool) error { return c.press(ifKeyboard, code, down) }

// press keeps track of what is held, so that a release goes to the device that got the press and nothing stays down.
// A press of something held and a release of something not held (its device is gone, and with it the press) do nothing.
func (c *Conn) press(iface string, code uint32, down bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := press{iface, code}
	d := c.held[p]
	if c.closed {
		return ErrClosed
	}
	if down == (d != nil) {
		return nil
	}
	if down {
		if d = c.find(iface, nil); d == nil {
			return ErrNoDevice
		}
		c.held[p] = d
	} else {
		delete(c.held, p)
	}
	return c.send(d, func(w *frame.Writer) { w.Begin(d.ifaces[iface], 1).Uint(code).Uint(bit(down)).End() })
}

// ReleaseAll lifts every key and button we hold and stops emulating (end of a visit).
func (c *Conn) ReleaseAll() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	var w frame.Writer
	c.release(&w)
	if len(w.Bytes()) == 0 {
		return nil
	}
	return c.write(&w)
}

// release writes the releases of everything held and stop_emulating for every device that emulates; needs mu.
func (c *Conn) release(w *frame.Writer) {
	if c.role != Sender {
		return
	}
	touched := map[*device]bool{}
	for p, d := range c.held {
		w.Begin(d.ifaces[p.iface], 1).Uint(p.code).Uint(0).End()
		touched[d] = true
	}
	clear(c.held)
	for _, d := range c.devices {
		if touched[d] {
			w.Begin(d.id, 3).Uint(c.serial).Long(now()).End()
		}
		if d.emulating {
			w.Begin(d.id, 2).Uint(c.serial).End()
			d.emulating = false
		}
	}
}

func bit(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}
