// Package ei is the client side of the EI protocol (libei 1.x), over which the portals of KDE and GNOME deliver
// captured input (Receiver) and take injected input (Sender). Pure Go, no cgo; only the part seamwalk needs: relative
// and absolute pointer, buttons, scrolling, keyboard.
//
// The compositor offers a seat, we bind the capabilities we want, and it creates devices for them. Devices come and go
// at any time (a changed monitor replaces the absolute pointer) and count only while they are resumed.
package ei

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/datlippi/seamwalk/internal/input/ei/frame"
)

// Role says in which direction the input flows.
type Role uint32

const (
	Receiver Role = 1 // the compositor sends us captured input
	Sender   Role = 2 // we inject
)

// Interface names of the protocol.
const (
	ifHandshake  = "ei_handshake"
	ifConnection = "ei_connection"
	ifCallback   = "ei_callback"
	ifPingpong   = "ei_pingpong"
	ifSeat       = "ei_seat"
	ifDevice     = "ei_device"
	ifPointer    = "ei_pointer"
	ifAbsolute   = "ei_pointer_absolute"
	ifScroll     = "ei_scroll"
	ifButton     = "ei_button"
	ifKeyboard   = "ei_keyboard"
)

// version is what we offer for every interface. Version 1 has everything we need.
const version = 1

const (
	maxObjects = 1024        // more objects than any desktop has; keeps a broken peer from filling the memory
	maxKeymap  = 1 << 20     // as large as wire.MaxKeymap
	writeWait  = time.Second // the compositor must take our input within this time
	closeWait  = 100 * time.Millisecond
	keymapXKB  = 1
)

// Kind tells the events apart.
type Kind int

const (
	// Devices: a device was resumed, paused or removed; Has and Regions may answer differently now.
	Devices Kind = iota
	// Keymap: the keymap of the keyboard (Keymap, XKB text).
	Keymap
	// Mods: state of the modifiers (Mods). A Sender gets it too, for the keyboard of the desktop.
	Mods
	// Start and Stop: the compositor begins and ends sending input from one device (Seq). Only Receiver, like all below.
	Start
	Stop
	// Move: relative motion (X, Y).
	Move
	// Button and Key: evdev code (Code) and state (Down). A held key arrives as Down again and again (key repeat).
	Button
	Key
	// Scroll: smooth scrolling in pixels (X, Y). ScrollSteps: wheel, 120 per notch. ScrollStop: the fingers left the
	// touchpad (X, Y not 0 = this axis).
	Scroll
	ScrollSteps
	ScrollStop
)

// Event is something the compositor told us. Only the fields for its Kind are set.
type Event struct {
	Kind   Kind
	Seq    uint32 // all input: the number of the capture it belongs to (activation id of the portal)
	X, Y   float64
	Code   uint32
	Down   bool
	Mods   [4]uint32 // depressed, latched, locked, group (the order of input.Event)
	Keymap []byte
}

// Region is a part of the desktop the absolute pointer can reach, usually a monitor.
type Region struct {
	X, Y, W, H uint32
	Scale      float64
}

// Disconnected is the reason the compositor gave for ending the connection.
type Disconnected struct {
	Reason uint32 // 0 = on purpose
	Text   string
}

func (d *Disconnected) Error() string {
	if d.Reason == 0 {
		return "ei: the desktop ended the connection"
	}
	return fmt.Sprintf("ei: the desktop ended the connection (reason %d): %s", d.Reason, d.Text)
}

// ErrClosed is returned by everything that sends once the connection is over.
var ErrClosed = errors.New("ei: connection closed")

type object struct {
	iface string
	caps  map[string]uint64 // ei_seat: capability -> bit
	dev   *device           // ei_device and its interfaces
}

type device struct {
	id        uint64
	ifaces    map[string]uint64 // interface -> object id
	regions   []Region
	done      bool
	resumed   bool
	emulating bool
	seq       uint32 // Receiver: number of the running capture
}

