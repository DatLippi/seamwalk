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

// rig: Rechner A (links) und B (rechts); A hat B als Nachbarn rechts, B hat A links.
type rig struct {
	mu         sync.Mutex
	a, b       *input.Fake
	ca, cb     *Controller
	open       map[input.Side]bool // Kantenfreigabe von A
	dialErr    error
	hang       bool // Dial liefert eine Leitung, die nie etwas annimmt
	cancel     context.CancelFunc
	acceptDone sync.WaitGroup
}

func newRig(t *testing.T) *rig { return newRigEsc(t, true) }

func newRigEsc(t *testing.T, esc bool) *rig { return newRigOpt(t, esc, false) }

// newRigOpt: keymap = B nimmt die Belegung an (Ping „belegung=ja“), A schickt sie mit.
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
	t.Fatalf("Zeitüberschreitung: %s", what)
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
	waitFor(t, "A setzt Streifen rechts", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.3})
	waitFor(t, "B setzt den Zeiger an die linke Kante", func() bool { _, w, _ := r.b.Snapshot(); return len(w) == 1 })
	_, w, _ := r.b.Snapshot()
	if w[0].Side != input.Left || w[0].Frac != 0.3 {
		t.Fatalf("Warp %+v", w[0])
	}
	waitFor(t, "B wacht an der linken Kante", func() bool { return edges(r.b)[input.Left] == input.EdgeWatch })
	if s := r.ca.State(); s.SendingTo != "b" || s.Via != input.Right {
		t.Fatalf("A: %+v", s)
	}
	if s := r.cb.State(); s.ReceivingFrom != "a" || s.Entry != input.Left {
		t.Fatalf("B: %+v", s)
	}
	r.a.Push(input.Event{Kind: input.Move, DX: 5, DY: -1})
	r.a.Push(input.Event{Kind: input.Key, Code: 30, State: 1})
	waitFor(t, "B spielt ein", func() bool { inj, _, _ := r.b.Snapshot(); return len(inj) == 2 })
	inj, _, _ := r.b.Snapshot()
	if inj[0].Kind != input.Move || inj[0].DX != 5 || inj[1].Kind != input.Key || inj[1].Code != 30 {
		t.Fatalf("eingespielt %+v", inj)
	}
	// Rückweg: Zeiger erreicht B's linke Kante bei 60 %.
	r.b.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.6})
	waitFor(t, "A gibt frei", func() bool { _, _, u := r.a.Snapshot(); return len(u) == 1 })
	_, _, u := r.a.Snapshot()
	if u[0].Side != input.Right || u[0].Frac != 0.6 {
		t.Fatalf("Ungrab %+v", u[0])
	}
	waitFor(t, "beide wieder frei", func() bool { return r.ca.State().SendingTo == "" && r.cb.State().ReceivingFrom == "" })
	// Taste 30 hing noch: B hat sie losgelassen.
	waitFor(t, "B lässt hängende Taste los", func() bool {
		inj, _, _ := r.b.Snapshot()
		for _, e := range inj {
			if e.Kind == input.Key && e.Code == 30 && e.State == 0 {
				return true
			}
		}
		return false
	})
	waitFor(t, "B ohne Wächter", func() bool { return len(edges(r.b)) == 1 && edges(r.b)[input.Left] == input.EdgeGrab })
}

func TestClosedEdgeSendsNothing(t *testing.T) {
	r := newRig(t)
	r.setOpen(input.Right, false)
	r.ca.Refresh()
	waitFor(t, "kein Streifen", func() bool { return edges(r.a)[input.Right] == input.EdgeOff })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5}) // Rennen: Streifen war noch da
	waitFor(t, "sofort frei", func() bool { _, _, u := r.a.Snapshot(); return len(u) == 1 })
	if _, w, _ := r.b.Snapshot(); len(w) != 0 {
		t.Fatal("B wurde besucht, obwohl die Kante zu war")
	}
}

func TestDialFailureReleasesAtOnce(t *testing.T) {
	r := newRig(t)
	r.setDialErr(errors.New("Rechner aus"))
	waitFor(t, "Streifen", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.4})
	waitFor(t, "frei", func() bool { _, _, u := r.a.Snapshot(); return len(u) == 1 })
	if s := r.ca.State(); s.SendingTo != "" {
		t.Fatalf("A hängt: %+v", s)
	}
}

