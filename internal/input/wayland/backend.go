// Package wayland is the input backend for Wayland compositors with the wlroots protocols (Hyprland, Sway, ...).
//
// Capturing: a layer-shell strip (8 px, overlay) sits at the edge. When the pointer touches it, the backend locks the
// pointer (zwp_pointer_constraints, persistent), reads the raw motion (zwp_relative_pointer), hides the cursor image
// and requests exclusive keyboard focus for the same strip.
//
// Injecting: zwlr_virtual_pointer for motion, buttons and scrolling, zwp_virtual_keyboard for keys and modifiers.
// The keymap for the virtual keyboard comes from the own seat, so raw evdev codes are read correctly. It gets a
// sender's keymap only if that keymap passes the check in keymapcheck.go.
//
// All calls and handlers run under wl.Session.Mu (see there).
package wayland

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"time"

	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/input/wayland/proto/inhibit"
	"github.com/datlippi/seamwalk/internal/input/wayland/proto/layershell"
	"github.com/datlippi/seamwalk/internal/input/wayland/proto/vkbd"
	"github.com/datlippi/seamwalk/internal/input/wayland/proto/vpointer"
	"github.com/datlippi/seamwalk/internal/input/wayland/proto/xdgout"
	"github.com/datlippi/seamwalk/internal/input/wayland/wl"

	"github.com/rajveermalviya/go-wayland/wayland/client"
	constraints "github.com/rajveermalviya/go-wayland/wayland/unstable/pointer-constraints-v1"
	relptr "github.com/rajveermalviya/go-wayland/wayland/unstable/relative-pointer-v1"
	"golang.org/x/sys/unix"
)

// StripWidth is the width of the edge strip in pixels. 1 px is not enough: the pointer only reaches width-3.
const StripWidth = 8

// lockGrace: how long the pointer lock or the keyboard focus may be missing while capturing before the backend
// reports Lost. Sway activates the lock only once the strip has keyboard focus, and sometimes reports the leave from
// the previous visit only during the next one; a lock screen, on the other hand, takes both for good.
const lockGrace = 400 * time.Millisecond

// warpInset is the distance from the edge on entry, in ten-thousandths of the screen size (1.5 %): just outside the strip.
const warpInset = 150

type strip struct {
	side       input.Side
	kind       input.EdgeKind
	surf       *client.Surface
	ls         *layershell.LayerSurface
	w, h       uint32
	configured bool
	fd         int
	pool       *client.ShmPool
	buf        *client.Buffer
}

// Outputs names the detected monitors (name, logical size); empty if the compositor does not offer xdg-output.
func (b *Backend) Outputs() []Output {
	b.s.Mu.Lock()
	defer b.s.Mu.Unlock()
	var r []Output
	for _, o := range b.outs {
		r = append(r, *o)
	}
	return r
}

// Backend implements input.Backend for Wayland.
type Backend struct {
	s      *wl.Session
	events chan input.Event
	closed bool

	comp *client.Compositor
	shm  *client.Shm
	seat *client.Seat
	ls   *layershell.LayerShell
	pc   *constraints.PointerConstraints
	vp   *vpointer.VirtualPointer
	vk   *vkbd.VirtualKeyboard
	ptr  *client.Pointer
	kb   *client.Keyboard

	outs    []*Output // monitors with position; empty if the compositor does not offer xdg-output
	xmgr    *xdgout.OutputManagerV1
	started bool // Open is done: monitor changes rebuild the strips
	rebuild bool // monitors changed during a capture: rebuild the strips after the release
	strips  map[input.Side]*strip
	grabbed *strip
	locked  *constraints.LockedPointer
	inh     *inhibit.KeyboardShortcutsInhibitManager // may be nil: not every compositor offers it
	inhibit *inhibit.KeyboardShortcutsInhibitor      // while capturing, keyboard shortcuts belong to the strip
	lost    bool                                     // Lost already reported for this lock
	kbIn    bool                                     // the strip has keyboard focus for this capture
	ptrIn   bool                                     // the pointer lock is active for this capture
	gen     uint64                                   // counts every capture; watch timers check whether theirs still runs
	retried bool                                     // this capture already re-requested the lock once after the grace ran out
	ownKm   []byte                                   // own keymap (XKB text without null byte), for Keymap and UseKeymap(nil)
	kmFmt   uint32
	foreign bool   // the virtual keyboard is injecting with a sender's keymap right now
	sentKm  []byte // the keymap the virtual keyboard has right now; the same one is not sent again
	vetted  []byte // the foreign keymap checked last (checkForeignKeymap); the same one is not checked again

	t0      time.Time
	dropped atomic.Int64
}

