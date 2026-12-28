package portaltest

import (
	"errors"
	"slices"

	"github.com/godbus/dbus/v5"
)

// edges are the methods of InputCapture that both versions share: the pointer barriers and the captures they start.
type edges struct{ e *Desktop }

// Release is how a capture was given back.
type Release struct {
	X, Y float64 // where the client wants the pointer
}

func (d *Desktop) zones() []Zone {
	if len(d.opt.Zones) == 0 {
		return []Zone{{W: 1280, H: 800}}
	}
	return d.opt.Zones
}

func (d *Desktop) capture() *session {
	for _, s := range d.sessions {
		if s.kind == Capture {
			return s
		}
	}
	return nil
}

// signal sends a signal of InputCapture; needs mu.
func (d *Desktop) signal(s *session, name string, o options) {
	d.pc.Emit(path, base+Capture+"."+name, s.path, o)
}

// stop ends a running capture; needs mu. The portal tells the client only if the client did not end it itself.
func (d *Desktop) stop(s *session, tell bool) {
	if s.active == 0 {
		return
	}
	id := s.active
	s.active = 0
	if s.eis != nil {
		s.eis.Stop("pointer")
		s.eis.Stop("keyboard")
	}
	if tell {
		d.signal(s, "Deactivated", options{"activation_id": dbus.MakeVariant(id)})
	}
}

// disable drops the barriers; KDE says so, GNOME does not. Needs mu.
func (d *Desktop) disable(s *session) {
	was := s.enabled
	d.stop(s, true)
	s.enabled, s.barriers = false, nil
	if was && !d.opt.GNOME {
		d.signal(s, "Disabled", options{})
	}
}

// Barriers returns the barriers that capture right now; none before the client has its device for the input.
func (d *Desktop) Barriers() []Barrier {
	d.mu.Lock()
	defer d.mu.Unlock()
	if s := d.capture(); s != nil && s.enabled && (s.eis == nil || s.eis.ID("pointer", "") != 0) {
		return slices.Clone(s.barriers)
	}
	return nil
}

// Touch lets the pointer hit the barrier with this number at a place. It reports whether a capture began: GNOME has no
// session while it is locked, KDE captures all the same.
func (d *Desktop) Touch(id uint32, x, y float64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.capture()
	if s == nil || !s.enabled || s.active != 0 || !slices.ContainsFunc(s.barriers, func(b Barrier) bool { return b.ID == id }) {
		return false
	}
	s.captures++
	s.active = s.captures
	at := struct{ X, Y float64 }{x, y}
	if s.eis != nil { // the input comes before the signal, on both desktops
		s.eis.Start("pointer", s.active)
		s.eis.Start("keyboard", s.active)
	}
	d.signal(s, "Activated", options{"activation_id": dbus.MakeVariant(s.active), "barrier_id": dbus.MakeVariant(id),
		"cursor_position": dbus.MakeVariant(at)})
	return true
}

// Capturing says whether a capture runs.
func (d *Desktop) Capturing() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.capture()
	return s != nil && s.active != 0
}

// Released returns how the captures were given back, in order.
func (d *Desktop) Released() []Release {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.given)
}

// Brake is the desktop's own shortcut against a capture.
func (d *Desktop) Brake() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if s := d.capture(); s != nil {
		d.stop(s, true)
		if !d.opt.GNOME {
			d.disable(s)
		}
	}
}

// SetZones changes the monitors: the barriers are gone, and the client must ask again.
func (d *Desktop) SetZones(zs ...Zone) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.opt.Zones = zs
	d.zoneSet++
	if s := d.capture(); s != nil {
		d.disable(s)
		s.asked, s.again = false, true
		d.signal(s, "ZonesChanged", options{"zone_set": dbus.MakeVariant(d.zoneSet)})
	}
}

// SetNoBarriers makes the desktop refuse barriers, or take them again.
func (d *Desktop) SetNoBarriers(on bool) { d.mu.Lock(); d.opt.NoBarriers = on; d.mu.Unlock() }

// SetStuck see Options.Stuck.
func (d *Desktop) SetStuck(on bool) { d.mu.Lock(); d.opt.Stuck = on; d.mu.Unlock() }

var errNoSession = dbus.MakeFailedError(errors.New("no such session"))

