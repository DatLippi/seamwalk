// Package visit carries the pointer across the edge to a neighbor and back.
//
// A visit is a stream between two machines. The sender grabs mouse and keyboard (backend, edge in mode EdgeGrab) and
// sends the events; the receiver puts the pointer at the entry edge and injects them. The receiver has a watch strip
// at the entry edge (EdgeWatch): when the pointer reaches it, the receiver sends "return", and the sender lets go. So
// who has the mouse is kept in exactly one place: in the visit, not in two counters on two machines.
//
// The callbacks Neighbors and Allowed run under an internal lock and must not call the controller.
//
// A machine can be receiver (from A) and sender (to C) at the same time: the injected motion hits the strip toward C,
// the backend grabs it and the controller passes it on.
//
// The receiver can refuse a neighbor (Refuse): the running visit from there ends, and Accept takes no new one until
// the given time. The way back alone refuses nothing, because on the receiver the visitor's injected motion cannot be
// told apart from the own mouse.
package visit

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/wire"
)

// Timings of a visit.
const (
	pingEvery   = 500 * time.Millisecond
	deadAfter   = 2 * time.Second         // this long without a sign of life: visit over, mouse and keys back
	dialTimeout = 1500 * time.Millisecond // how long connecting may take when crossing over
	writeWait   = deadAfter               // how long a write from the receiver to the sender may hang
)

// Config connects the controller to the rest.
type Config struct {
	Backend input.Backend
	// Neighbors returns the neighbor per edge (name), as arranged.
	Neighbors func() map[input.Side]string
	// Allowed says whether the edge is open right now (edge mode including the key).
	Allowed func(side input.Side) bool
	// Dial opens the stream to the neighbor.
	Dial func(ctx context.Context, name string) (net.Conn, error)
	// Log may be nil.
	Log func(format string, args ...any)
	// Notify is called after every change of the visit state (without the lock held). May be nil.
	Notify func(State)
	// ReleaseKey is an evdev code that is not passed on while sending but ends the visit (emergency brake, when
	// something hangs over there). 0 = off.
	ReleaseKey uint32
	// ReleaseEsc: three Esc within one second end the visit too.
	ReleaseEsc bool
	// SendKeymap says whether the neighbor takes the keymap (ping "keymap=yes"). Only then does the sender send it right
	// after entry; older receivers would end the stream at the unknown frame kind. May be nil.
	SendKeymap func(peer string) bool
}

// State describes where the mouse is right now.
type State struct {
	SendingTo     string     // neighbor this mouse is being grabbed and sent to right now; "" = here
	Via           input.Side // edge it is sent across
	ReceivingFrom string     // neighbor controlling this machine right now; "" = nobody
	Entry         input.Side // edge it entered at
}

// Three Esc as the second emergency brake (evdev code and time window).
const (
	keyEsc    = 1
	escWindow = time.Second
)

type sender struct {
	side input.Side
	peer string
	conn net.Conn
	out  chan wire.Frame
	last float64     // last known share along the edge
	esc  []time.Time // times of the last Esc presses (only the input loop reads and writes them)
	once sync.Once
	done chan struct{}
}

type receiver struct {
	peer    string
	side    input.Side
	conn    net.Conn
	wmu     sync.Mutex
	kmu     sync.Mutex
	keys    map[uint32]bool
	buttons map[uint32]bool
	// ended: endReceive released the keys; under kmu. After that inject injects nothing more, otherwise a key that got
	// through between the check and the injection would stay down.
	ended bool
	once  sync.Once
	asm   wire.KeymapAssembler // only the read loop in Accept uses it
	// kmShut: the keymap of this visit is settled (applied, dropped or never came); only the read loop.
	kmShut bool
}

// Controller runs edges, visits and the return.
type Controller struct {
	cfg Config
	mu  sync.Mutex
	snd *sender
	rcv *receiver
	// kmMu orders all keymap changes; foreign: a foreign keymap is applied. Lock order: kmMu before mu.
	kmMu    sync.Mutex
	foreign bool
	// refused: neighbors whose visits are refused until the given time (Refuse); under mu.
	refused map[string]time.Time
}

// New builds a controller.
func New(cfg Config) *Controller { return &Controller{cfg: cfg} }

func (c *Controller) logf(f string, a ...any) {
	if c.cfg.Log != nil {
		c.cfg.Log(f, a...)
	}
}