func TestEmergencyKeyEndsVisit(t *testing.T) {
	r := newRig(t)
	waitFor(t, "Streifen", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.2})
	waitFor(t, "Besuch läuft", func() bool { return r.cb.State().ReceivingFrom == "a" })
	r.a.Push(input.Event{Kind: input.Key, Code: 70, State: 1})
	waitFor(t, "A gibt frei", func() bool { _, _, u := r.a.Snapshot(); return len(u) == 1 })
	waitFor(t, "B endet", func() bool { return r.cb.State().ReceivingFrom == "" })
	inj, _, _ := r.b.Snapshot()
	for _, e := range inj {
		if e.Kind == input.Key && e.Code == 70 {
			t.Fatal("die Notbremse-Taste wurde weitergereicht")
		}
	}
}

func TestLostGrabEndsVisit(t *testing.T) {
	r := newRig(t)
	waitFor(t, "Streifen", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.2})
	waitFor(t, "Besuch", func() bool { return r.cb.State().ReceivingFrom == "a" })
	r.a.Push(input.Event{Kind: input.Lost})
	waitFor(t, "B endet", func() bool { return r.cb.State().ReceivingFrom == "" })
	if r.ca.State().SendingTo != "" {
		t.Fatal("A sendet noch")
	}
}

func TestVisitorAtWrongEdgeIsRefused(t *testing.T) {
	r := newRig(t)
	c1, c2 := net.Pipe()
	done := make(chan struct{})
	// "x" steht an keiner Kante von B (nicht angeordnet): kein Eintritt, egal welche Kante er nennt.
	go func() { r.cb.Accept(context.Background(), "x", c2); close(done) }()
	go func() {
		defer c1.Close()
		c1.Write([]byte{0, 10, 6, byte(input.Left), 0, 0, 0, 0, 0, 0, 0, 0})
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Accept hängt")
	}
	if _, w, _ := r.b.Snapshot(); len(w) != 0 {
		t.Fatal("B setzte den Zeiger für einen Unberechtigten")
	}
}

// Die Kante des Eintritts bestimmt der Empfänger aus seiner eigenen Anordnung (über Eck weicht sie von der
// Gegenseite des Senders ab): "a" nennt rechts, steht bei B aber links – der Zeiger kommt links herein.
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
				t.Fatalf("Zeiger an %v gesetzt, erwartet links (eigene Anordnung)", w[0].Side)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("B setzte den Zeiger nicht")
}

// hangConn nimmt nichts an und liefert nichts, bis sie geschlossen wird (eingefrorene Leitung).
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

// Hängt die Leitung und die Warteschlange läuft voll, endet der Besuch sofort, statt die Ereignisschleife zu blockieren.
func TestFrozenLinkWithFullQueueEndsVisit(t *testing.T) {
	r := newRig(t)
	r.mu.Lock()
	r.hang = true
	r.mu.Unlock()
	waitFor(t, "Streifen", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.3})
	waitFor(t, "Besuch läuft", func() bool { return r.ca.State().SendingTo == "b" })
	for i := 0; i < 5000; i++ {
		r.a.Push(input.Event{Kind: input.Move, DX: 1})
	}
	r.a.Push(input.Event{Kind: input.Key, Code: 30, State: 1})
	r.a.Push(input.Event{Kind: input.Key, Code: 70, State: 1}) // Notbremse
	start := time.Now()
	waitFor(t, "A gibt frei", func() bool { _, _, u := r.a.Snapshot(); return len(u) >= 1 })
	if d := time.Since(start); d > time.Second {
		t.Fatalf("Freigabe nach %v", d)
	}
}

