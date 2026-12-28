package visit

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/wire"
)

// rig: machine A (left) and B (right); A has B as its neighbor on the right, B has A on the left.
type rig struct {
	mu         sync.Mutex
	a, b       *input.Fake
	ca, cb     *Controller
	open       map[input.Side]bool // edges A has open
	dialErr    error
	hang       bool // Dial returns a line that never takes anything
	cancel     context.CancelFunc
	acceptDone sync.WaitGroup
}

func newRig(t *testing.T) *rig { return newRigEsc(t, true) }

func newRigEsc(t *testing.T, esc bool) *rig { return newRigOpt(t, esc, false) }

// newRigOpt: keymap = B takes the keymap (ping "keymap=yes"), A sends it along.
func newRigOpt(t *testing.T, esc, keymap bool) *rig {
	t.Helper()
	r := &rig{a: input.NewFake(), b: input.NewFake(), open: map[input.Side]bool{input.Right: true}}
	r.cb = New(Config{
		Backend:   r.b,
		Neighbors: func() map[input.Side]string { return map[input.Side]string{input.Left: "a"} },
		Allowed:   func(input.Side) bool { return true },
	})
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.ca = New(Config{
		Backend:   r.a,
		Neighbors: func() map[input.Side]string { return map[input.Side]string{input.Right: "b"} },
		Allowed: func(s input.Side) bool {
			r.mu.Lock()
			defer r.mu.Unlock()
			return r.open[s]
		},
		Dial: func(_ context.Context, name string) (net.Conn, error) {
			r.mu.Lock()
			err, hang := r.dialErr, r.hang
			r.mu.Unlock()
			if err != nil {
				return nil, err
			}
			if hang {
				return newHangConn(), nil
			}
			c1, c2 := net.Pipe()
			r.acceptDone.Add(1)
			go func() { defer r.acceptDone.Done(); r.cb.Accept(ctx, "a", c2) }()
			return c1, nil
		},
		ReleaseKey: 70,
		ReleaseEsc: esc,
		SendKeymap: func(peer string) bool { return keymap && peer == "b" },
	})
	go r.ca.Run(ctx)
	go r.cb.Run(ctx)
	t.Cleanup(func() { cancel(); r.a.Close(); r.b.Close() })
	return r
}

func (r *rig) setOpen(side input.Side, v bool) {
	r.mu.Lock()
	r.open[side] = v
	r.mu.Unlock()
}

func (r *rig) setDialErr(err error) {
	r.mu.Lock()
	r.dialErr = err
	r.mu.Unlock()
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out: %s", what)
}

func edges(f *input.Fake) map[input.Side]input.EdgeKind {
	inj, _, _ := f.Snapshot()
	_ = inj
	return snapshotEdges(f)
}

func snapshotEdges(f *input.Fake) map[input.Side]input.EdgeKind {
	f2 := map[input.Side]input.EdgeKind{}
	f.Lock()
	for k, v := range f.Edges {
		f2[k] = v
	}
	f.Unlock()
	return f2
}

func TestVisitThereAndBack(t *testing.T) {
	r := newRig(t)
	waitFor(t, "A sets the strip on the right", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.3})
	waitFor(t, "B puts the pointer at the left edge", func() bool { _, w, _ := r.b.Snapshot(); return len(w) == 1 })
	_, w, _ := r.b.Snapshot()
	if w[0].Side != input.Left || w[0].Frac != 0.3 {
		t.Fatalf("Warp %+v", w[0])
	}
	waitFor(t, "B watches the left edge", func() bool { return edges(r.b)[input.Left] == input.EdgeWatch })
	if s := r.ca.State(); s.SendingTo != "b" || s.Via != input.Right {
		t.Fatalf("A: %+v", s)
	}
	if s := r.cb.State(); s.ReceivingFrom != "a" || s.Entry != input.Left {
		t.Fatalf("B: %+v", s)
	}
	r.a.Push(input.Event{Kind: input.Move, DX: 5, DY: -1})
	r.a.Push(input.Event{Kind: input.Key, Code: 30, State: 1})
	waitFor(t, "B injects", func() bool { inj, _, _ := r.b.Snapshot(); return len(inj) == 2 })
	inj, _, _ := r.b.Snapshot()
	if inj[0].Kind != input.Move || inj[0].DX != 5 || inj[1].Kind != input.Key || inj[1].Code != 30 {
		t.Fatalf("injected %+v", inj)
	}
	// Way back: the pointer reaches B's left edge at 60 %.
	r.b.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.6})
	waitFor(t, "A releases", func() bool { _, _, u := r.a.Snapshot(); return len(u) == 1 })
	_, _, u := r.a.Snapshot()
	if u[0].Side != input.Right || u[0].Frac != 0.6 {
		t.Fatalf("Ungrab %+v", u[0])
	}
	waitFor(t, "both free again", func() bool { return r.ca.State().SendingTo == "" && r.cb.State().ReceivingFrom == "" })
	// Key 30 was still down: B released it.
	waitFor(t, "B releases the stuck key", func() bool {
		inj, _, _ := r.b.Snapshot()
		for _, e := range inj {
			if e.Kind == input.Key && e.Code == 30 && e.State == 0 {
				return true
			}
		}
		return false
	})
	waitFor(t, "B without a watch strip", func() bool { return len(edges(r.b)) == 1 && edges(r.b)[input.Left] == input.EdgeGrab })
}