// Conn is a connection to the EIS side of a compositor.
type Conn struct {
	role    Role
	name    string
	handler func(Event)
	c       *net.UnixConn
	r       *frame.Reader

	mu      sync.Mutex // everything below, and the order of the writes
	objects map[uint64]*object
	devices []*device // in the order they were created
	serial  uint32    // last one received
	seq     uint32    // Sender: number of the last start_emulating
	held    map[press]*device
	closed  bool
	why     error   // what broke the connection on our side
	pending []Event // collected under mu, delivered after it
}

// press is a key or button held down by us.
type press struct {
	iface string
	code  uint32
}

// New speaks over c, which belongs to the Conn from now on. handler gets every event on the goroutine of Run, without a
// lock held; it must return quickly, because nothing is read meanwhile. Nothing happens before Run.
func New(c *net.UnixConn, role Role, name string, handler func(Event)) *Conn {
	return &Conn{role: role, name: name, handler: handler, c: c, r: frame.NewReader(c), held: map[press]*device{},
		objects: map[uint64]*object{0: {iface: ifHandshake}}}
}

// FromFD is New for the file descriptor a portal hands out (ConnectToEIS). It takes over fd in every case.
func FromFD(fd int, role Role, name string, handler func(Event)) (*Conn, error) {
	f := os.NewFile(uintptr(fd), "eis")
	if f == nil {
		return nil, errors.New("ei: invalid file descriptor")
	}
	defer f.Close() // FileConn works on a copy
	nc, err := net.FileConn(f)
	if err != nil {
		return nil, fmt.Errorf("ei: %w", err)
	}
	uc, ok := nc.(*net.UnixConn)
	if !ok {
		nc.Close()
		return nil, errors.New("ei: not a Unix socket")
	}
	return New(uc, role, name, handler), nil
}

// Run reads until the connection ends and says why: *Disconnected, io.EOF, ErrClosed after Close, or a broken message.
// The connection is closed afterwards.
func (c *Conn) Run() error {
	err := c.run()
	c.mu.Lock()
	if c.closed && !isPeerReason(err) {
		err = ErrClosed
		if c.why != nil {
			err = c.why
		}
	}
	c.shut()
	c.mu.Unlock()
	c.r.Close()
	return err
}

func isPeerReason(err error) bool {
	var d *Disconnected
	return errors.As(err, &d)
}

func (c *Conn) run() error {
	for {
		m, err := c.r.Next()
		if err != nil {
			return err
		}
		c.mu.Lock()
		err = c.dispatch(m)
		evs := c.pending
		c.pending = nil
		c.mu.Unlock()
		for _, e := range evs {
			c.handler(e)
		}
		if err != nil {
			return err
		}
	}
}

// Close releases what is still held down, says goodbye and ends Run. It may be called several times.
func (c *Conn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	var w frame.Writer
	c.release(&w)
	for id, o := range c.objects {
		if o.iface == ifConnection {
			w.Begin(id, 1).End() // disconnect
		}
	}
	if len(w.Bytes()) > 0 {
		c.c.SetWriteDeadline(time.Now().Add(closeWait))
		c.c.Write(w.Bytes())
	}
	return c.shut()
}

// shut closes the socket; needs mu.
func (c *Conn) shut() error {
	if c.closed {
		return nil
	}
	c.closed = true
	c.devices, c.held = nil, map[press]*device{}
	return c.c.Close()
}

// write sends what w holds in one go; needs mu. A compositor that does not read ends the connection, so that nobody
// waits for it a second time.
func (c *Conn) write(w *frame.Writer) error {
	if c.closed {
		return ErrClosed
	}
	c.c.SetWriteDeadline(time.Now().Add(writeWait))
	if _, err := c.c.Write(w.Bytes()); err != nil {
		c.why = fmt.Errorf("ei: the desktop does not take our input: %w", err)
		c.shut()
		return c.why
	}
	return nil
}