var (
	_ input.Backend   = (*Backend)(nil)
	_ input.Keymapper = (*Backend)(nil)
)

// Available says whether a Wayland session is running.
func Available() bool {
	return os.Getenv("WAYLAND_DISPLAY") != "" && os.Getenv("XDG_RUNTIME_DIR") != ""
}

// Open connects to the compositor and checks that every needed protocol is there.
func Open() (*Backend, error) {
	s, err := wl.Connect()
	if err != nil {
		return nil, fmt.Errorf("Wayland: %w", err)
	}
	b := &Backend{s: s, events: make(chan input.Event, 4096), strips: map[input.Side]*strip{}, t0: time.Now()}
	bind := func(iface string, v uint32, mk func(*client.Context) client.Proxy) (client.Proxy, error) {
		p, err := s.Bind(iface, v, mk)
		if err != nil {
			return nil, fmt.Errorf("%w (this compositor is not suited for capturing)", err)
		}
		return p, nil
	}
	var p client.Proxy
	if p, err = bind("wl_compositor", 4, func(c *client.Context) client.Proxy { return client.NewCompositor(c) }); err != nil {
		return nil, err
	}
	b.comp = p.(*client.Compositor)
	if p, err = bind("wl_shm", 1, func(c *client.Context) client.Proxy { return client.NewShm(c) }); err != nil {
		return nil, err
	}
	b.shm = p.(*client.Shm)
	if p, err = bind("wl_seat", 5, func(c *client.Context) client.Proxy { return client.NewSeat(c) }); err != nil {
		return nil, err
	}
	b.seat = p.(*client.Seat)
	if p, err = bind("zwlr_layer_shell_v1", 1, func(c *client.Context) client.Proxy { return layershell.NewLayerShell(c) }); err != nil {
		return nil, err
	}
	b.ls = p.(*layershell.LayerShell)
	if p, err = bind("zwp_pointer_constraints_v1", 1, func(c *client.Context) client.Proxy { return constraints.NewPointerConstraints(c) }); err != nil {
		return nil, err
	}
	b.pc = p.(*constraints.PointerConstraints)
	if p, err = bind("zwp_relative_pointer_manager_v1", 1, func(c *client.Context) client.Proxy { return relptr.NewRelativePointerManager(c) }); err != nil {
		return nil, err
	}
	rm := p.(*relptr.RelativePointerManager)
	if p, err = bind("zwlr_virtual_pointer_manager_v1", 1, func(c *client.Context) client.Proxy { return vpointer.NewVirtualPointerManager(c) }); err != nil {
		return nil, err
	}
	vpm := p.(*vpointer.VirtualPointerManager)
	if p, err = bind("zwp_virtual_keyboard_manager_v1", 1, func(c *client.Context) client.Proxy { return vkbd.NewVirtualKeyboardManager(c) }); err != nil {
		return nil, err
	}
	vkm := p.(*vkbd.VirtualKeyboardManager)
	if s.Has(ShortcutsInhibit) { // without it the desktop's keyboard shortcuts fire during a handover too
		if ip, err := s.Bind(ShortcutsInhibit, 1, func(c *client.Context) client.Proxy { return inhibit.NewKeyboardShortcutsInhibitManager(c) }); err == nil {
			b.inh = ip.(*inhibit.KeyboardShortcutsInhibitManager)
		}
	}

	if b.vp, err = vpm.CreateVirtualPointer(b.seat); err != nil {
		return nil, err
	}
	// Take the own seat's keymap for the virtual keyboard. This uses the same wl_keyboard as capturing
	// (installHandlers sets its real keymap handler afterwards): a second one would receive every keymap change too,
	// and go-wayland passes on only one descriptor per read, so the second one would stay open.
	if b.kb, err = b.seat.GetKeyboard(); err != nil {
		return nil, err
	}
	kmFd, kmSize, kmFmt := -1, uint32(0), uint32(0)
	b.kb.SetKeymapHandler(func(e client.KeyboardKeymapEvent) {
		if kmFd >= 0 {
			unix.Close(kmFd)
		}
		kmFd, kmSize, kmFmt = e.Fd, e.Size, e.Format
	})
	if err := s.Roundtrip(); err != nil {
		return nil, err
	}
	if err := s.Roundtrip(); err != nil {
		return nil, err
	}
	if kmFd < 0 {
		return nil, errors.New("Wayland: the seat provides no keymap")
	}
	b.ownKm, b.kmFmt = readKeymap(kmFd, kmSize), kmFmt
	b.sentKm = b.ownKm
	if b.vk, err = vkm.CreateVirtualKeyboard(b.seat); err != nil {
		unix.Close(kmFd)
		return nil, err
	}
	err = b.vk.Keymap(kmFmt, kmFd, kmSize)
	unix.Close(kmFd) // the compositor has its own copy after sending
	if err != nil {
		return nil, err
	}
	rel, err := rm.GetRelativePointer(mustPointer(b))
	if err != nil {
		return nil, err
	}
	b.installHandlers(rel)
	b.trackOutputs() // every edge is on the outermost monitor of its side, also after plugging and unplugging
	if err := s.Roundtrip(); err != nil {
		return nil, err
	}
	b.started = true
	go func() {
		err := s.Loop()
		s.Mu.Lock()
		defer s.Mu.Unlock()
		if !b.closed {
			if b.grabbed != nil && !b.lost {
				b.lost = true
				b.emit(input.Event{Kind: input.Lost})
			}
			b.closed = true
			close(b.events)
		}
		_ = err
	}()
	return b, nil
}