func (c *Controller) notify() {
	if c.cfg.Notify != nil {
		c.cfg.Notify(c.State())
	}
}

// State returns the current state.
func (c *Controller) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	var s State
	if c.snd != nil {
		s.SendingTo, s.Via = c.snd.peer, c.snd.side
	}
	if c.rcv != nil {
		s.ReceivingFrom, s.Entry = c.rcv.peer, c.rcv.side
	}
	return s
}

// Refresh sets the edge strips anew from neighbors, edge mode and visit. Call it when one of those changes.
func (c *Controller) Refresh() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.refreshLocked()
}

func (c *Controller) refreshLocked() error {
	kinds := map[input.Side]input.EdgeKind{}
	for side := range c.cfg.Neighbors() {
		if c.cfg.Allowed == nil || c.cfg.Allowed(side) {
			kinds[side] = input.EdgeGrab
		}
	}
	if c.snd != nil { // a running grab stays at its edge
		kinds[c.snd.side] = input.EdgeGrab
	}
	if c.rcv != nil { // the way back is never locked
		kinds[c.rcv.side] = input.EdgeWatch
	}
	return c.cfg.Backend.SetEdges(kinds)
}

// Run handles the backend's events until ctx ends or the backend closes.
func (c *Controller) Run(ctx context.Context) error {
	if err := c.Refresh(); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			c.ReleaseAll("stopped")
			return nil
		case e, ok := <-c.cfg.Backend.Events():
			if !ok {
				c.ReleaseAll("input closed")
				return errors.New("input backend stopped")
			}
			c.handle(ctx, e)
		}
	}
}

func (c *Controller) handle(ctx context.Context, e input.Event) {
	switch e.Kind {
	case input.Cross:
		c.onCross(ctx, e)
	case input.Lost:
		c.mu.Lock()
		s := c.snd
		c.mu.Unlock()
		if s != nil {
			c.endSend(s, "grab ended by the desktop", s.last)
		}
	default:
		c.forward(e)
	}
}

func (c *Controller) onCross(ctx context.Context, e input.Event) {
	c.mu.Lock()
	r, s := c.rcv, c.snd
	if r != nil && e.Side == r.side {
		c.mu.Unlock()
		if !e.Watch { // left here in the same moment as the visitor came in: the capture must not stay
			c.cfg.Backend.Ungrab(e.Side, e.Frac)
		}
		c.sendReturn(r, e.Frac) // way back to the sender; never waits for the line
		return
	}
	if s != nil || e.Watch { // already on the way: ignore a second touch; the visit of this way back is over
		c.mu.Unlock()
		return
	}
	peer := c.cfg.Neighbors()[e.Side]
	allowed := c.cfg.Allowed == nil || c.cfg.Allowed(e.Side)
	c.mu.Unlock()
	if peer == "" || !allowed {
		c.cfg.Backend.Ungrab(e.Side, e.Frac)
		return
	}
	ns := &sender{side: e.Side, peer: peer, out: make(chan wire.Frame, 4096), last: e.Frac, done: make(chan struct{})}
	c.mu.Lock()
	c.snd = ns
	c.mu.Unlock()
	c.notify()
	go c.runSender(ctx, ns, e)
}

// forward passes an input event on to the neighbor.
func (c *Controller) forward(e input.Event) {
	c.mu.Lock()
	s := c.snd
	c.mu.Unlock()
	if s == nil {
		return
	}
	if e.Kind == input.Key && c.cfg.ReleaseKey != 0 && e.Code == c.cfg.ReleaseKey {
		if e.State == 1 {
			c.endSend(s, "emergency brake", s.last)
		}
		return
	}
	// Second emergency brake for keyboards without a Pause key: three Esc within one second. The first two presses
	// go through as usual, the third ends the visit.
	if e.Kind == input.Key && e.Code == keyEsc && e.State == 1 && c.cfg.ReleaseEsc {
		now := time.Now()
		s.esc = append(s.esc, now)
		for len(s.esc) > 0 && now.Sub(s.esc[0]) > escWindow {
			s.esc = s.esc[1:]
		}
		if len(s.esc) >= 3 {
			c.endSend(s, "emergency brake (three Esc)", s.last)
			return
		}
	}
	f, ok := wire.FromEvent(e)
	if !ok {
		return
	}
	select {
	case s.out <- f:
	default:
		// Stream too slow. Motion we drop; for anything else the line is stuck: end the visit, never wait for the
		// line, otherwise the brake key no longer reaches the loop.
		if e.Kind != input.Move {
			go c.endSend(s, "line stuck", s.last)
		}
	}
}