// Zweite Notbremse: dreimal Esc binnen einer Sekunde beendet den Besuch; zwei Drücke gehen noch weiter, der dritte nicht.
func TestTripleEscEndsVisit(t *testing.T) {
	r := newRig(t)
	waitFor(t, "Streifen", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.3})
	waitFor(t, "Besuch läuft", func() bool { return r.ca.State().SendingTo == "b" })
	for i := 0; i < 2; i++ {
		r.a.Push(input.Event{Kind: input.Key, Code: 1, State: 1})
		r.a.Push(input.Event{Kind: input.Key, Code: 1, State: 0})
	}
	time.Sleep(100 * time.Millisecond)
	if r.ca.State().SendingTo != "b" {
		t.Fatal("zwei Esc dürfen den Besuch nicht beenden")
	}
	r.a.Push(input.Event{Kind: input.Key, Code: 1, State: 1})
	waitFor(t, "Besuch beendet", func() bool { return r.ca.State().SendingTo == "" })
}

// Ist dreimal Esc abgeschaltet, gehen auch viele Esc-Drücke durch, ohne den Besuch zu beenden.
func TestTripleEscCanBeSwitchedOff(t *testing.T) {
	r := newRigEsc(t, false)
	waitFor(t, "Streifen", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.3})
	waitFor(t, "Besuch läuft", func() bool { return r.ca.State().SendingTo == "b" })
	for i := 0; i < 5; i++ {
		r.a.Push(input.Event{Kind: input.Key, Code: 1, State: 1})
		r.a.Push(input.Event{Kind: input.Key, Code: 1, State: 0})
	}
	time.Sleep(150 * time.Millisecond)
	if r.ca.State().SendingTo != "b" {
		t.Fatal("Esc beendet den Besuch trotz abgeschalteter zweiter Notbremse")
	}
}

// Kette A | B | C: Endet der Besuch von A bei B (Notbremse auf A), endet auch das Weitersenden von B nach C, und A kommt
// danach wieder nach B (Judge-Runde 4, F1).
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

	waitFor(t, "Streifen A", func() bool { return edges(fa)[input.Right] == input.EdgeGrab })
	fa.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.4})
	waitFor(t, "B empfängt von A", func() bool { return cb.State().ReceivingFrom == "a" })
	waitFor(t, "Streifen B rechts", func() bool { return edges(fb)[input.Right] == input.EdgeGrab })
	fb.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.6})
	waitFor(t, "C empfängt von B", func() bool { return cc.State().ReceivingFrom == "b" })

	fa.Push(input.Event{Kind: input.Key, Code: 70, State: 1}) // Notbremse auf A
	waitFor(t, "A frei", func() bool { return ca.State().SendingTo == "" })
	waitFor(t, "B sendet nicht mehr", func() bool { s := cb.State(); return s.SendingTo == "" && s.ReceivingFrom == "" })
	waitFor(t, "C empfängt nicht mehr", func() bool { return cc.State().ReceivingFrom == "" })
	// A kommt wieder nach B.
	fa.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.4})
	waitFor(t, "B empfängt wieder von A", func() bool { return cb.State().ReceivingFrom == "a" })
}

// Wird der Besucher entkoppelt, endet sein Besuch sofort: B spielt nichts mehr ein und der Strom ist zu.
func TestDropEndsVisitOfUnpairedPeer(t *testing.T) {
	r := newRig(t)
	waitFor(t, "A setzt Streifen rechts", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5})
	waitFor(t, "B empfängt", func() bool { return r.cb.State().ReceivingFrom == "a" })
	r.cb.Drop("a", "entkoppelt")
	waitFor(t, "B empfängt nicht mehr", func() bool { return r.cb.State().ReceivingFrom == "" })
	done := make(chan struct{})
	go func() { r.acceptDone.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Strom von a läuft nach dem Entkoppeln weiter")
	}
	before, _, _ := r.b.Snapshot()
	r.a.Push(input.Event{Kind: input.Move, DX: 5})
	time.Sleep(50 * time.Millisecond)
	if after, _, _ := r.b.Snapshot(); len(after) != len(before) {
		t.Fatal("B spielt nach dem Entkoppeln weiter ein")
	}
}

var keymapA = []byte("xkb_keymap {\n\txkb_symbols \"pc+us+inet(evdev)\" { key <RALT> { [ Alt_R, Meta_R ] }; };\n};\n")

