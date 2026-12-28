package node

import (
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/trust"
	"github.com/datlippi/seamwalk/internal/wire"
)

// A machine whose desktop does not let the mouse in (no consent yet, screen locked) says so in the ping: the neighbor
// closes its edge at once and opens it again when the access is back.
func TestNeighborFollowsReadiness(t *testing.T) {
	// a never pings, and b only when something kicks it: whatever a learns after up comes from a kicked round of b.
	a := startQuiet(t, "machine-a", true)
	b := startPrepared(t, "machine-b", false, nil, nil, trust.Memory(), func(n *Node) { n.pingEvery = time.Hour })
	b.in.SetReady("waiting for consent")
	waitUntil(t, "b knows", func() bool { ok, _ := b.n.inputReady(); return !ok })
	link(a, b, trust.Right)
	up(a, b)
	a.n.Reload()
	if k := a.edgeKind(input.Right); k != input.EdgeOff {
		t.Fatalf("edge to a machine that is not ready: %v", k)
	}
	// A round kicked by a changed net report may still carry the first change along; it does not come every time.
	for range 3 {
		b.in.SetReady("")
		waitUntil(t, "a opens the edge", func() bool { return a.edgeKind(input.Right) == input.EdgeGrab })
		b.in.SetReady("the screen is locked")
		waitUntil(t, "a closes the edge", func() bool { return a.edgeKind(input.Right) == input.EdgeOff })
	}
}

// When the access goes away during a visit, both ends are free at once, on whichever side it happens.
func TestVisitEndsWhenAccessGoes(t *testing.T) {
	for _, who := range []string{"receiver", "sender"} {
		t.Run(who, func(t *testing.T) {
			a := start(t, "machine-a", true, nil, nil)
			b := start(t, "machine-b", false, nil, nil)
			link(a, b, trust.Right)
			up(a, b)
			a.n.Reload()
			waitUntil(t, "edge open", func() bool { return a.edgeKind(input.Right) == input.EdgeGrab })
			a.in.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5})
			waitUntil(t, "visit", func() bool { return receivingFrom(b) == "machine-a" })
			a.in.Push(input.Event{Kind: input.Key, Code: 30, State: 1})
			waitUntil(t, "key down", func() bool { inj, _, _ := b.in.Snapshot(); return len(inj) > 0 })
			map[string]*testNode{"receiver": b, "sender": a}[who].in.SetReady("the screen is locked")
			waitUntil(t, "visit over", func() bool { return receivingFrom(b) == "" && a.n.vis.State().SendingTo == "" })
			waitUntil(t, "mouse back", func() bool { _, _, u := a.in.Snapshot(); return len(u) == 1 })
		})
	}
}

// A neighbor that has not heard "input=no" yet does not get in, even if the desktop itself would still take its input
// (a locked KDE does).
func TestNotReadyRefusesAVisit(t *testing.T) {
	a := startQuiet(t, "machine-a", true)
	b := startQuiet(t, "machine-b", false)
	link(a, b, trust.Right)
	up(a, b)
	b.in.Lock()
	b.in.Lenient = true
	b.in.Unlock()
	b.in.SetReady("the screen is locked")
	conn, err := a.n.dialInput(t.Context(), "machine-b")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	wire.Write(conn, wire.Frame{Type: wire.TEnter, Event: input.Event{Side: input.Left, Frac: 0.5}})
	if f, err := wire.Read(conn); err == nil {
		t.Fatalf("answered with %+v", f)
	}
	if s := b.n.vis.State(); s.ReceivingFrom != "" {
		t.Fatalf("visit accepted: %+v", s)
	}
}