func (c *Controller) runSender(ctx context.Context, s *sender, enter input.Event) {
	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	conn, err := c.cfg.Dial(dctx, s.peer)
	if err != nil {
		c.logf("%s unreachable: %v", s.peer, err)
		c.endSend(s, "unreachable", enter.Frac)
		return
	}
	select {
	case <-s.done: // ended in the meantime (emergency brake, loss)
		conn.Close()
		return
	default:
	}
	c.mu.Lock()
	s.conn = conn
	c.mu.Unlock()
	if err := wire.Write(conn, wire.Frame{Type: wire.TEnter, Event: input.Event{Side: enter.Side.Opposite(), Frac: enter.Frac}}); err != nil {
		c.endSend(s, "entry not sent", enter.Frac)
		return
	}
	if err := c.sendKeymap(conn, s.peer); err != nil {
		c.endSend(s, "keymap not sent", enter.Frac)
		return
	}
	c.logf("pointer to %s (%s, %.0f %%)", s.peer, enter.Side, enter.Frac*100)
	go c.readSender(s, conn)
	tick := time.NewTicker(pingEvery)
	defer tick.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-ctx.Done():
			c.endSend(s, "stopped", s.last)
			return
		case <-tick.C:
			if wire.Write(conn, wire.Frame{Type: wire.TPing}) != nil {
				c.endSend(s, "connection lost", s.last)
				return
			}
		case f := <-s.out:
			if err := wire.Write(conn, f); err != nil {
				c.endSend(s, "connection lost", s.last)
				return
			}
		}
	}
}

// sendKeymap sends the own keymap if the neighbor takes it and the backend knows it. Without it, the receiver's
// keymap types over there.
func (c *Controller) sendKeymap(conn net.Conn, peer string) error {
	km, ok := c.cfg.Backend.(input.KeymapSource)
	if !ok || c.cfg.SendKeymap == nil || !c.cfg.SendKeymap(peer) {
		return nil
	}
	own := km.Keymap()
	if own == nil {
		return nil
	}
	fs, err := wire.KeymapFrames(own)
	if err != nil {
		c.logf("keymap not sent along: %v", err)
		return nil
	}
	for _, f := range fs {
		if err := wire.Write(conn, f); err != nil {
			return err
		}
	}
	return nil
}

// sideOf finds the edge name is at.
func sideOf(m map[input.Side]string, name string) (input.Side, bool) {
	for s, n := range m {
		if n == name {
			return s, true
		}
	}
	return 0, false
}

func (c *Controller) readSender(s *sender, conn net.Conn) {
	for {
		conn.SetReadDeadline(time.Now().Add(deadAfter))
		f, err := wire.Read(conn)
		if err != nil {
			c.endSend(s, "connection lost", s.last)
			return
		}
		if f.Type == wire.TReturn {
			c.endSend(s, "back", f.Event.Frac)
			return
		}
	}
}

// endSend ends the visit on the sender's side and releases mouse and keyboard on this side.
func (c *Controller) endSend(s *sender, why string, frac float64) {
	s.once.Do(func() {
		close(s.done)
		c.mu.Lock()
		if c.snd == s {
			c.snd = nil
		}
		conn := s.conn
		c.mu.Unlock()
		if conn != nil {
			conn.Close()
		}
		c.cfg.Backend.Ungrab(s.side, frac)
		c.logf("visit to %s ended: %s", s.peer, why)
		c.Refresh()
		c.notify()
	})
}

// ReleaseAll ends all visits (emergency brake, shutdown).
func (c *Controller) ReleaseAll(why string) {
	c.mu.Lock()
	s, r := c.snd, c.rcv
	c.mu.Unlock()
	if s != nil {
		c.endSend(s, why, s.last)
	}
	if r != nil {
		c.endReceive(r, why)
	}
}

// Drop ends every visit with peer, for example after unpairing: receiving from there ends at once (connection closed,
// pressed keys released), and so does sending there.
func (c *Controller) Drop(peer, why string) {
	c.mu.Lock()
	s, r := c.snd, c.rcv
	c.mu.Unlock()
	if r != nil && r.peer == peer {
		c.endReceive(r, why)
		r.conn.Close() // not only after a second: the neighbor is no longer paired
	}
	if s != nil && s.peer == peer {
		c.endSend(s, why, s.last)
	}
}

