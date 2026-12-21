package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/mesh"
	"github.com/datlippi/seamwalk/internal/trust"
	"github.com/datlippi/seamwalk/internal/wire"
)

// chain builds a – b – c in a row (b right of a, c right of b) and lets everyone ping twice, so that each knows the
// whole network.
func chain(t *testing.T, mutB func(*config.Config)) (a, b, c *testNode) {
	t.Helper()
	a = start(t, "machine-a", true, nil, nil)
	b = start(t, "machine-b", false, nil, mutB)
	c = start(t, "machine-c", false, nil, nil)
	link(a, b, trust.Right)
	link(b, c, trust.Right)
	gossip(a, b, c)
	return a, b, c
}

func gossip(ns ...*testNode) {
	for i := 0; i < 2; i++ {
		for _, n := range ns {
			n.n.PingAll(context.Background())
		}
	}
}

func posOf(m mesh.Map) map[string]mesh.Pos {
	out := map[string]mesh.Pos{}
	for _, n := range m.Nodes {
		out[n.Name] = n.Pos
	}
	return out
}

func TestNetSeesMachineBehindNeighbour(t *testing.T) {
	a, _, _ := chain(t, nil)
	p := posOf(mesh.Layout("machine-a", a.n.NetEntries()))
	if p["machine-c"] != (mesh.Pos{X: 2, Y: 0}) {
		t.Fatalf("a does not see c behind b: %+v", p)
	}
	st := a.n.Status()
	if len(st.Net) != 3 || st.Net[0].Origin != "machine-a" {
		t.Fatalf("status does not carry the network: %+v", st.Net)
	}
}

func TestMoveOtherMachineOverMap(t *testing.T) {
	a, b, c := chain(t, nil)
	// a puts c below b: a transition a is not part of; the order goes via b.
	res, err := a.n.ApplyLayout(context.Background(), map[string]mesh.Pos{"machine-a": {X: 0}, "machine-b": {X: 1}, "machine-c": {X: 1, Y: 1}}, nil)
	if err != nil || len(res.Failed) != 0 || len(res.Done) != 1 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if p, _ := b.n.store.Get("machine-c"); p.Side != trust.Bottom || p.Away {
		t.Fatalf("b sees c: %+v", p)
	}
	if p, _ := c.n.store.Get("machine-b"); p.Side != trust.Top || p.Away {
		t.Fatalf("c sees b: %+v", p)
	}
	gossip(a, b, c)
	if err := mesh.Fits(a.n.NetEntries(), map[string]mesh.Pos{"machine-a": {X: 0}, "machine-b": {X: 1}, "machine-c": {X: 1, Y: 1}}); err != nil {
		t.Fatalf("afterwards a does not see the new layout: %v", err)
	}
}

func TestMoveAwayParksTransition(t *testing.T) {
	a, b, c := chain(t, nil)
	up(b, c)
	if !b.n.sideOpen(input.Right) {
		t.Fatal("before: transition b → c should be open")
	}
	// c two fields further right: no longer touches b, the pairing stays, the transition is closed.
	res, err := a.n.ApplyLayout(context.Background(), map[string]mesh.Pos{"machine-a": {X: 0}, "machine-b": {X: 1}, "machine-c": {X: 3}}, nil)
	if err != nil || len(res.Failed) != 0 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	pb, _ := b.n.store.Get("machine-c")
	pc, _ := c.n.store.Get("machine-b")
	if !pb.Away || !pc.Away {
		t.Fatalf("not away: b=%+v c=%+v", pb, pc)
	}
	if b.n.sideOpen(input.Right) || c.n.sideOpen(input.Left) {
		t.Fatal("away, but the transition is open")
	}
	// Pulling it back opens it again.
	if res, err := a.n.ApplyLayout(context.Background(), map[string]mesh.Pos{"machine-a": {X: 0}, "machine-b": {X: 1}, "machine-c": {X: 2}}, nil); err != nil || len(res.Failed) != 0 {
		t.Fatalf("back: res=%+v err=%v", res, err)
	}
	if p, _ := b.n.store.Get("machine-c"); p.Away {
		t.Fatal("pulled back, but still away")
	}
}