func TestClosedEdgeSendsNothing(t *testing.T) {
	r := newRig(t)
	r.setOpen(input.Right, false)
	r.ca.Refresh()
	waitFor(t, "no strip", func() bool { return edges(r.a)[input.Right] == input.EdgeOff })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5}) // race: the strip was still there
	waitFor(t, "released at once", func() bool { _, _, u := r.a.Snapshot(); return len(u) == 1 })
	if _, w, _ := r.b.Snapshot(); len(w) != 0 {
		t.Fatal("B was visited although the edge was closed")
	}
}

func TestDialFailureReleasesAtOnce(t *testing.T) {
	r := newRig(t)
	r.setDialErr(errors.New("machine off"))
	waitFor(t, "strip", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.4})
	waitFor(t, "released", func() bool { _, _, u := r.a.Snapshot(); return len(u) == 1 })
	if s := r.ca.State(); s.SendingTo != "" {
		t.Fatalf("A is stuck: %+v", s)
	}
}

func TestEmergencyKeyEndsVisit(t *testing.T) {
	r := newRig(t)
	waitFor(t, "strip", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.2})
	waitFor(t, "visit running", func() bool { return r.cb.State().ReceivingFrom == "a" })
	r.a.Push(input.Event{Kind: input.Key, Code: 70, State: 1})
	waitFor(t, "A releases", func() bool { _, _, u := r.a.Snapshot(); return len(u) == 1 })
	waitFor(t, "B ends", func() bool { return r.cb.State().ReceivingFrom == "" })
	inj, _, _ := r.b.Snapshot()
	for _, e := range inj {
		if e.Kind == input.Key && e.Code == 70 {
			t.Fatal("the brake key was passed on")
		}
	}
}

func TestLostGrabEndsVisit(t *testing.T) {
	r := newRig(t)
	waitFor(t, "strip", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.2})
	waitFor(t, "visit", func() bool { return r.cb.State().ReceivingFrom == "a" })
	r.a.Push(input.Event{Kind: input.Lost})
	waitFor(t, "B ends", func() bool { return r.cb.State().ReceivingFrom == "" })
	if r.ca.State().SendingTo != "" {
		t.Fatal("A is still sending")
	}
}

func TestVisitorAtWrongEdgeIsRefused(t *testing.T) {
	r := newRig(t)
	c1, c2 := net.Pipe()
	done := make(chan struct{})
	// "x" is at no edge of B (not arranged): no entry, whatever edge it names.
	go func() { r.cb.Accept(context.Background(), "x", c2); close(done) }()
	go func() {
		defer c1.Close()
		c1.Write([]byte{0, 10, 6, byte(input.Left), 0, 0, 0, 0, 0, 0, 0, 0})
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Accept hangs")
	}
	if _, w, _ := r.b.Snapshot(); len(w) != 0 {
		t.Fatal("B placed the pointer for an unauthorized machine")
	}
}