func mustPointer(b *Backend) *client.Pointer {
	b.ptr, _ = b.seat.GetPointer()
	return b.ptr
}

func (b *Backend) now() uint32 { return uint32(time.Since(b.t0).Milliseconds()) }

// emit puts an event into the queue; callers hold Mu. If the queue is full, the event is lost.
func (b *Backend) emit(e input.Event) {
	if b.closed {
		return
	}
	select {
	case b.events <- e:
	default:
		b.dropped.Add(1)
	}
}

// Dropped counts events that were lost because the core read too slowly.
func (b *Backend) Dropped() int64 { return b.dropped.Load() }

func (b *Backend) installHandlers(rel *relptr.RelativePointer) {
	b.ptr.SetEnterHandler(func(e client.PointerEnterEvent) {
		st := b.stripOf(e.Surface)
		if st == nil || b.grabbed != nil || st.kind == input.EdgeOff {
			return
		}
		frac := b.fracAt(st, e.SurfaceX, e.SurfaceY)
		if st.kind == input.EdgeGrab {
			b.grab(st, e.Serial)
		}
		b.emit(input.Event{Kind: input.Cross, Side: st.side, Frac: frac, Watch: st.kind == input.EdgeWatch})
	})
	rel.SetRelativeMotionHandler(func(e relptr.RelativePointerRelativeMotionEvent) {
		if b.grabbed != nil {
			b.emit(input.Event{Kind: input.Move, DX: e.DxUnaccel, DY: e.DyUnaccel})
		}
	})
	b.ptr.SetButtonHandler(func(e client.PointerButtonEvent) {
		if b.grabbed != nil {
			b.emit(input.Event{Kind: input.Button, Code: e.Button, State: e.State})
		}
	})
	b.ptr.SetAxisHandler(func(e client.PointerAxisEvent) {
		if b.grabbed != nil {
			b.emit(input.Event{Kind: input.Axis, AxisID: e.Axis, Value: e.Value})
		}
	})
	b.kb.SetKeyHandler(func(e client.KeyboardKeyEvent) {
		if b.grabbed != nil {
			b.emit(input.Event{Kind: input.Key, Code: e.Key, State: e.State})
		}
	})
	b.kb.SetModifiersHandler(func(e client.KeyboardModifiersEvent) {
		if b.grabbed != nil {
			b.emit(input.Event{Kind: input.Mods, Mods: [4]uint32{e.ModsDepressed, e.ModsLatched, e.ModsLocked, e.Group}})
		}
	})
	// Keyboard focus: when it arrives, the backend re-requests the pointer lock if it is missing (Sway activates it
	// only with focus). When it leaves, the compositor has lockGrace to give it back.
	b.kb.SetEnterHandler(func(client.KeyboardEnterEvent) {
		if b.grabbed == nil {
			return
		}
		b.kbIn = true
		if !b.ptrIn {
			b.relock()
		}
	})
	b.kb.SetLeaveHandler(func(client.KeyboardLeaveEvent) {
		if b.grabbed != nil {
			b.kbIn = false
			b.watch()
		}
	})
	// If the own keymap changes (configuration reloaded), the next visit sends the new one. But the compositor also
	// reports the keymap we gave the virtual keyboard ourselves: while a foreign one is in effect, no report counts as
	// the own one.
	b.kb.SetKeymapHandler(func(e client.KeyboardKeymapEvent) {
		if km := readKeymap(e.Fd, e.Size); km != nil && !b.foreign {
			b.ownKm, b.kmFmt = km, e.Format
		}
		unix.Close(e.Fd)
	})
}