// Refuse refuses visits from peer until until and ends a running visit from there at once (connection closed, keys
// released). A time that is not in the future lifts the refusal. Returns whether a visit ended.
func (c *Controller) Refuse(peer string, until time.Time) bool {
	c.mu.Lock()
	if c.refused == nil {
		c.refused = map[string]time.Time{}
	}
	refuse := until.After(time.Now())
	if refuse {
		c.refused[peer] = until
	} else {
		delete(c.refused, peer)
	}
	r := c.rcv
	c.mu.Unlock()
	if !refuse || r == nil || r.peer != peer {
		return false
	}
	c.endReceive(r, "refused")
	r.conn.Close()
	return true
}

// RefusedUntil says until when visits from peer are refused; the zero value means: not right now.
func (c *Controller) RefusedUntil(peer string) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if until, ok := c.refused[peer]; ok && time.Now().Before(until) {
		return until
	}
	return time.Time{}
}

// Accept serves an incoming stream from from (handler for channel.Server.HandleStream).
func (c *Controller) Accept(ctx context.Context, from string, conn net.Conn) {
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(deadAfter))
	f, err := wire.Read(conn)
	if err != nil || f.Type != wire.TEnter {
		return
	}
	// Enter at the edge where this machine itself arranged the sender. The sender sends the opposite side of its exit
	// edge; across a corner (out on the left there, in at the bottom here) the own layout differs from that.
	side := f.Event.Side
	c.mu.Lock()
	if s, ok := sideOf(c.cfg.Neighbors(), from); ok {
		side = s
	}
	if c.cfg.Neighbors()[side] != from { // the neighbor does not stand at this edge
		c.mu.Unlock()
		c.logf("visit from %s refused: not at the edge %s", from, side)
		return
	}
	if until, ok := c.refused[from]; ok && time.Now().Before(until) {
		c.mu.Unlock()
		c.logf("visit from %s refused: refused here until %s", from, until.Format("15:04:05"))
		return
	}
	if c.snd != nil && c.rcv == nil { // the own mouse is away
		c.mu.Unlock()
		c.logf("visit from %s refused: the mouse is somewhere else right now", from)
		return
	}
	old := c.rcv
	r := &receiver{peer: from, side: side, conn: conn, keys: map[uint32]bool{}, buttons: map[uint32]bool{}}
	c.rcv = r
	err = c.refreshLocked()
	c.mu.Unlock()
	if old != nil {
		c.endReceive(old, "replaced")
	}
	// A new visit starts with the own keymap; if it brings one, that comes right after the entry.
	c.resetKeymap(func() bool { return true })
	if err != nil {
		c.logf("edges not set: %v", err)
	}
	if err := c.cfg.Backend.Warp(side, f.Event.Frac); err != nil {
		c.endReceive(r, "pointer not placed: "+err.Error())
		return
	}
	c.logf("pointer from %s at the %s edge (%.0f %%)", from, side, f.Event.Frac*100)
	c.notify()
	go c.pingReceiver(ctx, r)
	for {
		conn.SetReadDeadline(time.Now().Add(deadAfter))
		f, err := wire.Read(conn)
		if err != nil {
			c.endReceive(r, "connection ended")
			return
		}
		c.mu.Lock()
		current := c.rcv == r
		still := c.cfg.Neighbors()[r.side] == r.peer
		c.mu.Unlock()
		if !current {
			return
		}
		if !still { // unpaired or rearranged: the stream is no longer authorized
			c.endReceive(r, "no longer at the edge")
			return
		}
		switch f.Type {
		case wire.TMove, wire.TKey, wire.TMods, wire.TButton, wire.TAxis:
			r.kmShut = true
			if err := c.inject(r, f.Event); err != nil { // the desktop took its access away
				c.endReceive(r, "input not injected: "+err.Error())
				return
			}
		case wire.TKeymap, wire.TKeymapEnd:
			c.takeKeymap(r, f)
		default:
			r.kmShut = true
		}
	}
}

// inject injects an event of the visitor. Recording and injecting run under the same lock as the release in
// endReceive: once the visit is over nothing gets through, and what got through endReceive releases afterwards.
func (c *Controller) inject(r *receiver, e input.Event) error {
	r.kmu.Lock()
	defer r.kmu.Unlock()
	if r.ended {
		return nil
	}
	switch e.Kind {
	case input.Key:
		r.keys[e.Code] = e.State == 1
	case input.Button:
		r.buttons[e.Code] = e.State == 1
	}
	return c.cfg.Backend.Inject(e)
}

