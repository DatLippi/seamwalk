// Package wayland ist das Eingabe-Backend für Wayland-Compositoren mit den wlroots-Protokollen (Hyprland, Sway, ...).
//
// Abfangen: Ein Layer-Shell-Streifen (8 px, Overlay) liegt an der Kante. Berührt der Zeiger ihn, sperrt das Backend den
// Zeiger (zwp_pointer_constraints, persistent), liest die rohe Bewegung (zwp_relative_pointer), blendet das Zeigerbild
// aus und verlangt exklusiven Tastaturfokus für denselben Streifen.
//
// Einspielen: zwlr_virtual_pointer für Bewegung, Tasten und Scrollen, zwp_virtual_keyboard für Tasten und Modifier.
// Die Keymap für die virtuelle Tastatur stammt vom eigenen Seat, damit rohe evdev-Codes richtig gedeutet werden.
//
// Alle Aufrufe und Handler laufen unter wl.Session.Mu (siehe dort).
package wayland

import (
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"time"

	"github.com/lippistudio/seamwalk/internal/input"
	"github.com/lippistudio/seamwalk/internal/input/wayland/proto/inhibit"
	"github.com/lippistudio/seamwalk/internal/input/wayland/proto/layershell"
	"github.com/lippistudio/seamwalk/internal/input/wayland/proto/vkbd"
	"github.com/lippistudio/seamwalk/internal/input/wayland/proto/vpointer"
	"github.com/lippistudio/seamwalk/internal/input/wayland/wl"

	"github.com/rajveermalviya/go-wayland/wayland/client"
	constraints "github.com/rajveermalviya/go-wayland/wayland/unstable/pointer-constraints-v1"
	relptr "github.com/rajveermalviya/go-wayland/wayland/unstable/relative-pointer-v1"
	"golang.org/x/sys/unix"
)

// StripWidth ist die Breite des Randstreifens in Pixeln. 1 px reicht nicht: Der Zeiger kommt nur bis Breite-3.
const StripWidth = 8

// warpInset ist der Abstand vom Rand beim Eintritt, in Zehntausendsteln der Bildschirmgröße (1,5 %): knapp außerhalb des Streifens.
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

// Outputs nennt die erkannten Monitore (Name, logische Größe); leer, wenn der Compositor xdg-output nicht anbietet.
func (b *Backend) Outputs() []Output {
	b.s.Mu.Lock()
	defer b.s.Mu.Unlock()
	var r []Output
	for _, o := range b.outs {
		r = append(r, *o)
	}
	return r
}

// Backend implementiert input.Backend für Wayland.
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

	outs    []*Output // Monitore mit Lage; leer, wenn der Compositor xdg-output nicht anbietet
	strips  map[input.Side]*strip
	grabbed *strip
	locked  *constraints.LockedPointer
	inh     *inhibit.KeyboardShortcutsInhibitManager // darf nil sein: nicht jeder Compositor bietet es an
	inhibit *inhibit.KeyboardShortcutsInhibitor      // solange abgefangen wird, gehören Tastenkürzel dem Streifen
	lost    bool                                     // Lost für diese Sperre schon gemeldet

	t0      time.Time
	dropped atomic.Int64
}

var _ input.Backend = (*Backend)(nil)

// Available sagt, ob eine Wayland-Sitzung läuft.
func Available() bool {
	return os.Getenv("WAYLAND_DISPLAY") != "" && os.Getenv("XDG_RUNTIME_DIR") != ""
}