// The receiver picks the entry edge from its own layout (across a corner it differs from the sender's opposite
// side): "a" names right but is left of B, so the pointer comes in on the left.
func TestVisitorEntersAtOwnArrangedEdge(t *testing.T) {
	r := newRig(t)
	c1, c2 := net.Pipe()
	go r.cb.Accept(context.Background(), "a", c2)
	go func() {
		c1.Write([]byte{0, 10, 6, byte(input.Right), 0, 0, 0, 0, 0, 0, 0, 0})
	}()
	t.Cleanup(func() { c1.Close() })
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, w, _ := r.b.Snapshot(); len(w) > 0 {
			if w[0].Side != input.Left {
				t.Fatalf("pointer placed at %v, expected left (own layout)", w[0].Side)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("B did not place the pointer")
}

// hangConn takes nothing and returns nothing until it is closed (frozen line).
type hangConn struct {
	net.Conn
	done chan struct{}
	once sync.Once
}

func newHangConn() *hangConn                         { return &hangConn{done: make(chan struct{})} }
func (h *hangConn) Write([]byte) (int, error)        { <-h.done; return 0, net.ErrClosed }
func (h *hangConn) Read([]byte) (int, error)         { <-h.done; return 0, net.ErrClosed }
func (h *hangConn) Close() error                     { h.once.Do(func() { close(h.done) }); return nil }
func (h *hangConn) SetReadDeadline(time.Time) error  { return nil }
func (h *hangConn) SetWriteDeadline(time.Time) error { return nil }
func (h *hangConn) SetDeadline(time.Time) error      { return nil }

// If the line hangs and the queue fills up, the visit ends at once instead of blocking the event loop.
func TestFrozenLinkWithFullQueueEndsVisit(t *testing.T) {
	r := newRig(t)
	r.mu.Lock()
	r.hang = true
	r.mu.Unlock()
	waitFor(t, "strip", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.3})
	waitFor(t, "visit running", func() bool { return r.ca.State().SendingTo == "b" })
	for i := 0; i < 5000; i++ {
		r.a.Push(input.Event{Kind: input.Move, DX: 1})
	}
	r.a.Push(input.Event{Kind: input.Key, Code: 30, State: 1})
	r.a.Push(input.Event{Kind: input.Key, Code: 70, State: 1}) // emergency brake
	start := time.Now()
	waitFor(t, "A releases", func() bool { _, _, u := r.a.Snapshot(); return len(u) >= 1 })
	if d := time.Since(start); d > time.Second {
		t.Fatalf("released after %v", d)
	}
}

// Second emergency brake: three Esc within one second end the visit; two presses still go through, the third does not.
func TestTripleEscEndsVisit(t *testing.T) {
	r := newRig(t)
	waitFor(t, "strip", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.3})
	waitFor(t, "visit running", func() bool { return r.ca.State().SendingTo == "b" })
	for i := 0; i < 2; i++ {
		r.a.Push(input.Event{Kind: input.Key, Code: 1, State: 1})
		r.a.Push(input.Event{Kind: input.Key, Code: 1, State: 0})
	}
	time.Sleep(100 * time.Millisecond)
	if r.ca.State().SendingTo != "b" {
		t.Fatal("two Esc must not end the visit")
	}
	r.a.Push(input.Event{Kind: input.Key, Code: 1, State: 1})
	waitFor(t, "visit ended", func() bool { return r.ca.State().SendingTo == "" })
}

// With three Esc switched off, many Esc presses go through without ending the visit.
func TestTripleEscCanBeSwitchedOff(t *testing.T) {
	r := newRigEsc(t, false)
	waitFor(t, "strip", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.3})
	waitFor(t, "visit running", func() bool { return r.ca.State().SendingTo == "b" })
	for i := 0; i < 5; i++ {
		r.a.Push(input.Event{Kind: input.Key, Code: 1, State: 1})
		r.a.Push(input.Event{Kind: input.Key, Code: 1, State: 0})
	}
	time.Sleep(150 * time.Millisecond)
	if r.ca.State().SendingTo != "b" {
		t.Fatal("Esc ends the visit although the second emergency brake is off")
	}
}