func (c edges) GetZones(sender dbus.Sender, p dbus.ObjectPath, o options) (dbus.ObjectPath, *dbus.Error) {
	return c.e.request(sender, o, func(reply func(uint32, options)) {
		s := c.e.sessions[p]
		if s == nil {
			reply(2, nil)
			return
		}
		if s.asked && !s.again { // KDE connects its handlers again with every call
			c.e.bad("GetZones twice for the same monitors")
		}
		s.again = s.again && !s.asked
		s.asked = true
		reply(0, options{"zone_set": dbus.MakeVariant(c.e.zoneSet), "zones": dbus.MakeVariant(c.e.zones())})
	})
}

func (c edges) SetPointerBarriers(sender dbus.Sender, p dbus.ObjectPath, o options, list []options, set uint32) (dbus.ObjectPath, *dbus.Error) {
	return c.e.request(sender, o, func(reply func(uint32, options)) {
		d := c.e
		s := d.sessions[p]
		if s == nil || set != d.zoneSet {
			reply(2, nil)
			return
		}
		failed := []uint32{}
		refuse := d.opt.NoBarriers
		if d.opt.GNOME {
			if s.enabled {
				d.bad("barriers on an enabled session")
				refuse = true
			}
			s.barriers = nil
		} else {
			d.disable(s)
		}
		for _, b := range list {
			var x Barrier
			var pos struct{ X1, Y1, X2, Y2 int32 }
			b["barrier_id"].Store(&x.ID)
			b["position"].Store(&pos)
			x.X1, x.Y1, x.X2, x.Y2 = pos.X1, pos.Y1, pos.X2, pos.Y2
			if x.ID == 0 || refuse || !d.onEdge(x) {
				failed = append(failed, x.ID)
				continue
			}
			s.barriers = append(s.barriers, x)
		}
		s.asked = s.asked && len(failed) == 0 // after a refusal the client may look again
		reply(0, options{"failed_barriers": dbus.MakeVariant(failed)})
	})
}

// onEdge says whether a barrier fills an outer edge of a monitor, as both desktops demand.
func (d *Desktop) onEdge(b Barrier) bool {
	for _, z := range d.zones() {
		x1, y1, x2, y2 := z.X, z.Y, z.X+int32(z.W), z.Y+int32(z.H)
		vertical := b.X1 == b.X2 && (b.X1 == x1 || b.X1 == x2) && b.Y1 == y1 && b.Y2 == y2-1
		level := b.Y1 == b.Y2 && (b.Y1 == y1 || b.Y1 == y2) && b.X1 == x1 && b.X2 == x2-1
		if !vertical && !level {
			continue
		}
		return !slices.ContainsFunc(d.zones(), func(o Zone) bool { // not between two monitors
			if o == z {
				return false
			}
			if vertical {
				return (o.X == b.X1 || o.X+int32(o.W) == b.X1) && o.X != z.X && o.Y < y2 && y1 < o.Y+int32(o.H)
			}
			return (o.Y == b.Y1 || o.Y+int32(o.H) == b.Y1) && o.Y != z.Y && o.X < x2 && x1 < o.X+int32(o.W)
		})
	}
	return false
}

func (c edges) Enable(p dbus.ObjectPath, _ options) *dbus.Error {
	c.e.mu.Lock()
	defer c.e.mu.Unlock()
	s := c.e.sessions[p]
	if s == nil {
		return errNoSession
	}
	if s.enabled {
		c.e.bad("Enable on an enabled session")
	}
	s.enabled = true
	return nil
}

func (c edges) Disable(p dbus.ObjectPath, _ options) *dbus.Error {
	c.e.mu.Lock()
	defer c.e.mu.Unlock()
	s := c.e.sessions[p]
	if s == nil {
		return errNoSession
	}
	if c.e.opt.GNOME { // KDE 6.8 takes the call and leaves everything as it is
		c.e.disable(s)
	}
	return nil
}

func (c edges) Release(p dbus.ObjectPath, o options) *dbus.Error {
	c.e.mu.Lock()
	defer c.e.mu.Unlock()
	s := c.e.sessions[p]
	if s == nil {
		return errNoSession
	}
	var id uint32
	o["activation_id"].Store(&id)
	if s.active != 0 && id != 0 && id != s.active {
		c.e.bad("release of capture %d during %d", id, s.active)
	}
	if s.active == 0 || c.e.opt.Stuck {
		return nil
	}
	var at struct{ X, Y float64 }
	if v, ok := o["cursor_position"]; ok {
		v.Store(&at)
	}
	c.e.given = append(c.e.given, Release{at.X, at.Y})
	c.e.stop(s, false)
	return nil
}