// readKeymap reads the XKB text from the compositor's file descriptor; nil if that fails.
func readKeymap(fd int, size uint32) []byte {
	if fd < 0 || size == 0 || size > 4<<20 {
		return nil
	}
	m, err := unix.Mmap(fd, 0, int(size), unix.PROT_READ, unix.MAP_PRIVATE)
	if err != nil {
		return nil
	}
	defer unix.Munmap(m)
	km := append([]byte(nil), m...)
	for len(km) > 0 && km[len(km)-1] == 0 {
		km = km[:len(km)-1]
	}
	return km
}

// Keymap see input.Keymapper.
func (b *Backend) Keymap() []byte {
	b.s.Mu.Lock()
	defer b.s.Mu.Unlock()
	return b.ownKm
}

// UseKeymap see input.Keymapper: gives the virtual keyboard another keymap (nil: the own one). A foreign keymap goes
// to the compositor only after checkForeignKeymap; if it fails, the previous one stays and the connection to the
// compositor lives on. If it equals the own one or the one already in use, nothing is sent; the one checked last is
// not checked again.
func (b *Backend) UseKeymap(km []byte) error {
	b.s.Mu.Lock()
	own, vetted := b.ownKm, b.vetted
	b.s.Mu.Unlock()
	if km != nil && bytes.Equal(km, own) {
		km = nil // same keymap as here: nothing to translate
	}
	if km != nil && !bytes.Equal(km, vetted) { // without Mu: xkbcli may take a while, the event loop keeps running
		if err := checkForeignKeymap(km); err != nil {
			return fmt.Errorf("Wayland: %w", err)
		}
		km = append([]byte(nil), km...) // own copy: the caller may change theirs
		b.s.Mu.Lock()
		b.vetted = km
		b.s.Mu.Unlock()
	}
	b.s.Mu.Lock()
	defer b.s.Mu.Unlock()
	if b.closed {
		return errors.New("Wayland: connection closed")
	}
	b.foreign = km != nil
	if km == nil {
		km = b.ownKm
	}
	if km == nil {
		return errors.New("Wayland: no own keymap known")
	}
	if bytes.Equal(km, b.sentKm) {
		return nil
	}
	fd, err := unix.MemfdCreate("seamwalk-keymap", unix.MFD_CLOEXEC)
	if err != nil {
		return err
	}
	defer unix.Close(fd) // the compositor has its own copy after sending
	data := append(append([]byte(nil), km...), 0)
	if _, err := unix.Write(fd, data); err != nil {
		return err
	}
	if err := b.vk.Keymap(b.kmFmt, fd, uint32(len(data))); err != nil {
		return err
	}
	b.sentKm = data[:len(km)]
	return nil
}

