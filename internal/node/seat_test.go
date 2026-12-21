// Seat machine: a neighbor's claim („seat“ in the ping) opens no edge and gets it no microphone. For the microphone
// only the machine that is controlling this machine right now counts as the seat machine; the way back is open only
// during a visit from exactly that neighbor (audit 2026-12-20, S01).

package node

import (
	"context"
	"strings"
	"testing"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/dictation"
	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/trust"
)

// receivingFrom says from whom the service is receiving a visit right now (as onVisit records it). „Active“ alone is
// not enough as a sign: the sender can report that by ping before the visit has arrived here.
func receivingFrom(tn *testNode) string {
	tn.n.mu.Lock()
	defer tn.n.mu.Unlock()
	return tn.n.visPrev.ReceivingFrom
}

// A neighbor that declares itself the seat machine by ping after pairing does not open a locked transition with it.
func TestSeatClaimByPingKeepsLockedTransitionShut(t *testing.T) {
	a := start(t, "machine-a", false, nil, nil)
	b := start(t, "machine-b", true, nil, nil) // reports seat=true
	link(a, b, trust.Left)
	a.n.store.Update("machine-b", func(p *trust.Peer) { p.Seat = false }) // it was not one when pairing
	if err := a.n.SetPeerEdge("machine-b", config.EdgeLocked); err != nil {
		t.Fatal(err)
	}
	up(a, b)
	a.n.Reload()
	if p, _ := a.n.store.Get("machine-b"); !p.Seat {
		t.Fatal("precondition: the seat claim from the ping is shown")
	}
	if k := a.edgeKind(input.Left); k != input.EdgeOff {
		t.Fatalf("locked transition to machine-b is %v", k)
	}
	for _, nb := range a.n.Status().Neighbours {
		if nb.Name == "machine-b" && nb.Open {
			t.Fatal("status reports the locked transition as open")
		}
	}
}

// With dictation.mic = seat a neighbor does not take the microphone just by calling itself the seat machine.
func TestSeatClaimByPingDoesNotTakeMicrophone(t *testing.T) {
	a := start(t, "machine-a", false, dictation.Fake{}, func(c *config.Config) { c.Dictation.Mic = config.MicSeat })
	b := start(t, "machine-b", true, nil, nil)
	link(a, b, trust.Left)
	up(a, b)
	a.desk.Speech = "own words"
	b.desk.Speech = "text from machine-b"
	ctx := context.Background()
	if r, err := a.n.ToggleDictation(ctx); err != nil || r.Mic != "machine-a" {
		t.Fatalf("recording starts at %q (%v), want here", r.Mic, err)
	}
	if _, err := a.n.ToggleDictation(ctx); err != nil {
		t.Fatal(err)
	}
	if b.desk.Recorded != 0 || a.desk.Recorded != 1 {
		t.Fatalf("recorded on A %d, B %d", a.desk.Recorded, b.desk.Recorded)
	}
	if typed := a.desk.TypedText(); len(typed) != 1 || typed[0] != "own words" {
		t.Fatalf("typed %q", typed)
	}
}

// While the seat machine is controlling this machine (running visit), mic = seat records there; once it is back,
// here again.
func TestMicOnSeatOnlyWhileSeatControlsThisMachine(t *testing.T) {
	a := start(t, "machine-a", true, dictation.Fake{}, nil)
	b := start(t, "machine-b", false, nil, func(c *config.Config) {
		c.Dictation.Server = "machine-a"
		c.Dictation.Mic = config.MicSeat
	})
	link(a, b, trust.Left) // B stands left of A
	up(a, b)
	a.n.Reload()
	b.n.Reload()
	if got := b.n.micNode(); got != "" {
		t.Fatalf("without a visit the microphone is at %q, want here", got)
	}
	waitUntil(t, "edge to B open", func() bool { return a.edgeKind(input.Left) == input.EdgeGrab })
	a.in.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.5})
	waitUntil(t, "B is controlled by A", func() bool { return receivingFrom(b) == "machine-a" })
	a.desk.Speech = "spoken at the seat"
	ctx := context.Background()
	if r, err := b.n.ToggleDictation(ctx); err != nil || r.Mic != "machine-a" {
		t.Fatalf("%+v %v", r, err)
	}
	if r, err := b.n.ToggleDictation(ctx); err != nil || r.Text != "spoken at the seat" {
		t.Fatalf("%+v %v", r, err)
	}
	b.in.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5}) // back to A
	waitUntil(t, "A has the mouse back", func() bool { return b.n.Status().Active == "machine-a" })
	waitUntil(t, "visit on B ended", func() bool { return b.n.micNode() == "" })
}