// Chain A | B | C: if the visit of A at B ends (emergency brake on A), forwarding from B to C ends too, and A gets to B
// again afterwards (judge round 4, F1).
func TestChainEndsWhenFirstVisitEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	fa, fb, fc := input.NewFake(), input.NewFake(), input.NewFake()
	var cb, cc *Controller
	pipeTo := func(target func() *Controller, from string) func(context.Context, string) (net.Conn, error) {
		return func(_ context.Context, _ string) (net.Conn, error) {
			c1, c2 := net.Pipe()
			go target().Accept(ctx, from, c2)
			return c1, nil
		}
	}
	all := func(input.Side) bool { return true }
	ca := New(Config{Backend: fa, Allowed: all, ReleaseKey: 70,
		Neighbors: func() map[input.Side]string { return map[input.Side]string{input.Right: "b"} },
		Dial:      pipeTo(func() *Controller { return cb }, "a")})
	cb = New(Config{Backend: fb, Allowed: all,
		Neighbors: func() map[input.Side]string { return map[input.Side]string{input.Left: "a", input.Right: "c"} },
		Dial:      pipeTo(func() *Controller { return cc }, "b")})
	cc = New(Config{Backend: fc, Allowed: all,
		Neighbors: func() map[input.Side]string { return map[input.Side]string{input.Left: "b"} }})
	go ca.Run(ctx)
	go cb.Run(ctx)
	go cc.Run(ctx)
	t.Cleanup(func() { fa.Close(); fb.Close(); fc.Close() })

	waitFor(t, "strip A", func() bool { return edges(fa)[input.Right] == input.EdgeGrab })
	fa.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.4})
	waitFor(t, "B receives from A", func() bool { return cb.State().ReceivingFrom == "a" })
	waitFor(t, "strip B right", func() bool { return edges(fb)[input.Right] == input.EdgeGrab })
	fb.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.6})
	waitFor(t, "C receives from B", func() bool { return cc.State().ReceivingFrom == "b" })

	fa.Push(input.Event{Kind: input.Key, Code: 70, State: 1}) // emergency brake on A
	waitFor(t, "A released", func() bool { return ca.State().SendingTo == "" })
	waitFor(t, "B no longer sends", func() bool { s := cb.State(); return s.SendingTo == "" && s.ReceivingFrom == "" })
	waitFor(t, "C no longer receives", func() bool { return cc.State().ReceivingFrom == "" })
	// A gets to B again.
	fa.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.4})
	waitFor(t, "B receives from A again", func() bool { return cb.State().ReceivingFrom == "a" })
}

// If the visitor is unpaired, its visit ends at once: B injects nothing more and the stream is closed.
func TestDropEndsVisitOfUnpairedPeer(t *testing.T) {
	r := newRig(t)
	waitFor(t, "A sets the strip on the right", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5})
	waitFor(t, "B receives", func() bool { return r.cb.State().ReceivingFrom == "a" })
	r.cb.Drop("a", "unpaired")
	waitFor(t, "B no longer receives", func() bool { return r.cb.State().ReceivingFrom == "" })
	done := make(chan struct{})
	go func() { r.acceptDone.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("stream from a keeps running after unpairing")
	}
	before, _, _ := r.b.Snapshot()
	r.a.Push(input.Event{Kind: input.Move, DX: 5})
	time.Sleep(50 * time.Millisecond)
	if after, _, _ := r.b.Snapshot(); len(after) != len(before) {
		t.Fatal("B keeps injecting after unpairing")
	}
}

var keymapA = []byte("xkb_keymap {\n\txkb_symbols \"pc+us+inet(evdev)\" { key <RALT> { [ Alt_R, Meta_R ] }; };\n};\n")

func TestKeymapTravelsWithVisitAndIsResetAfter(t *testing.T) {
	r := newRigOpt(t, true, true)
	r.a.Lock()
	r.a.Own = keymapA
	r.a.Unlock()
	waitFor(t, "A sets the strip on the right", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5})
	r.a.Push(input.Event{Kind: input.Key, Code: 100, State: 1}) // AltGr or Alt_R: only after the keymap
	waitFor(t, "B injects the key", func() bool { inj, _, _ := r.b.Snapshot(); return len(inj) == 1 })
	used := r.b.Keymaps()
	if len(used) != 1 || string(used[0]) != string(keymapA) {
		t.Fatalf("B did not take the keymap of A before the key: %d calls", len(used))
	}
	r.b.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.5})
	waitFor(t, "B restores its own keymap", func() bool {
		u := r.b.Keymaps()
		return len(u) == 2 && u[1] == nil
	})
}