func (c *Conn) emit(e Event) { c.pending = append(c.pending, e) }

// add enters an object the compositor created.
func (c *Conn) add(id uint64, v uint32, o *object) error {
	switch {
	case id < frame.ServerID:
		return fmt.Errorf("object id %#x is not one of the desktop", id)
	case c.objects[id] != nil:
		return fmt.Errorf("object id %#x is already in use", id)
	case v == 0 || v > version:
		return fmt.Errorf("version %d of %s was not agreed", v, o.iface)
	case len(c.objects) >= maxObjects:
		return errors.New("too many objects")
	}
	c.objects[id] = o
	return nil
}

// dispatch handles one message; needs mu.
func (c *Conn) dispatch(m *frame.Message) error {
	o := c.objects[m.Object]
	if o == nil {
		return nil // removed in the meantime; libei skips such messages too
	}
	var err error
	switch o.iface {
	case ifHandshake:
		err = c.onHandshake(m)
	case ifConnection:
		err = c.onConnection(m)
	case ifSeat:
		err = c.onSeat(m, o)
	case ifDevice:
		err = c.onDevice(m, o.dev)
	default:
		err = c.onInput(m, o)
	}
	if d := (*Disconnected)(nil); errors.As(err, &d) {
		return d
	}
	if err != nil {
		return fmt.Errorf("ei: %s event %d: %w", o.iface, m.Opcode, err)
	}
	return nil
}

var errOpcode = errors.New("unknown event")

func (c *Conn) onHandshake(m *frame.Message) error {
	switch m.Opcode {
	case 0: // handshake_version
		v := m.Uint()
		if err := m.Done(); err != nil {
			return err
		}
		if v == 0 {
			return errors.New("version 0")
		}
		var w frame.Writer
		w.Begin(0, 0).Uint(version).End()
		w.Begin(0, 2).Uint(uint32(c.role)).End()
		w.Begin(0, 3).Text(c.name).End()
		for _, i := range []string{ifConnection, ifCallback, ifPingpong, ifSeat, ifDevice, ifPointer, ifAbsolute, ifScroll, ifButton, ifKeyboard} {
			w.Begin(0, 4).Text(i).Uint(version).End()
		}
		w.Begin(0, 1).End() // finish
		return c.write(&w)
	case 1: // interface_version
		_, _ = m.Text(), m.Uint()
		return m.Done()
	case 2: // connection
		serial, id, v := m.Uint(), m.Long(), m.Uint()
		if err := m.Done(); err != nil {
			return err
		}
		c.serial = serial
		delete(c.objects, 0)
		return c.add(id, v, &object{iface: ifConnection})
	}
	return errOpcode
}

func (c *Conn) onConnection(m *frame.Message) error {
	switch m.Opcode {
	case 0: // disconnected
		_, reason, text := m.Uint(), m.Uint(), m.Text()
		if err := m.Done(); err != nil {
			return err
		}
		return &Disconnected{Reason: reason, Text: text}
	case 1: // seat
		id, v := m.Long(), m.Uint()
		if err := m.Done(); err != nil {
			return err
		}
		return c.add(id, v, &object{iface: ifSeat, caps: map[string]uint64{}})
	case 2: // invalid_object: we used one that had just gone; its destroyed event is on the way
		_, _ = m.Uint(), m.Long()
		return m.Done()
	case 3: // ping
		id, _ := m.Long(), m.Uint()
		if err := m.Done(); err != nil {
			return err
		}
		var w frame.Writer
		w.Begin(id, 0).Long(0).End()
		return c.write(&w)
	}
	return errOpcode
}

// wanted are the capabilities we bind.
func (c *Conn) wanted() []string {
	if c.role == Receiver {
		return []string{ifPointer, ifScroll, ifButton, ifKeyboard}
	}
	return []string{ifPointer, ifAbsolute, ifScroll, ifButton, ifKeyboard}
}