// markLost reports once per lock that the compositor ended the capture.
func (b *Backend) markLost() {
	if b.grabbed != nil && !b.lost {
		b.lost = true
		b.emit(input.Event{Kind: input.Lost})
	}
}

func (b *Backend) stripOf(sf *client.Surface) *strip {
	if sf == nil {
		return nil
	}
	for _, st := range b.strips {
		if st.surf.ID() == sf.ID() {
			return st
		}
	}
	return nil
}

func (b *Backend) fracAt(st *strip, x, y float64) float64 {
	var f float64
	switch st.side {
	case input.Left, input.Right:
		if st.h > 0 {
			f = y / float64(st.h)
		}
	default:
		if st.w > 0 {
			f = x / float64(st.w)
		}
	}
	return clamp01(f)
}

func clamp01(f float64) float64 {
	if f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}

// grab locks the pointer on the strip and requests the keyboard exclusively. Mu held.
func (b *Backend) grab(st *strip, serial uint32) {
	b.ptr.SetCursor(serial, nil, 0, 0) // cursor image off
	b.grabbed, b.lost, b.kbIn, b.ptrIn, b.retried = st, false, false, false, false
	b.gen++
	if err := b.lockOn(st); err != nil {
		b.grabbed = nil
		b.emit(input.Event{Kind: input.Lost})
		return
	}
	b.watch() // without lock and focus within lockGrace: Lost
	st.ls.SetKeyboardInteractivity(1)
	if b.inh != nil {
		if ih, err := b.inh.InhibitShortcuts(st.surf, b.seat); err == nil {
			b.inhibit = ih
		}
	}
	st.surf.Commit()
}

// lockOn requests the pointer lock on the strip. Mu held.
func (b *Backend) lockOn(st *strip) error {
	lk, err := b.pc.LockPointer(st.surf, b.ptr, nil, uint32(constraints.PointerConstraintsLifetimePersistent))
	if err != nil {
		return err
	}
	lk.SetLockedHandler(func(constraints.LockedPointerLockedEvent) {
		if b.locked == lk {
			b.ptrIn = true
		}
	})
	lk.SetUnlockedHandler(func(constraints.LockedPointerUnlockedEvent) {
		if b.locked == lk && b.grabbed != nil {
			b.ptrIn = false
			b.watch()
		}
	})
	b.locked = lk
	return nil
}

// relock replaces the pointer lock with a new one (taken again after it was withdrawn or after late keyboard focus). Mu held.
func (b *Backend) relock() {
	if b.grabbed == nil {
		return
	}
	if b.locked != nil {
		b.locked.Destroy()
		b.locked = nil
	}
	if err := b.lockOn(b.grabbed); err != nil {
		b.markLost()
		return
	}
	b.grabbed.surf.Commit()
}

// watch checks after lockGrace whether this capture has pointer lock and keyboard focus (again); otherwise Lost. Mu held.
func (b *Backend) watch() {
	gen := b.gen
	time.AfterFunc(lockGrace, func() {
		b.s.Mu.Lock()
		defer b.s.Mu.Unlock()
		if b.closed || b.grabbed == nil || b.gen != gen || (b.ptrIn && b.kbIn) {
			return
		}
		if b.kbIn && !b.ptrIn && !b.retried { // focus there, lock not: request it once more
			b.retried = true
			b.relock()
			b.watch()
			return
		}
		b.markLost()
	})
}