func TestNoKeymapForOldReceiver(t *testing.T) {
	r := newRigOpt(t, true, false) // B does not report "keymap=yes"
	r.a.Lock()
	r.a.Own = keymapA
	r.a.Unlock()
	waitFor(t, "A sets the strip on the right", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5})
	r.a.Push(input.Event{Kind: input.Key, Code: 30, State: 1})
	waitFor(t, "B injects the key", func() bool { inj, _, _ := r.b.Snapshot(); return len(inj) == 1 })
	if u := r.b.Keymaps(); len(u) != 0 {
		t.Fatalf("keymap sent to a receiver without \"keymap=yes\": %d", len(u))
	}
}

// Three machines: A (with a keymap) visits B, then C (without a keymap) replaces the visit. C types with B's own
// keymap, not with that of A, and after the end it stays.
func TestReplacingVisitWithoutKeymapRestoresOwn(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	fb := input.NewFake()
	t.Cleanup(func() { fb.Close() })
	cb := New(Config{Backend: fb, Allowed: func(input.Side) bool { return true },
		Neighbors: func() map[input.Side]string { return map[input.Side]string{input.Left: "a", input.Right: "c"} }})
	visit := func(from string, side input.Side, km []byte) net.Conn {
		c1, c2 := net.Pipe()
		go cb.Accept(ctx, from, c2)
		go func() { // read pings from B so writing does not hang
			for {
				if _, err := wire.Read(c1); err != nil {
					return
				}
			}
		}()
		if err := wire.Write(c1, wire.Frame{Type: wire.TEnter, Event: input.Event{Side: side, Frac: 0.5}}); err != nil {
			t.Fatal(err)
		}
		if km != nil {
			fs, err := wire.KeymapFrames(km)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range fs {
				if err := wire.Write(c1, f); err != nil {
					t.Fatal(err)
				}
			}
		}
		return c1
	}
	ca := visit("a", input.Left, keymapA)
	defer ca.Close()
	waitFor(t, "B applies the keymap of A", func() bool { return len(fb.Keymaps()) == 1 })
	cc := visit("c", input.Right, nil)
	waitFor(t, "B receives from C", func() bool { return cb.State().ReceivingFrom == "c" })
	// While C is still visiting (not only when the visit runs out after deadAfter).
	waitFor(t, "B takes its own keymap for C", func() bool {
		u := fb.Keymaps()
		return len(u) == 2 && u[1] == nil && cb.State().ReceivingFrom == "c"
	})
	late := func() { // the last frame of A's keymap was already read when C took over
		fs, _ := wire.KeymapFrames(keymapA)
		r := &receiver{peer: "a"}
		for _, f := range fs {
			cb.takeKeymap(r, f)
		}
	}
	late()
	cc.Close()
	waitFor(t, "visit of C ended", func() bool { return cb.State().ReceivingFrom == "" })
	late()
	time.Sleep(50 * time.Millisecond)
	if u := fb.Keymaps(); len(u) != 2 {
		t.Fatalf("switched once more after the end: %d calls", len(u))
	}
}