func (c *Conn) onSeat(m *frame.Message, o *object) error {
	switch m.Opcode {
	case 0: // destroyed
		c.serial = m.Uint()
		delete(c.objects, m.Object)
		return m.Done()
	case 1: // name
		_ = m.Text()
		return m.Done()
	case 2: // capability
		bit, name := m.Long(), m.Text()
		if err := m.Done(); err != nil {
			return err
		}
		if len(o.caps) >= maxObjects {
			return errors.New("too many capabilities")
		}
		o.caps[name] = bit
		return nil
	case 3: // done
		if err := m.Done(); err != nil {
			return err
		}
		var mask uint64
		for _, n := range c.wanted() {
			mask |= o.caps[n]
		}
		var w frame.Writer
		w.Begin(m.Object, 1).Long(mask).End()
		return c.write(&w)
	case 4: // device
		id, v := m.Long(), m.Uint()
		if err := m.Done(); err != nil {
			return err
		}
		d := &device{id: id, ifaces: map[string]uint64{}}
		if err := c.add(id, v, &object{iface: ifDevice, dev: d}); err != nil {
			return err
		}
		c.devices = append(c.devices, d)
		return nil
	}
	return errOpcode
}

// neutral notes that the compositor has reset the device: nothing on it is held any more, a running capture is over.
func (c *Conn) neutral(d *device) {
	for p, on := range c.held {
		if on == d {
			delete(c.held, p)
		}
	}
	if d.emulating && c.role == Receiver {
		c.emit(Event{Kind: Stop, Seq: d.seq})
	}
	d.emulating = false
}

func (c *Conn) onDevice(m *frame.Message, d *device) error {
	switch m.Opcode {
	case 0: // destroyed
		c.serial = m.Uint()
		if err := m.Done(); err != nil {
			return err
		}
		c.neutral(d)
		delete(c.objects, d.id)
		for i := range c.devices {
			if c.devices[i] == d {
				c.devices = append(c.devices[:i], c.devices[i+1:]...)
				break
			}
		}
		if d.resumed {
			d.resumed = false
			c.emit(Event{Kind: Devices})
		}
		return nil
	case 1: // name
		_ = m.Text()
		return m.Done()
	case 2: // device_type
		_ = m.Uint()
		return m.Done()
	case 3: // dimensions
		_, _ = m.Uint(), m.Uint()
		return m.Done()
	case 4: // region
		r := Region{X: m.Uint(), Y: m.Uint(), W: m.Uint(), H: m.Uint(), Scale: m.Float()}
		if err := m.Done(); err != nil {
			return err
		}
		if d.done || len(d.regions) >= maxObjects {
			return errors.New("region at the wrong time")
		}
		d.regions = append(d.regions, r)
		return nil
	case 5: // interface
		id, name, v := m.Long(), m.Text(), m.Uint()
		if err := m.Done(); err != nil {
			return err
		}
		switch name {
		case ifPointer, ifAbsolute, ifScroll, ifButton, ifKeyboard:
		default:
			return fmt.Errorf("interface %q was not asked for", name)
		}
		if d.done || d.ifaces[name] != 0 {
			return fmt.Errorf("interface %s at the wrong time", name)
		}
		if err := c.add(id, v, &object{iface: name, dev: d}); err != nil {
			return err
		}
		d.ifaces[name] = id
		return nil
	case 6: // done
		d.done = true
		return m.Done()
	case 7: // resumed
		c.serial = m.Uint()
		if err := m.Done(); err != nil {
			return err
		}
		d.resumed = true
		c.emit(Event{Kind: Devices})
		return nil
	case 8: // paused
		c.serial = m.Uint()
		if err := m.Done(); err != nil {
			return err
		}
		c.neutral(d)
		d.resumed = false
		c.emit(Event{Kind: Devices})
		return nil
	}
	if c.role != Receiver {
		return errOpcode
	}
	switch m.Opcode {
	case 9: // start_emulating
		serial, seq := m.Uint(), m.Uint()
		if err := m.Done(); err != nil {
			return err
		}
		c.serial = serial
		c.neutral(d)
		d.emulating, d.seq = true, seq
		c.emit(Event{Kind: Start, Seq: seq})
		return nil
	case 10: // stop_emulating
		c.serial = m.Uint()
		if err := m.Done(); err != nil {
			return err
		}
		c.neutral(d)
		return nil
	case 11: // frame: we pass every event on at once, so there is nothing left to group
		c.serial, _ = m.Uint(), m.Long()
		return m.Done()
	}
	return errOpcode
}