// release releases the lock and the keyboard. Mu held.
func (b *Backend) release() {
	if b.grabbed == nil {
		return
	}
	st := b.grabbed
	b.grabbed, b.lost, b.kbIn, b.ptrIn = nil, false, false, false
	b.gen++
	if b.locked != nil {
		b.locked.Destroy()
		b.locked = nil
	}
	if b.inhibit != nil {
		b.inhibit.Destroy()
		b.inhibit = nil
	}
	st.ls.SetKeyboardInteractivity(0)
	st.surf.Commit()
	if b.rebuild {
		b.rebuildStrips()
	}
}

// outputsChanged moves the strips to the monitors that are outermost now; during a capture only after the release.
// Mu held.
func (b *Backend) outputsChanged() {
	if b.grabbed != nil {
		b.rebuild = true
		return
	}
	b.rebuildStrips()
}

// rebuildStrips creates all strips anew (same kind), for example when their monitor was unplugged. Mu held.
func (b *Backend) rebuildStrips() {
	b.rebuild = false
	if b.closed {
		return
	}
	for side, st := range b.strips {
		b.destroy(st)
		ns, err := b.create(side, st.kind)
		if err != nil {
			delete(b.strips, side)
			continue
		}
		b.strips[side] = ns
	}
}

// SetEdges creates and removes strips.
func (b *Backend) SetEdges(kinds map[input.Side]input.EdgeKind) error {
	b.s.Mu.Lock()
	defer b.s.Mu.Unlock()
	if b.closed {
		return errors.New("Wayland: connection closed")
	}
	for _, side := range []input.Side{input.Left, input.Right, input.Top, input.Bottom} {
		kind := kinds[side]
		st := b.strips[side]
		switch {
		case kind == input.EdgeOff && st != nil:
			if b.grabbed == st {
				b.release()
			}
			b.destroy(st)
			delete(b.strips, side)
		case kind != input.EdgeOff && st == nil:
			ns, err := b.create(side, kind)
			if err != nil {
				return err
			}
			b.strips[side] = ns
		case st != nil:
			st.kind = kind
		}
	}
	return nil
}

func (b *Backend) create(side input.Side, kind input.EdgeKind) (*strip, error) {
	surf, err := b.comp.CreateSurface()
	if err != nil {
		return nil, err
	}
	var out *client.Output // nil: the compositor picks (reliably right only with one monitor)
	if o := OuterOutput(side, b.outs); o != nil {
		out = o.out
	}
	ls, err := b.ls.GetLayerSurface(surf, out, uint32(layershell.LayerShellLayerOverlay), "seamwalk-"+side.String())
	if err != nil {
		return nil, err
	}
	st := &strip{side: side, kind: kind, surf: surf, ls: ls, fd: -1}
	const top, bottom, left, right = 1, 2, 4, 8
	switch side {
	case input.Left:
		ls.SetSize(StripWidth, 0)
		ls.SetAnchor(top | bottom | left)
	case input.Right:
		ls.SetSize(StripWidth, 0)
		ls.SetAnchor(top | bottom | right)
	case input.Top:
		ls.SetSize(0, StripWidth)
		ls.SetAnchor(left | right | top)
	default:
		ls.SetSize(0, StripWidth)
		ls.SetAnchor(left | right | bottom)
	}
	ls.SetExclusiveZone(-1)
	ls.SetKeyboardInteractivity(0)
	// The compositor closes the strip, for example when its monitor is unplugged: create it anew.
	ls.SetClosedHandler(func(layershell.LayerSurfaceClosedEvent) {
		if b.strips[side] != st {
			return
		}
		if b.grabbed == st {
			b.markLost()
		}
		b.outputsChanged()
	})
	ls.SetConfigureHandler(func(e layershell.LayerSurfaceConfigureEvent) {
		ls.AckConfigure(e.Serial)
		if st.configured && st.w == e.Width && st.h == e.Height {
			return
		}
		st.configured, st.w, st.h = true, e.Width, e.Height
		b.attach(st)
	})
	surf.Commit()
	return st, nil
}