// A visitor that does not call itself the seat machine gets no microphone with mic = seat: it records here.
func TestMicOnSeatIgnoresVisitorWithoutSeatClaim(t *testing.T) {
	a := start(t, "machine-a", false, nil, nil)
	b := start(t, "machine-b", false, nil, func(c *config.Config) { c.Dictation.Mic = config.MicSeat })
	link(a, b, trust.Left)
	up(a, b)
	a.n.Reload()
	b.n.Reload()
	waitUntil(t, "edge to B open", func() bool { return a.edgeKind(input.Left) == input.EdgeGrab })
	a.in.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.5})
	waitUntil(t, "B is controlled by A", func() bool { return receivingFrom(b) == "machine-a" })
	if got := b.n.micNode(); got != "" {
		t.Fatalf("microphone at %q, although the visitor is not the seat machine", got)
	}
}

// The way back to the controlling neighbor is open, even if the transition there is locked – but only while the visit
// runs. Afterwards the locked transition applies, also to the seat machine.
func TestLockedReturnPathOpenOnlyDuringVisitFromThatPeer(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	if err := b.n.SetPeerEdge("machine-a", config.EdgeLocked); err != nil {
		t.Fatal(err)
	}
	up(a, b)
	a.n.Reload()
	b.n.Reload()
	openTo := func(n *testNode, name string) bool {
		for _, nb := range n.n.Status().Neighbours {
			if nb.Name == name {
				return nb.Open
			}
		}
		return false
	}
	if openTo(b, "machine-a") {
		t.Fatal("without a visit the locked transition to the seat machine is open")
	}
	waitUntil(t, "edge to B open", func() bool { return a.edgeKind(input.Left) == input.EdgeGrab })
	a.in.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.5})
	waitUntil(t, "way back open during the visit", func() bool { return openTo(b, "machine-a") })
	if k := b.edgeKind(input.Right); k != input.EdgeWatch {
		t.Fatalf("way-back strip on B is %v", k)
	}
	b.in.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5})
	waitUntil(t, "transition closed again after the visit", func() bool { return !openTo(b, "machine-a") })
	waitUntil(t, "strip on B closed again", func() bool { return b.edgeKind(input.Right) == input.EdgeOff })
}

// There is one seat machine: if two report (or this machine and a neighbor), the check says so.
func TestSeatConflictNamesEveryClaimant(t *testing.T) {
	one := []trust.Peer{{Name: "machine-b", Seat: true}, {Name: "machine-c"}}
	if msg := SeatConflict("machine-a", false, one); msg != "" {
		t.Fatalf("one seat machine counts as a conflict: %q", msg)
	}
	if msg := SeatConflict("machine-a", true, []trust.Peer{{Name: "machine-c"}}); msg != "" {
		t.Fatalf("only this machine counts as a conflict: %q", msg)
	}
	two := []trust.Peer{{Name: "machine-b", Seat: true}, {Name: "machine-c", Seat: true}}
	if msg := SeatConflict("machine-a", false, two); !strings.Contains(msg, "machine-b") || !strings.Contains(msg, "machine-c") {
		t.Fatalf("two neighbors with seat: %q", msg)
	}
	if msg := SeatConflict("machine-a", true, one); !strings.Contains(msg, "machine-a") || !strings.Contains(msg, "machine-b") {
		t.Fatalf("this machine and a neighbor with seat: %q", msg)
	}
}