// Open verbindet sich mit dem Compositor und prüft, dass alle nötigen Protokolle da sind.
func Open() (*Backend, error) {
	s, err := wl.Connect()
	if err != nil {
		return nil, fmt.Errorf("Wayland: %w", err)
	}
	b := &Backend{s: s, events: make(chan input.Event, 4096), strips: map[input.Side]*strip{}, t0: time.Now()}
	bind := func(iface string, v uint32, mk func(*client.Context) client.Proxy) (client.Proxy, error) {
		p, err := s.Bind(iface, v, mk)
		if err != nil {
			return nil, fmt.Errorf("%w (dieser Compositor eignet sich nicht für das Abfangen)", err)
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
	if s.Has(ShortcutsInhibit) { // ohne ihn lösen die Tastenkürzel des Desktops auch beim Weitergeben aus
		if ip, err := s.Bind(ShortcutsInhibit, 1, func(c *client.Context) client.Proxy { return inhibit.NewKeyboardShortcutsInhibitManager(c) }); err == nil {
			b.inh = ip.(*inhibit.KeyboardShortcutsInhibitManager)
		}
	}

	if b.vp, err = vpm.CreateVirtualPointer(b.seat); err != nil {
		return nil, err
	}
	// Keymap des eigenen Seats für die virtuelle Tastatur übernehmen.
	rk, err := b.seat.GetKeyboard()
	if err != nil {
		return nil, err
	}
	kmFd, kmSize, kmFmt := -1, uint32(0), uint32(0)
	rk.SetKeymapHandler(func(e client.KeyboardKeymapEvent) { kmFd, kmSize, kmFmt = e.Fd, e.Size, e.Format })
	if err := s.Roundtrip(); err != nil {
		return nil, err
	}
	if err := s.Roundtrip(); err != nil {
		return nil, err
	}
	if kmFd < 0 {
		return nil, errors.New("Wayland: der Seat liefert keine Tastaturbelegung")
	}
	if b.vk, err = vkm.CreateVirtualKeyboard(b.seat); err != nil {
		return nil, err
	}
	if err := b.vk.Keymap(kmFmt, kmFd, kmSize); err != nil {
		return nil, err
	}
	rel, err := rm.GetRelativePointer(mustPointer(b))
	if err != nil {
		return nil, err
	}
	b.kb, err = b.seat.GetKeyboard()
	if err != nil {
		return nil, err
	}
	b.installHandlers(rel)
	b.outs = discoverOutputs(s) // jede Kante liegt am äußersten Monitor dieser Seite
	if err := s.Roundtrip(); err != nil {
		return nil, err
	}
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

// emit legt ein Ereignis in die Warteschlange; Aufrufer halten Mu. Ist sie voll, geht das Ereignis verloren.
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

// Dropped zählt Ereignisse, die verloren gingen, weil der Kern zu langsam las.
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
		b.emit(input.Event{Kind: input.Cross, Side: st.side, Frac: frac})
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
	b.kb.SetLeaveHandler(func(client.KeyboardLeaveEvent) { b.markLost() })
}

// markLost meldet einmal je Sperre, dass der Compositor das Abfangen beendet hat.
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

// grab sperrt den Zeiger auf dem Streifen und fordert die Tastatur exklusiv an. Mu gehalten.
func (b *Backend) grab(st *strip, serial uint32) {
	b.ptr.SetCursor(serial, nil, 0, 0) // Zeigerbild aus
	lk, err := b.pc.LockPointer(st.surf, b.ptr, nil, uint32(constraints.PointerConstraintsLifetimePersistent))
	if err != nil {
		b.emit(input.Event{Kind: input.Lost})
		return
	}
	lk.SetUnlockedHandler(func(constraints.LockedPointerUnlockedEvent) { b.markLost() })
	b.locked, b.grabbed, b.lost = lk, st, false
	st.ls.SetKeyboardInteractivity(1)
	if b.inh != nil {
		if ih, err := b.inh.InhibitShortcuts(st.surf, b.seat); err == nil {
			b.inhibit = ih
		}
	}
	st.surf.Commit()
}

// release gibt Sperre und Tastatur frei. Mu gehalten.
func (b *Backend) release() {
	if b.grabbed == nil {
		return
	}
	st := b.grabbed
	b.grabbed, b.lost = nil, false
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
}

// SetEdges legt Streifen an und entfernt sie.
func (b *Backend) SetEdges(kinds map[input.Side]input.EdgeKind) error {
	b.s.Mu.Lock()
	defer b.s.Mu.Unlock()
	if b.closed {
		return errors.New("Wayland: Verbindung geschlossen")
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
	var out *client.Output // nil: der Compositor wählt (nur mit einem Monitor sicher richtig)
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

// attach hängt einen durchsichtigen Puffer in der Größe des Streifens an. Mu gehalten.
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

// Events siehe input.Backend.
func (b *Backend) Events() <-chan input.Event { return b.events }

// Ungrab siehe input.Backend.
func (b *Backend) Ungrab(side input.Side, frac float64) error {
	b.s.Mu.Lock()
	defer b.s.Mu.Unlock()
	if b.closed {
		return errors.New("Wayland: Verbindung geschlossen")
	}
	b.release()
	return b.warp(side, frac)
}

// Warp siehe input.Backend.
func (b *Backend) Warp(side input.Side, frac float64) error {
	b.s.Mu.Lock()
	defer b.s.Mu.Unlock()
	if b.closed {
		return errors.New("Wayland: Verbindung geschlossen")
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

// Inject siehe input.Backend.
func (b *Backend) Inject(e input.Event) error {
	b.s.Mu.Lock()
	defer b.s.Mu.Unlock()
	if b.closed {
		return errors.New("Wayland: Verbindung geschlossen")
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
	return fmt.Errorf("Wayland: Ereignis %d lässt sich nicht einspielen", e.Kind)
}

// Close siehe input.Backend.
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