// takeKeymap collects the sender's keymap and applies it once it is complete. One keymap counts per visit, and only
// right after the entry (the sender sends it before anything else): once it is settled or another frame came first,
// further keymap frames have no effect. A broken keymap does not end the visit: then the own one types.
func (c *Controller) takeKeymap(r *receiver, f wire.Frame) {
	if r.kmShut {
		return
	}
	km, done, err := r.asm.Add(f)
	if !done && err == nil {
		return
	}
	r.kmShut = true
	if err != nil {
		c.logf("keymap from %s dropped: %v", r.peer, err)
		return
	}
	kmr, ok := c.cfg.Backend.(input.Keymapper)
	if !ok {
		return
	}
	c.kmMu.Lock()
	defer c.kmMu.Unlock()
	c.mu.Lock()
	current := c.rcv == r
	c.mu.Unlock()
	if !current { // the visit is already over or replaced: its keymap no longer counts
		return
	}
	if err := kmr.UseKeymap(km); err != nil {
		c.logf("keymap from %s not applied: %v", r.peer, err)
		return
	}
	c.foreign = true
}

// resetKeymap restores the own keymap if a foreign one is applied and when() agrees under kmMu.
func (c *Controller) resetKeymap(when func() bool) {
	kmr, ok := c.cfg.Backend.(input.Keymapper)
	if !ok {
		return
	}
	c.kmMu.Lock()
	defer c.kmMu.Unlock()
	if !c.foreign || !when() {
		return
	}
	if err := kmr.UseKeymap(nil); err != nil {
		c.logf("own keymap not restored: %v", err)
		return
	}
	c.foreign = false
}

func (c *Controller) pingReceiver(ctx context.Context, r *receiver) {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.mu.Lock()
			current := c.rcv == r
			c.mu.Unlock()
			if !current {
				return
			}
			err := c.writeReceiver(r, wire.Frame{Type: wire.TPing})
			if err != nil {
				return
			}
		}
	}
}

// writeReceiver writes a frame to the sender, with a deadline: a sender that does not read holds up the line for at
// most writeWait.
func (c *Controller) writeReceiver(r *receiver, f wire.Frame) error {
	r.wmu.Lock()
	defer r.wmu.Unlock()
	r.conn.SetWriteDeadline(time.Now().Add(writeWait))
	return wire.Write(r.conn, f)
}

// sendReturn sends the way back to the sender and ends the visit here. The write runs on the side: the Run loop never
// waits for a sender that does not read (otherwise the way back, the emergency brake and all backend events would
// stall). endReceive closes the line only after one second, so the frame arrives before that if the sender reads.
func (c *Controller) sendReturn(r *receiver, frac float64) {
	go c.writeReceiver(r, wire.Frame{Type: wire.TReturn, Event: input.Event{Side: r.side, Frac: frac}})
	c.endReceive(r, "pointer handed back")
}

func (c *Controller) endReceive(r *receiver, why string) {
	r.once.Do(func() {
		c.mu.Lock()
		if c.rcv == r {
			c.rcv = nil
		}
		next := c.snd
		c.mu.Unlock()
		// Chain A → B → C: once the visit from A is over here, forwarding to C makes no sense either, otherwise the
		// mouse would stay hooked to B and A would never get back to B.
		if next != nil {
			c.endSend(next, "predecessor gone", next.last)
		}
		// Release stuck keys and mouse buttons so nothing stays pressed over there; after that inject injects nothing more.
		r.kmu.Lock()
		r.ended = true
		for code, down := range r.keys {
			if down {
				c.cfg.Backend.Inject(input.Event{Kind: input.Key, Code: code, State: 0})
			}
		}
		for code, down := range r.buttons {
			if down {
				c.cfg.Backend.Inject(input.Event{Kind: input.Button, Code: code, State: 0})
			}
		}
		r.kmu.Unlock()
		c.cfg.Backend.Inject(input.Event{Kind: input.Mods})
		// Own keymap back when no visit runs any more. Accept resets a newer visit itself.
		c.resetKeymap(func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			return c.rcv == nil
		})
		time.AfterFunc(time.Second, func() { r.conn.Close() }) // give the sender time to read the way back
		c.logf("visit from %s ended: %s", r.peer, why)
		c.Refresh()
		c.notify()
	})
}
