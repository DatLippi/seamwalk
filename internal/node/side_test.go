// One edge, one neighbor: the target of a visit and the release come from the same entry, even if an old peers.json
// has two neighbors on one edge. Plus refusing a neighbor at the receiver (audit 2026-12-20, S10 and S16).

package node

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/trust"
)

// Two neighbors on the left (peers.json of an older version), the transition to the second locked: the visit goes to
// the neighbor whose release was checked, never to the locked one.
func TestDoubleSideVisitGoesToTheCheckedNeighbour(t *testing.T) {
	b := start(t, "machine-b", false, nil, nil)
	c := start(t, "machine-c", false, nil, nil)
	dir := t.TempDir()
	old := []trust.Peer{
		{Name: "machine-b", Fingerprint: b.id.Fingerprint, Addr: "127.0.0.1", Port: b.port, Side: trust.Left},
		{Name: "machine-c", Fingerprint: c.id.Fingerprint, Addr: "127.0.0.1", Port: c.port, Side: trust.Left, Edge: config.EdgeLocked},
	}
	data, _ := json.Marshal(old)
	if err := os.WriteFile(filepath.Join(dir, "peers.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := trust.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := startWith(t, "machine-a", true, nil, nil, store)
	for _, x := range []*testNode{b, c} {
		x.n.store.Add(trust.Peer{Name: "machine-a", Fingerprint: a.id.Fingerprint, Addr: "127.0.0.1", Port: a.port, Side: trust.Right})
	}
	up(a, b)
	up(a, c)
	a.n.Reload()
	if msg := SideConflict(a.n.store.List()); !strings.Contains(msg, "machine-c") || !strings.Contains(msg, "only to machine-b") {
		t.Fatalf("SideConflict: %q", msg)
	}
	waitUntil(t, "edge left open (to machine-b)", func() bool { return a.edgeKind(input.Left) == input.EdgeGrab })
	a.in.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.5})
	waitUntil(t, "visit arrives", func() bool { return receivingFrom(b) != "" || receivingFrom(c) != "" })
	if got := receivingFrom(c); got != "" {
		t.Fatalf("visit went to the locked machine-c (from %q)", got)
	}
	if got := receivingFrom(b); got != "machine-a" {
		t.Fatalf("machine-b receives from %q", got)
	}
}

// If the receiver refuses a neighbor, the neighbor closes its edge to here as soon as it learns that in the ping;
// after the refusal is lifted it opens it again.
func TestRefusedNeighbourClosesItsEdge(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left) // at b, a stands on the right
	up(a, b)
	b.n.Reload()
	waitUntil(t, "b opens the edge to a", func() bool { return b.edgeKind(input.Right) == input.EdgeGrab })
	name, until, err := a.n.RefuseVisits("machine-b", time.Minute)
	if err != nil || name != "machine-b" || until.IsZero() {
		t.Fatalf("RefuseVisits: %q %v %v", name, until, err)
	}
	waitUntil(t, "b closes the edge to a", func() bool { return b.edgeKind(input.Right) == input.EdgeOff })
	b.n.PingAll(t.Context()) // b's regular ping does not open it again either
	if k := b.edgeKind(input.Right); k != input.EdgeOff {
		t.Fatalf("edge from b to a after ping %v", k)
	}
	if _, _, err := a.n.RefuseVisits("machine-b", 0); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "b opens the edge again", func() bool { return b.edgeKind(input.Right) == input.EdgeGrab })
	if _, _, err := a.n.RefuseVisits("", time.Minute); err == nil {
		t.Fatal("refusing without a name and without a visit accepted")
	}
}