func TestKeymapTravelsWithVisitAndIsResetAfter(t *testing.T) {
	r := newRigOpt(t, true, true)
	r.a.Lock()
	r.a.Own = keymapA
	r.a.Unlock()
	waitFor(t, "A setzt Streifen rechts", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5})
	r.a.Push(input.Event{Kind: input.Key, Code: 100, State: 1}) // AltGr bzw. Alt_R: erst nach der Belegung
	waitFor(t, "B spielt die Taste ein", func() bool { inj, _, _ := r.b.Snapshot(); return len(inj) == 1 })
	used := r.b.Keymaps()
	if len(used) != 1 || string(used[0]) != string(keymapA) {
		t.Fatalf("B hat die Belegung von A nicht vor der Taste übernommen: %d Aufrufe", len(used))
	}
	r.b.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.5})
	waitFor(t, "B stellt die eigene Belegung wieder her", func() bool {
		u := r.b.Keymaps()
		return len(u) == 2 && u[1] == nil
	})
}

func TestNoKeymapForOldReceiver(t *testing.T) {
	r := newRigOpt(t, true, false) // B meldet keine „belegung=ja“
	r.a.Lock()
	r.a.Own = keymapA
	r.a.Unlock()
	waitFor(t, "A setzt Streifen rechts", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5})
	r.a.Push(input.Event{Kind: input.Key, Code: 30, State: 1})
	waitFor(t, "B spielt die Taste ein", func() bool { inj, _, _ := r.b.Snapshot(); return len(inj) == 1 })
	if u := r.b.Keymaps(); len(u) != 0 {
		t.Fatalf("Belegung an einen Empfänger ohne „belegung=ja“ geschickt: %d", len(u))
	}
}

// Drei Rechner: A (mit Belegung) besucht B, dann löst C (ohne Belegung) den Besuch ab. C tippt mit der eigenen
// Belegung von B, nicht mit der von A, und nach dem Ende gilt sie weiter.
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
		go func() { // Pings von B lesen, damit Schreiben nicht hängt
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
	waitFor(t, "B spielt die Belegung von A ein", func() bool { return len(fb.Keymaps()) == 1 })
	cc := visit("c", input.Right, nil)
	waitFor(t, "B empfängt von C", func() bool { return cb.State().ReceivingFrom == "c" })
	// Solange C noch zu Besuch ist (nicht erst, wenn der Besuch nach deadAfter abläuft).
	waitFor(t, "B nimmt für C die eigene Belegung", func() bool {
		u := fb.Keymaps()
		return len(u) == 2 && u[1] == nil && cb.State().ReceivingFrom == "c"
	})
	cc.Close()
	waitFor(t, "Besuch von C beendet", func() bool { return cb.State().ReceivingFrom == "" })
	time.Sleep(50 * time.Millisecond)
	if u := fb.Keymaps(); len(u) != 2 {
		t.Fatalf("nach dem Ende noch einmal umgestellt: %d Aufrufe", len(u))
	}
}

// Je Besuch eine Belegung, und nur gleich nach dem Eintritt: Eine zweite Belegung, eine nach dem ersten Eingaberahmen
// und eine nach einer verworfenen erreichen das Backend nicht (sonst übersetzt der Compositor beliebig oft).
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
	broken[len(broken)-1].Event.Code++ // Länge stimmt nicht: verworfen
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
		want   int // Aufrufe von UseKeymap
	}{
		"zwei Belegungen":              {cat(frames(keymapA), frames(keymapB)), 1},
		"Belegung nach Bewegung":       {cat(move, frames(keymapA)), 0},
		"Belegung nach verworfener":    {cat(broken, frames(keymapA)), 0},
		"Belegung nach Ping":           {cat([]wire.Frame{{Type: wire.TPing}}, frames(keymapA)), 0},
		"eine Belegung, dann Bewegung": {cat(frames(keymapA), move), 1},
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
			waitFor(t, "B spielt die Taste ein", func() bool {
				inj, _, _ := fb.Snapshot()
				for _, e := range inj {
					if e.Kind == input.Key && e.Code == 30 {
						return true
					}
				}
				return false
			})
			if got := len(fb.Keymaps()); got != tc.want {
				t.Fatalf("UseKeymap %d-mal aufgerufen, erwartet %d", got, tc.want)
			}
		})
	}
}