// One keymap per visit, and only right after the entry: a second keymap, one after the first input frame and one
// after a dropped one do not reach the backend (otherwise the compositor compiles any number of times).
func TestOnlyOneKeymapPerVisitRightAfterEnter(t *testing.T) {
	keymapB := []byte("xkb_keymap {\n\txkb_symbols \"pc+de\" { key <AC01> { [ a, A ] }; };\n};\n")
	frames := func(km []byte) []wire.Frame {
		fs, err := wire.KeymapFrames(km)
		if err != nil {
			t.Fatal(err)
		}
		return fs
	}
	broken := frames(keymapB)
	broken[len(broken)-1].Event.Code++ // length does not match: dropped
	move := []wire.Frame{{Type: wire.TMove, Event: input.Event{Kind: input.Move, DX: 1}}}
	cat := func(parts ...[]wire.Frame) []wire.Frame {
		var all []wire.Frame
		for _, p := range parts {
			all = append(all, p...)
		}
		return all
	}
	for name, tc := range map[string]struct {
		frames []wire.Frame
		want   int // calls of UseKeymap
	}{
		"two keymaps":             {cat(frames(keymapA), frames(keymapB)), 1},
		"keymap after motion":     {cat(move, frames(keymapA)), 0},
		"keymap after dropped":    {cat(broken, frames(keymapA)), 0},
		"keymap after ping":       {cat([]wire.Frame{{Type: wire.TPing}}, frames(keymapA)), 0},
		"one keymap, then motion": {cat(frames(keymapA), move), 1},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			fb := input.NewFake()
			defer fb.Close()
			cb := New(Config{Backend: fb, Allowed: func(input.Side) bool { return true },
				Neighbors: func() map[input.Side]string { return map[input.Side]string{input.Left: "a"} }})
			c1, c2 := net.Pipe()
			defer c1.Close()
			go cb.Accept(ctx, "a", c2)
			go func() {
				for {
					if _, err := wire.Read(c1); err != nil {
						return
					}
				}
			}()
			all := append([]wire.Frame{{Type: wire.TEnter, Event: input.Event{Side: input.Left, Frac: 0.5}}}, tc.frames...)
			all = append(all, wire.Frame{Type: wire.TKey, Event: input.Event{Kind: input.Key, Code: 30, State: 1}})
			for _, f := range all {
				if err := wire.Write(c1, f); err != nil {
					t.Fatal(err)
				}
			}
			waitFor(t, "B injects the key", func() bool {
				inj, _, _ := fb.Snapshot()
				for _, e := range inj {
					if e.Kind == input.Key && e.Code == 30 {
						return true
					}
				}
				return false
			})
			if got := len(fb.Keymaps()); got != tc.want {
				t.Fatalf("UseKeymap called %d times, expected %d", got, tc.want)
			}
		})
	}
}

// A desktop that takes its access away (portal closed, screen locked) refuses to inject: the visit must end, otherwise
// the sender keeps a mouse that moves nothing.
func TestVisitEndsWhenInjectFails(t *testing.T) {
	r := newRig(t)
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5})
	waitFor(t, "visit", func() bool { _, w, _ := r.b.Snapshot(); return len(w) == 1 })
	r.b.SetReady("the screen is locked")
	r.a.Push(input.Event{Kind: input.Move, DX: 1})
	waitFor(t, "both ends free", func() bool { return r.ca.State().SendingTo == "" && r.cb.State().ReceivingFrom == "" })
	waitFor(t, "the mouse is back", func() bool { _, _, u := r.a.Snapshot(); return len(u) == 1 })
}

// A way back that arrives after its visit has ended is no departure: nothing is captured, so it must not start a visit
// to the neighbor.
func TestLateWayBackStartsNothing(t *testing.T) {
	r := newRig(t)
	r.b.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.5, Watch: true})
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5}) // a real visit still works
	waitFor(t, "visit", func() bool { return r.cb.State().ReceivingFrom != "" })
	if s := r.cb.State(); s.SendingTo != "" {
		t.Fatalf("state %+v", s)
	}
}

// Both cross the same edge at the same moment: B captured its own mouse for the way to A when A's visit came in. That
// capture must end, or B's mouse and keyboard stay dead for the whole visit and after it.
func TestCrossingEachOtherFreesTheCapture(t *testing.T) {
	r := newRig(t)
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5})
	waitFor(t, "visit", func() bool { return r.cb.State().ReceivingFrom == "a" })
	r.b.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.7})
	waitFor(t, "B gives its mouse back", func() bool { _, _, u := r.b.Snapshot(); return len(u) == 1 && u[0].Frac == 0.7 })
	waitFor(t, "both free", func() bool { return r.ca.State().SendingTo == "" && r.cb.State().ReceivingFrom == "" })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5})
	waitFor(t, "visit", func() bool { return r.cb.State().ReceivingFrom == "a" })
	r.b.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.6, Watch: true})
	waitFor(t, "back", func() bool { return r.cb.State().ReceivingFrom == "" })
	if _, _, u := r.b.Snapshot(); len(u) != 1 {
		t.Errorf("a way back captures nothing, but B gave back %v", u)
	}
}