// onInput handles the interfaces of a device.
func (c *Conn) onInput(m *frame.Message, o *object) error {
	d := o.dev
	if m.Opcode == 0 { // destroyed, the same for all
		c.serial = m.Uint()
		if err := m.Done(); err != nil {
			return err
		}
		delete(c.objects, m.Object)
		delete(d.ifaces, o.iface)
		for p, on := range c.held {
			if on == d && p.iface == o.iface {
				delete(c.held, p)
			}
		}
		return nil
	}
	if o.iface == ifKeyboard {
		switch m.Opcode {
		case 1:
			return c.onKeymap(m)
		case 3: // modifiers: serial, depressed, locked, latched, group
			c.serial = m.Uint()
			dep, locked, latched, group := m.Uint(), m.Uint(), m.Uint(), m.Uint()
			if err := m.Done(); err != nil {
				return err
			}
			c.emit(Event{Kind: Mods, Seq: d.seq, Mods: [4]uint32{dep, latched, locked, group}})
			return nil
		}
	}
	if c.role != Receiver {
		return errOpcode
	}
	e := Event{Seq: d.seq}
	switch {
	case o.iface == ifPointer && m.Opcode == 1:
		e.Kind, e.X, e.Y = Move, m.Float(), m.Float()
	case o.iface == ifScroll && m.Opcode == 1:
		e.Kind, e.X, e.Y = Scroll, m.Float(), m.Float()
	case o.iface == ifScroll && m.Opcode == 2:
		e.Kind, e.X, e.Y = ScrollSteps, float64(m.Int()), float64(m.Int())
	case o.iface == ifScroll && m.Opcode == 3:
		e.Kind, e.X, e.Y = ScrollStop, float64(m.Uint()), float64(m.Uint())
		_ = m.Uint() // is_cancel
	case o.iface == ifButton && m.Opcode == 1:
		e.Kind, e.Code, e.Down = Button, m.Uint(), m.Uint() != 0
	case o.iface == ifKeyboard && m.Opcode == 2:
		e.Kind, e.Code, e.Down = Key, m.Uint(), m.Uint() != 0
	default:
		return errOpcode
	}
	if err := m.Done(); err != nil {
		return err
	}
	if d.emulating { // input outside a capture belongs to nobody
		c.emit(e)
	}
	return nil
}

func (c *Conn) onKeymap(m *frame.Message) error {
	typ, size := m.Uint(), m.Uint()
	if err := m.Done(); err != nil {
		return err
	}
	fd, err := c.r.FD()
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	if typ != keymapXKB || size == 0 {
		return nil // a kind we do not know; the keys still arrive
	}
	if size > maxKeymap {
		return fmt.Errorf("keymap of %d bytes", size)
	}
	b := make([]byte, size)
	for n := 0; n < len(b); {
		k, err := syscall.Pread(fd, b[n:], int64(n))
		if err == syscall.EINTR {
			continue
		}
		if err == nil && k == 0 {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			return fmt.Errorf("keymap: %w", err)
		}
		n += k
	}
	for len(b) > 0 && b[len(b)-1] == 0 {
		b = b[:len(b)-1]
	}
	c.emit(Event{Kind: Keymap, Keymap: b})
	return nil
}