// attach attaches a transparent buffer the size of the strip. Mu held.
func (b *Backend) attach(st *strip) {
	if st.w == 0 || st.h == 0 {
		return
	}
	stride := int32(st.w) * 4
	size := int(stride) * int(st.h)
	fd, err := unix.MemfdCreate("seamwalk-strip", unix.MFD_CLOEXEC)
	if err != nil {
		return
	}
	if err := unix.Ftruncate(fd, int64(size)); err != nil {
		unix.Close(fd)
		return
	}
	pool, err := b.shm.CreatePool(fd, int32(size))
	if err != nil {
		unix.Close(fd)
		return
	}
	buf, err := pool.CreateBuffer(0, int32(st.w), int32(st.h), stride, uint32(client.ShmFormatArgb8888))
	if err != nil {
		unix.Close(fd)
		return
	}
	st.surf.Attach(buf, 0, 0)
	st.surf.Commit()
	b.freeBuffer(st)
	st.fd, st.pool, st.buf = fd, pool, buf
}

func (b *Backend) freeBuffer(st *strip) {
	if st.buf != nil {
		st.buf.Destroy()
	}
	if st.pool != nil {
		st.pool.Destroy()
	}
	if st.fd >= 0 {
		unix.Close(st.fd)
	}
	st.buf, st.pool, st.fd = nil, nil, -1
}

func (b *Backend) destroy(st *strip) {
	st.ls.Destroy()
	st.surf.Destroy()
	b.freeBuffer(st)
}

// Events see input.Backend.
func (b *Backend) Events() <-chan input.Event { return b.events }

// Ungrab see input.Backend.
func (b *Backend) Ungrab(side input.Side, frac float64) error {
	b.s.Mu.Lock()
	defer b.s.Mu.Unlock()
	if b.closed {
		return errors.New("Wayland: connection closed")
	}
	b.release()
	return b.warp(side, frac)
}

// Warp see input.Backend.
func (b *Backend) Warp(side input.Side, frac float64) error {
	b.s.Mu.Lock()
	defer b.s.Mu.Unlock()
	if b.closed {
		return errors.New("Wayland: connection closed")
	}
	return b.warp(side, frac)
}

func (b *Backend) warp(side input.Side, frac float64) error {
	x, y := WarpPoint(side, frac, b.outs, warpInset)
	if err := b.vp.MotionAbsolute(b.now(), x, y, 10000, 10000); err != nil {
		return err
	}
	return b.vp.Frame()
}

// Inject see input.Backend.
func (b *Backend) Inject(e input.Event) error {
	b.s.Mu.Lock()
	defer b.s.Mu.Unlock()
	if b.closed {
		return errors.New("Wayland: connection closed")
	}
	now := b.now()
	switch e.Kind {
	case input.Move:
		if err := b.vp.Motion(now, e.DX, e.DY); err != nil {
			return err
		}
		return b.vp.Frame()
	case input.Button:
		if err := b.vp.Button(now, e.Code, e.State); err != nil {
			return err
		}
		return b.vp.Frame()
	case input.Axis:
		if err := b.vp.Axis(now, e.AxisID, e.Value); err != nil {
			return err
		}
		return b.vp.Frame()
	case input.Key:
		return b.vk.Key(now, e.Code, e.State)
	case input.Mods:
		return b.vk.Modifiers(e.Mods[0], e.Mods[1], e.Mods[2], e.Mods[3])
	}
	return fmt.Errorf("Wayland: event %d cannot be injected", e.Kind)
}

// Close see input.Backend.
func (b *Backend) Close() error {
	b.s.Mu.Lock()
	defer b.s.Mu.Unlock()
	if b.closed {
		return nil
	}
	b.release()
	for side, st := range b.strips {
		b.destroy(st)
		delete(b.strips, side)
	}
	b.closed = true
	close(b.events)
	b.s.Ctx.Close()
	return nil
}