func TestArrangeLockedRefusesOrders(t *testing.T) {
	a, b, c := chain(t, func(c *config.Config) { c.ArrangeLocked = true })
	// Whether the order goes to b itself or via c (the other end, which then sends b „arrange“): b refuses, and c
	// takes its change back.
	res, err := a.n.ApplyLayout(context.Background(), map[string]mesh.Pos{"machine-a": {X: 0}, "machine-b": {X: 1}, "machine-c": {X: 1, Y: 1}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 1 || !strings.Contains(res.Failed[0], arrangeOff) {
		t.Fatalf("not refused: %+v", res)
	}
	if p, _ := b.n.store.Get("machine-c"); p.Side != trust.Right {
		t.Fatalf("b rearranged despite the lock: %+v", p)
	}
	if p, _ := c.n.store.Get("machine-b"); p.Side != trust.Left {
		t.Fatalf("c did not take its change back: %+v", p)
	}
	// A direct command on c (seamwalk arrange) stays allowed.
	if err := c.n.Arrange(context.Background(), "machine-b", trust.Top, ""); err != nil {
		t.Fatalf("direct arranging refused despite the lock: %v", err)
	}
}

// Even if the machine with the map is one end itself, the change comes „from the map“: a locked neighbor refuses
// it, and nothing stays half changed here.
func TestArrangeLockedRefusesMapOfDirectNeighbour(t *testing.T) {
	a, b, _ := chain(t, func(c *config.Config) { c.ArrangeLocked = true })
	res, err := a.n.ApplyLayout(context.Background(), map[string]mesh.Pos{"machine-a": {X: 0}, "machine-b": {X: 0, Y: 1}, "machine-c": {X: 1, Y: 1}}, []string{"machine-b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) == 0 || !strings.Contains(strings.Join(res.Failed, " "), arrangeOff) {
		t.Fatalf("not refused: %+v", res)
	}
	if p, _ := b.n.store.Get("machine-a"); p.Side != trust.Left {
		t.Fatalf("b rearranged despite the lock: %+v", p)
	}
	if p, _ := a.n.store.Get("machine-b"); p.Side != trust.Right {
		t.Fatalf("a did not take its change back: %+v", p)
	}
}

func TestOrderNeedsPairedPartnerAndValidInput(t *testing.T) {
	a, b, _ := chain(t, nil)
	pb, _ := a.n.store.Get("machine-b")
	cl := channel.NewClient(a.id, a.n.store)
	call := func(meta map[string]string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _, err := cl.Call(ctx, pb, "mesh-order", meta, nil, 0, 1<<10)
		return err
	}
	base := func() map[string]string {
		return map[string]string{"target": "machine-b", "with": "machine-x", "side": "top", "there": "bottom", "ttl": "3"}
	}
	if err := call(base()); err == nil || !strings.Contains(err.Error(), "not paired") {
		t.Fatalf("order with an unpaired partner: %v", err)
	}
	for k, c := range map[string][2]string{"ttl": {"99", "stations"}, "side": {"sideways", "sideways"}, "target": {"../x", "invalid order"}, "with": {"machine-b", "invalid order"}} {
		m := base()
		m["with"] = "machine-c"
		m[k] = c[0]
		if err := call(m); err == nil || !strings.Contains(err.Error(), c[1]) {
			t.Errorf("%s=%s: %v, want a refusal with %q", k, c[0], err, c[1])
		}
	}
	m0 := base()
	m0["with"], m0["origin"] = "machine-c", "../x"
	if err := call(m0); err == nil || !strings.Contains(err.Error(), "invalid order") {
		t.Errorf("invalid origin accepted: %v", err)
	}
	// An order for a machine b does not reach ends with a message instead of going in circles.
	m := base()
	m["target"], m["with"] = "machine-z", "machine-c"
	if err := call(m); err == nil || !strings.Contains(err.Error(), "not reachable") {
		t.Fatalf("order without a way: %v", err)
	}
	_ = b
}

// The brake acts on receiving the order, before any check: invalid orders count too.
func TestOrderHandlerBrakesSender(t *testing.T) {
	a, _, _ := chain(t, nil)
	pb, _ := a.n.store.Get("machine-b")
	cl := channel.NewClient(a.id, a.n.store)
	bad := map[string]string{"target": "machine-b", "with": "machine-c", "side": "top", "there": "bottom", "ttl": "99"}
	var last error
	for i := 0; i <= orderBurst; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_, _, last = cl.Call(ctx, pb, "mesh-order", bad, nil, 0, 1<<10)
		cancel()
		if i < orderBurst && (last == nil || strings.Contains(last.Error(), "too many")) {
			t.Fatalf("order %d: %v", i, last)
		}
	}
	if last == nil || !strings.Contains(last.Error(), "too many orders") {
		t.Fatalf("order above the limit: %v", last)
	}
}

func TestOrderBrakePerSender(t *testing.T) {
	br := newBrakes()
	now := time.Unix(100, 0)
	br.now = func() time.Time { return now }
	for i := 0; i < orderBurst; i++ {
		if !br.allowN("mesh-order", "machine-a", orderBurst, orderWindow) {
			t.Fatalf("order %d braked", i)
		}
	}
	if br.allowN("mesh-order", "machine-a", orderBurst, orderWindow) {
		t.Fatal("order above the limit accepted")
	}
	if !br.allowN("mesh-order", "machine-b", orderBurst, orderWindow) {
		t.Fatal("another sender braked")
	}
	now = now.Add(orderWindow)
	if !br.allowN("mesh-order", "machine-a", orderBurst, orderWindow) {
		t.Fatal("still braked after the window")
	}
}

func TestAwayDriftIsAdoptedWhenNewer(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Right)
	up(a, b)
	// b was off when a put the transition away: a records it, b adopts it at the next ping.
	now := time.Now().UnixMilli()
	a.n.store.SetLink("machine-b", trust.Right, "", now, true, false)
	b.n.PingAll(context.Background())
	if p, _ := b.n.store.Get("machine-a"); !p.Away {
		t.Fatal("b did not adopt the newer „away“")
	}
}

func TestNetChangeSpreadsWithoutWaitingForTick(t *testing.T) {
	a, b, c := chain(t, nil)
	_ = b
	// a puts b at the bottom (command on a); c hears about it via b without waiting for the 15 s tick.
	if err := a.n.Arrange(context.Background(), "machine-b", trust.Bottom, ""); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, e := range c.n.net.Entries() {
			if e.Origin == "machine-a" && len(e.Links) == 1 && e.Links[0].Side == trust.Bottom {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("c does not know the new layout of a: %+v", c.n.net.Entries())
}

// Away applies incoming too: a neighbor that does not know „away“ (seamwalk 0.4.0 and older) and keeps its edge open
// does not get in with the mouse. Simulated by an entry directly over the input channel.
func TestAwayRefusesIncomingVisit(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	up(a, b)
	enter := func() {
		pb, _ := a.n.store.Get("machine-b")
		conn, err := a.n.client.Stream(context.Background(), pb, "input", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		if err := wire.Write(conn, wire.Frame{Type: wire.TEnter, Event: input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.n.store.Update("machine-a", func(p *trust.Peer) { p.Away = true }); err != nil {
		t.Fatal(err)
	}
	b.n.Reload()
	enter()
	time.Sleep(300 * time.Millisecond)
	if got := receivingFrom(b); got != "" {
		t.Fatalf("B accepts a visit from %q although A is away there", got)
	}
	// Counter-check: without away the same entry arrives.
	if err := b.n.store.Update("machine-a", func(p *trust.Peer) { p.Away = false }); err != nil {
		t.Fatal(err)
	}
	b.n.Reload()
	enter()
	waitUntil(t, "visit from A without away", func() bool { return receivingFrom(b) == "machine-a" })
}

// „origin“ is only the claim of a station: if machine-a names a foreign origin (machine-q) at machine-b up to the
// limit, machine-c with the same origin still gets no brake (round 1 of the judge, F6).
func TestOriginBrakeCountsPerStation(t *testing.T) {
	a, b, c := chain(t, nil)
	pb, _ := a.n.store.Get("machine-b")
	order := map[string]string{"target": "machine-b", "with": "machine-z", "side": "top", "there": "bottom", "ttl": "2", "origin": "machine-q"}
	call := func(from *testNode) error {
		cl := channel.NewClient(from.id, from.n.store)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _, err := cl.Call(ctx, pb, "mesh-order", order, nil, 0, 1<<10)
		return err
	}
	for i := 0; i < orderBurst; i++ {
		if err := call(a); err == nil || !strings.Contains(err.Error(), "not paired") {
			t.Fatalf("order %d from a: %v", i, err)
		}
	}
	if err := call(c); err == nil || strings.Contains(err.Error(), "too many") {
		t.Fatalf("c is braked because a used up the origin machine-q: %v", err)
	}
	_ = b
}

// If the other end of a remote transition is off, the reachable machine records the order, and the map says so as a
// note instead of as success (judge round 2, F1).
func TestOrderToOffMachineSaysSo(t *testing.T) {
	a, b, c := chain(t, nil)
	c.stop()
	time.Sleep(200 * time.Millisecond)
	res, err := a.n.ApplyLayout(context.Background(), map[string]mesh.Pos{"machine-a": {X: 0}, "machine-b": {X: 1}, "machine-c": {X: 1, Y: 1}}, []string{"machine-c"})
	if err != nil || len(res.Failed) != 0 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "Recorded on machine-b") || !strings.Contains(res.Notes[0], "machine-c is unreachable right now") {
		t.Fatalf("no note about the machine that is off: %+v", res)
	}
	if p, _ := b.n.store.Get("machine-c"); p.Side != trust.Bottom {
		t.Fatalf("b did not record the order: %+v", p)
	}
}

// Hardware test O830: if the first end of the order is off (here a, order via b), the other end records it, and the
// map gets the yellow note instead of the error „a is not reachable from b“.
func TestOrderWhoseFirstEndIsOffSaysSo(t *testing.T) {
	a, b, c := chain(t, nil)
	a.stop()
	time.Sleep(200 * time.Millisecond)
	res, err := c.n.ApplyLayout(context.Background(), map[string]mesh.Pos{"machine-a": {X: 1, Y: 1}, "machine-b": {X: 1}, "machine-c": {X: 2}}, []string{"machine-a"})
	if err != nil || len(res.Failed) != 0 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "Recorded on machine-b") || !strings.Contains(res.Notes[0], "machine-a is unreachable right now") {
		t.Fatalf("no note about the machine that is off: %+v", res)
	}
	if p, _ := b.n.store.Get("machine-a"); p.Side != trust.Bottom {
		t.Fatalf("b did not record the order: %+v", p)
	}
}

// O831: a third machine rearranges by map while the locked machine is off; the other end records it. At the side
// match afterwards the locked machine does not adopt the map change, and the other end learns that.
func TestArrangeLockedIgnoresMapDriftFromNeighbour(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(a *testNode, now int64)
	}{
		{"side", func(a *testNode, now int64) { a.n.store.SetLink("machine-b", trust.Bottom, "", now, false, true) }},
		{"away", func(a *testNode, now int64) { a.n.store.SetLink("machine-b", trust.Right, "", now, true, true) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := start(t, "machine-a", true, nil, nil)
			b := start(t, "machine-b", false, nil, func(c *config.Config) { c.ArrangeLocked = true })
			link(a, b, trust.Right)
			up(a, b)
			tc.set(a, time.Now().UnixMilli())
			b.n.PingAll(context.Background())
			if p, _ := b.n.store.Get("machine-a"); p.Side != trust.Left || p.Away {
				t.Fatalf("locked machine adopted the map change: %+v", p)
			}
			if d := driftOf(b, "machine-a"); !strings.Contains(d, "locked") {
				t.Fatalf("no note on the locked machine: %q", d)
			}
			a.n.PingAll(context.Background())
			if d := driftOf(a, "machine-b"); !strings.Contains(d, "could not adopt") {
				t.Fatalf("the other end does not learn of the refusal: %q", d)
			}
		})
	}
	// A command (not from the map) still applies on the locked machine too.
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, func(c *config.Config) { c.ArrangeLocked = true })
	link(a, b, trust.Right)
	up(a, b)
	a.n.store.SetLink("machine-b", trust.Bottom, "", time.Now().UnixMilli(), false, false)
	b.n.PingAll(context.Background())
	if p, _ := b.n.store.Get("machine-a"); p.Side != trust.Top {
		t.Fatalf("command not adopted: %+v", p)
	}
}

func driftOf(n *testNode, peer string) string {
	n.n.mu.Lock()
	defer n.n.mu.Unlock()
	return n.n.drift[peer]
}
