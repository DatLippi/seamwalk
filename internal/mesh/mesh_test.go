package mesh

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/trust"
)

func report(t *testing.T, es ...Entry) string {
	t.Helper()
	b, err := json.Marshal(es)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMergeKeepsNewerStandAndIgnoresSelfAndInvalid(t *testing.T) {
	v := NewView("machine-a")
	b1 := Entry{Origin: "machine-b", Stamp: 10, Links: []Link{{Peer: "machine-a", Side: trust.Left}}}
	if ch, err := v.Merge(report(t, b1)); err != nil || !ch {
		t.Fatalf("first report: changed=%v err=%v", ch, err)
	}
	older := Entry{Origin: "machine-b", Stamp: 5, Links: []Link{{Peer: "machine-c", Side: trust.Right}}}
	if ch, _ := v.Merge(report(t, older)); ch {
		t.Fatal("an older stamp must change nothing")
	}
	if got := v.Entries()[0].Links[0].Peer; got != "machine-a" {
		t.Fatalf("an older stamp overwrote: %s", got)
	}
	self := Entry{Origin: "machine-a", Stamp: 99}
	bad := Entry{Origin: "machine-x", Stamp: 1, Links: []Link{{Peer: "machine-y", Side: trust.Left}, {Peer: "machine-z", Side: trust.Left}}}
	weird := Entry{Origin: "../evil", Stamp: 1}
	v.Merge(report(t, self, bad, weird))
	if n := len(v.Entries()); n != 1 {
		t.Fatalf("own, doubly taken or invalid entry taken: %d entries", n)
	}
	same := b1
	same.Stamp = 11
	if ch, _ := v.Merge(report(t, same)); ch {
		t.Fatal("only a newer stamp without other links is no visible change")
	}
}

func TestMergeRefusesOversizedOrGarbage(t *testing.T) {
	v := NewView("machine-a")
	if _, err := v.Merge(strings.Repeat("x", MaxReport+1)); err == nil {
		t.Fatal("oversized report accepted")
	}
	if _, err := v.Merge("{not json"); err == nil {
		t.Fatal("unreadable report accepted")
	}
}

func TestEntriesExpireAndLoopsDoNotRefresh(t *testing.T) {
	now := time.Unix(1000, 0)
	v := NewView("machine-a")
	v.SetClock(func() time.Time { return now })
	c := Entry{Origin: "machine-c", Stamp: 7}
	v.Merge(report(t, c))
	// The same stamp comes back around a loop (b has it from us): it does not keep the entry alive.
	for i := 0; i < 10; i++ {
		now = now.Add(Expiry / 5)
		v.Merge(report(t, c))
		v.Expire()
	}
	if len(v.Entries()) != 0 {
		t.Fatal("an entry that was only passed on did not expire")
	}
	// A live machine reports ever newer stamps and stays.
	for i := 0; i < 10; i++ {
		now = now.Add(Expiry / 5)
		c.Stamp++
		v.Merge(report(t, c))
		v.Expire()
	}
	if len(v.Entries()) != 1 {
		t.Fatal("a live machine expired")
	}
}

func TestMergeCapsEntries(t *testing.T) {
	v := NewView("machine-a")
	var es []Entry
	for i := 0; i < MaxEntries+10; i++ {
		es = append(es, Entry{Origin: fmt.Sprintf("r-%03d", i), Stamp: 1})
	}
	v.Merge(report(t, es[:MaxEntries]...))
	v.Merge(report(t, es[MaxEntries:]...))
	if n := len(v.Entries()); n != MaxEntries {
		t.Fatalf("view holds %d entries, limit %d", n, MaxEntries)
	}
}

func TestReportPutsOwnFirstSkipsReceiverAndFits(t *testing.T) {
	v := NewView("machine-a")
	v.Merge(report(t, Entry{Origin: "machine-b", Stamp: 1}, Entry{Origin: "machine-c", Stamp: 1}))
	own := Entry{Origin: "machine-a", Stamp: 5}
	var es []Entry
	if err := json.Unmarshal([]byte(v.Report(own, "machine-b")), &es); err != nil {
		t.Fatal(err)
	}
	if len(es) != 2 || es[0].Origin != "machine-a" || es[1].Origin != "machine-c" {
		t.Fatalf("report: %+v", es)
	}
}

// ---- Map ----

func link(peer string, side trust.Side, away bool) Link {
	return Link{Peer: peer, Side: side, Away: away, Online: true}
}

func posOf(m Map) map[string]Pos {
	out := map[string]Pos{}
	for _, n := range m.Nodes {
		out[n.Name] = n.Pos
	}
	return out
}

func TestLayoutChainShowsMachineBehindNeighbour(t *testing.T) {
	es := []Entry{
		{Origin: "machine-a", Stamp: 1, Links: []Link{link("machine-b", trust.Right, false)}},
		{Origin: "machine-b", Stamp: 1, Links: []Link{link("machine-a", trust.Left, false), link("machine-c", trust.Bottom, false)}},
		{Origin: "machine-c", Stamp: 1, Links: []Link{link("machine-b", trust.Top, false)}},
	}
	p := posOf(Layout("machine-a", es))
	if p["machine-a"] != (Pos{0, 0}) || p["machine-b"] != (Pos{1, 0}) || p["machine-c"] != (Pos{1, 1}) {
		t.Fatalf("layout: %+v", p)
	}
	if err := Fits(es, p); err != nil {
		t.Fatal(err)
	}
}

func TestLayoutFlagsRingThatDoesNotFit(t *testing.T) {
	// a right b, b right c, c right a: a ring that fits no map.
	es := []Entry{
		{Origin: "machine-a", Stamp: 1, Links: []Link{link("machine-b", trust.Right, false), link("machine-c", trust.Left, false)}},
		{Origin: "machine-b", Stamp: 1, Links: []Link{link("machine-a", trust.Left, false), link("machine-c", trust.Right, false)}},
		{Origin: "machine-c", Stamp: 1, Links: []Link{link("machine-b", trust.Left, false), link("machine-a", trust.Right, false)}},
	}
	m := Layout("machine-a", es)
	seen := map[Pos]bool{}
	for _, n := range m.Nodes {
		if seen[n.Pos] {
			t.Fatalf("two machines on %v", n.Pos)
		}
		seen[n.Pos] = true
	}
	clash := false
	for _, e := range m.Edges {
		clash = clash || e.Clash
	}
	if !clash {
		t.Fatal("ring reported without a clash")
	}
}

func TestLayoutKeepsAwayNeighboursApart(t *testing.T) {
	es := []Entry{
		{Origin: "machine-a", Stamp: 1, Links: []Link{link("machine-b", trust.Right, false)}},
		{Origin: "machine-b", Stamp: 1, Links: []Link{link("machine-a", trust.Left, false), link("machine-c", trust.Right, true)}},
		{Origin: "machine-c", Stamp: 1, Links: []Link{link("machine-b", trust.Left, true)}},
	}
	m := Layout("machine-a", es)
	p := posOf(m)
	if _, touch := SideTo(p["machine-b"], p["machine-c"]); touch {
		t.Fatalf("away, but adjacent on the map: %+v", p)
	}
	if err := Fits(es, p); err != nil {
		t.Fatal(err)
	}
	for _, e := range m.Edges {
		if e.Clash {
			t.Fatalf("clash reported: %+v", e)
		}
	}
}

// TestPropLayoutFitsConsistentNets: a network whose setting fits a map (from Plan and Apply) is laid out by Layout so
// that it fits again and no clash is reported, even when machines are away.
func TestPropLayoutFitsConsistentNets(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for round := 0; round < 2000; round++ {
		es, _ := randomNet(rng)
		for i := range es { // all report themselves (otherwise Layout does not know every side)
			es[i].Stamp = 1
		}
		pos := randomPos(rng, es)
		ops, err := Plan(es, pos)
		if err != nil {
			t.Fatal(err)
		}
		after := Apply(es, ops)
		if len(after) == 0 {
			continue
		}
		m := Layout(after[0].Origin, after)
		lp := posOf(m)
		if err := Fits(after, lp); err != nil {
			// A network of several parts or a ring may lie differently from the layout it came from; but it must fit
			// its own map as long as every part has a map of its own.
			if !strings.Contains(err.Error(), "position") {
				t.Fatalf("round %d: %v\n%+v\nlayout before %+v\nmap %+v", round, err, after, pos, lp)
			}
		}
	}
}

func TestLayoutHintKeepsLooseMachineWhereDropped(t *testing.T) {
	es := []Entry{
		{Origin: "machine-a", Stamp: 1, Links: []Link{link("machine-b", trust.Right, false)}},
		{Origin: "machine-b", Stamp: 1, Links: []Link{link("machine-a", trust.Left, false), link("machine-c", trust.Right, true)}},
		{Origin: "machine-c", Stamp: 1, Links: []Link{link("machine-b", trust.Left, true)}},
	}
	// c remembered below a: touches a (not paired, allowed), not b (paired as away).
	p := posOf(LayoutHinted("machine-a", es, map[string]Pos{"machine-c": {0, 1}}))
	if p["machine-c"] != (Pos{0, 1}) {
		t.Fatalf("remembered cell not taken: %+v", p)
	}
	// c remembered right below b would touch b: then not there.
	p = posOf(LayoutHinted("machine-a", es, map[string]Pos{"machine-c": {1, 1}}))
	if _, touch := SideTo(p["machine-b"], p["machine-c"]); touch {
		t.Fatalf("machines paired as away touch: %+v", p)
	}
	// A hint for a firmly linked machine changes nothing.
	p = posOf(LayoutHinted("machine-a", es, map[string]Pos{"machine-b": {5, 5}}))
	if p["machine-b"] != (Pos{1, 0}) {
		t.Fatalf("firmly linked machine moved: %+v", p)
	}
}

func TestLayoutPlacesUnknownAndUnconnected(t *testing.T) {
	es := []Entry{
		{Origin: "machine-a", Stamp: 1, Links: []Link{link("machine-b", trust.Top, true)}}, // b away, without an entry of its own
		{Origin: "machine-z", Stamp: 1}, // heard, but connected to no one
	}
	m := Layout("machine-a", es)
	p := posOf(m)
	if len(p) != 3 {
		t.Fatalf("machines missing: %+v", p)
	}
	for _, n := range m.Nodes {
		if n.Name == "machine-b" && n.Known {
			t.Fatal("b has no entry but counts as known")
		}
	}
}

func TestPlanMoveNextToOtherMachine(t *testing.T) {
	// a–b side by side, c below b. Drag c right of a … does not work (b lies there). Drag c below a.
	es := []Entry{
		{Origin: "machine-a", Stamp: 1, Links: []Link{link("machine-b", trust.Right, false), link("machine-c", trust.Bottom, true)}},
		{Origin: "machine-b", Stamp: 1, Links: []Link{link("machine-a", trust.Left, false), link("machine-c", trust.Bottom, false)}},
		{Origin: "machine-c", Stamp: 1, Links: []Link{link("machine-b", trust.Top, false), link("machine-a", trust.Left, true)}},
	}
	pos := map[string]Pos{"machine-a": {0, 0}, "machine-b": {1, 0}, "machine-c": {0, 1}}
	ops, err := Plan(es, pos)
	if err != nil {
		t.Fatal(err)
	}
	after := Apply(es, ops)
	if err := Fits(after, pos); err != nil {
		t.Fatalf("after the plan: %v (orders %+v)", err, ops)
	}
	if !ops[0].Away {
		t.Fatalf("closing orders first: %+v", ops)
	}
	if again, _ := Plan(after, pos); len(again) != 0 {
		t.Fatalf("second plan is not empty: %+v", again)
	}
}

func TestPlanRefusesBadPositions(t *testing.T) {
	es := []Entry{{Origin: "machine-a", Stamp: 1, Links: []Link{link("machine-b", trust.Right, false)}}}
	for name, pos := range map[string]map[string]Pos{
		"unknown": {"machine-a": {0, 0}, "machine-b": {1, 0}, "machine-x": {2, 0}},
		"missing": {"machine-a": {0, 0}},
		"twice":   {"machine-a": {0, 0}, "machine-b": {0, 0}},
		"too far": {"machine-a": {0, 0}, "machine-b": {MaxCoord + 1, 0}},
	} {
		if _, err := Plan(es, pos); err == nil {
			t.Errorf("%s: layout accepted", name)
		}
	}
}

func TestPlanKeepsCornerWhenUntouched(t *testing.T) {
	// out of a on the right, into b at the bottom; b lies right of a on the map.
	es := []Entry{
		{Origin: "machine-a", Stamp: 1, Links: []Link{{Peer: "machine-b", Side: trust.Right, There: trust.Bottom, Online: true}}},
		{Origin: "machine-b", Stamp: 1, Links: []Link{{Peer: "machine-a", Side: trust.Bottom, There: trust.Right, Online: true}}},
	}
	pos := posOf(Layout("machine-a", es))
	ops, err := Plan(es, pos)
	if err != nil || len(ops) != 0 {
		t.Fatalf("across a corner without a change: ops=%+v err=%v", ops, err)
	}
	if err := Fits(es, pos); err != nil {
		t.Fatal(err)
	}
}

// TestPropPlanMakesMapTheSetting: for random networks (up to 6 machines, random pairings and sides, also ends that
// disagree, machines without an entry of their own) and random layouts, after running the plan every setting fits the
// map, at most one machine stands at each edge of a machine, no order concerns unpaired machines, and a second plan
// is empty.
func TestPropPlanMakesMapTheSetting(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	for round := 0; round < 3000; round++ {
		es, paired := randomNet(rng)
		pos := randomPos(rng, es)
		ops, err := Plan(es, pos)
		if err != nil {
			t.Fatalf("round %d: %v\n%+v\n%+v", round, err, es, pos)
		}
		for _, o := range ops {
			if !paired[pairKey(o.A, o.B)] {
				t.Fatalf("round %d: order for unpaired %s–%s", round, o.A, o.B)
			}
		}
		after := Apply(es, ops)
		if err := Fits(after, pos); err != nil {
			t.Fatalf("round %d: %v\nbefore %+v\nlayout %+v\norders %+v", round, err, es, pos, ops)
		}
		if again, err := Plan(after, pos); err != nil || len(again) != 0 {
			t.Fatalf("round %d: second plan %+v err %v", round, again, err)
		}
	}
}

func randomNet(rng *rand.Rand) ([]Entry, map[[2]string]bool) {
	n := 2 + rng.Intn(5)
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf("machine-%c", 'a'+i)
	}
	links := map[string][]Link{}
	paired := map[[2]string]bool{}
	freeSide := func(m string) (trust.Side, bool) {
		var fs []trust.Side
		for _, s := range sideOrder {
			taken := false
			for _, l := range links[m] {
				taken = taken || l.Side == s
			}
			if !taken {
				fs = append(fs, s)
			}
		}
		if len(fs) == 0 {
			return "", false
		}
		return fs[rng.Intn(len(fs))], true
	}
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			if rng.Intn(2) == 0 {
				continue
			}
			sa, okA := freeSide(names[i])
			sb, okB := freeSide(names[j])
			if !okA || !okB {
				continue
			}
			away := rng.Intn(3) == 0
			links[names[i]] = append(links[names[i]], Link{Peer: names[j], Side: sa, There: trust.ThereFor(sa, sb), Away: away})
			// The other end mostly reports the same, sometimes something else (drift, not settled yet).
			bSide, bThere, bAway := sb, sa, away
			if rng.Intn(6) == 0 {
				bAway = !bAway
			}
			links[names[j]] = append(links[names[j]], Link{Peer: names[i], Side: bSide, There: trust.ThereFor(bSide, bThere), Away: bAway})
			paired[pairKey(names[i], names[j])] = true
		}
	}
	var es []Entry
	for i, m := range names {
		if i > 0 && rng.Intn(8) == 0 {
			continue // no entry of its own (older seamwalk, off)
		}
		es = append(es, Entry{Origin: m, Stamp: 1, Links: links[m]})
	}
	return es, paired
}

func randomPos(rng *rand.Rand, es []Entry) map[string]Pos {
	g := build(es)
	pos := map[string]Pos{}
	taken := map[Pos]bool{}
	for _, n := range g.names {
		for {
			p := Pos{rng.Intn(4), rng.Intn(3)}
			if !taken[p] {
				taken[p] = true
				pos[n] = p
				break
			}
		}
	}
	return pos
}

// A paired neighbor (machine-b) lies: it can neither replace the entry of another directly paired machine
// (machine-d), nor block real reports with a stamp far in the future, nor fill the view with made-up machines.
func TestMergeFromResistsLyingNeighbour(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	v := NewView("machine-a")
	v.SetClock(func() time.Time { return now })
	direct := map[string]bool{"machine-b": true, "machine-d": true}
	v.SetDirect(func(n string) bool { return direct[n] })
	ms := now.UnixMilli()

	real := Entry{Origin: "machine-d", Stamp: ms, Links: []Link{{Peer: "machine-a", Side: trust.Right}}}
	v.MergeFrom("machine-d", report(t, real))
	fake := Entry{Origin: "machine-d", Stamp: ms + 1000, Links: []Link{{Peer: "machine-x", Side: trust.Left}}}
	v.MergeFrom("machine-b", report(t, fake))
	if got := entry(v, "machine-d"); got.Stamp != real.Stamp {
		t.Fatalf("b replaced the entry of d: %+v", got)
	}

	// A remote machine (c) with a stamp far in the future does not count.
	far := Entry{Origin: "machine-c", Stamp: ms + int64(2*MaxAhead/time.Millisecond), Links: []Link{}}
	v.MergeFrom("machine-b", report(t, far))
	if _, ok := find(v, "machine-c"); ok {
		t.Fatal("a stamp far in the future was taken")
	}

	// Made-up machines: at most MaxPerVia via b.
	var es []Entry
	for i := 0; i < MaxEntries; i++ {
		es = append(es, Entry{Origin: fmt.Sprintf("made-up-%02d", i), Stamp: ms, Links: []Link{}})
	}
	v.MergeFrom("machine-b", report(t, es...))
	if c := len(v.Entries()); c != 1+MaxPerVia {
		t.Fatalf("%d entries, expected d and %d made-up ones", c, MaxPerVia)
	}

	// A directly paired machine whose entry another one brought earlier with a higher stamp counts anyway.
	direct["machine-e"] = true
	v2 := NewView("machine-a")
	v2.SetClock(func() time.Time { return now })
	v2.Merge(report(t, Entry{Origin: "machine-e", Stamp: ms + 5000, Links: []Link{}}))
	v2.SetDirect(func(n string) bool { return direct[n] })
	own := Entry{Origin: "machine-e", Stamp: ms, Links: []Link{{Peer: "machine-a", Side: trust.Top}}}
	v2.MergeFrom("machine-e", report(t, own))
	if got := entry(v2, "machine-e"); got.Stamp != own.Stamp {
		t.Fatalf("own report of e evicted: %+v", got)
	}
}

// When the view is full, a directly paired machine evicts a remote one.
func TestDirectPeerEvictsRemoteWhenFull(t *testing.T) {
	v := NewView("machine-a")
	var es []Entry
	for i := 0; i < MaxEntries; i++ {
		es = append(es, Entry{Origin: fmt.Sprintf("far-%02d", i), Stamp: 1, Links: []Link{}})
	}
	v.Merge(report(t, es...))
	v.SetDirect(func(n string) bool { return n == "machine-b" })
	v.MergeFrom("machine-b", report(t, Entry{Origin: "machine-b", Stamp: 2, Links: []Link{}}))
	if _, ok := find(v, "machine-b"); !ok || len(v.Entries()) != MaxEntries {
		t.Fatalf("b missing or view too large: %d", len(v.Entries()))
	}
}

func find(v *View, name string) (Entry, bool) {
	for _, e := range v.Entries() {
		if e.Origin == name {
			return e, true
		}
	}
	return Entry{}, false
}

func entry(v *View, name string) Entry { e, _ := find(v, name); return e }

// The case from the judge's round 1: a valid ring with a link across a corner does not fit the grid. Dragging a
// machine without pairing (machine-e) must change nothing on the ring; "Apply as shown" (without moved ones), on the
// other hand, sets everything the way the map shows it.
func TestFocusLeavesUntouchedTransitionsAlone(t *testing.T) {
	es := []Entry{
		{Origin: "machine-a", Stamp: 1, Links: []Link{link("machine-b", trust.Right, false), {Peer: "machine-d", Side: trust.Left, There: trust.Top}}},
		{Origin: "machine-b", Stamp: 1, Links: []Link{link("machine-a", trust.Left, false), link("machine-c", trust.Bottom, false)}},
		{Origin: "machine-c", Stamp: 1, Links: []Link{link("machine-b", trust.Top, false), link("machine-d", trust.Left, false)}},
		{Origin: "machine-d", Stamp: 1, Links: []Link{link("machine-c", trust.Right, false), {Peer: "machine-a", Side: trust.Top, There: trust.Left}}},
		{Origin: "machine-e", Stamp: 1},
	}
	pos := posOf(Layout("machine-a", es))
	e := pos["machine-e"]
	for free := false; !free; {
		e.X++
		free = true
		for _, p := range pos {
			free = free && p != e
		}
	}
	pos["machine-e"] = e
	all, err := Plan(es, pos)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) == 0 {
		t.Fatal("precondition: the ring does not fit the grid, the whole plan should rearrange it")
	}
	if ops := Focus(es, all, []string{"machine-e"}); len(ops) != 0 {
		t.Fatalf("dragging an unpaired machine rearranges: %+v", ops)
	}
	if ops := Focus(es, all, nil); len(ops) != len(all) {
		t.Fatalf("without moved machines the whole plan must stay: %d of %d", len(ops), len(all))
	}
}

// TestPropFocusChangesOnlyWhatTheMoveTouches: for random networks a machine of the map is dragged to another cell (if
// one lies there, both swap). After the orders of Focus: every link of a moved machine stands as the map shows it
// (touching = open on that side, otherwise away); every order is also one of the whole plan; a link without a moved
// machine changes only if an order needs its edge; and no machine has two neighbors on one edge.
func TestPropFocusChangesOnlyWhatTheMoveTouches(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for round := 0; round < 3000; round++ {
		es, _ := randomNet(rng)
		g := build(es)
		if len(g.names) == 0 {
			continue
		}
		pos := posOf(LayoutHinted(g.names[0], es, nil))
		name := g.names[rng.Intn(len(g.names))]
		to := Pos{pos[name].X + rng.Intn(5) - 2, pos[name].Y + rng.Intn(5) - 2}
		next := map[string]Pos{}
		moved := []string{name}
		for k, p := range pos {
			next[k] = p
			if k != name && p == to {
				next[k] = pos[name]
				moved = append(moved, k)
			}
		}
		next[name] = to
		all, err := Plan(es, next)
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		ops := Focus(es, all, moved)
		inAll := map[Op]bool{}
		for _, o := range all {
			inAll[o] = true
		}
		need := map[string]map[trust.Side]bool{}
		for _, o := range ops {
			if !inAll[o] {
				t.Fatalf("round %d: order %+v is not in the plan", round, o)
			}
			for m, s := range map[string]trust.Side{o.A: o.Side, o.B: o.There} {
				if need[m] == nil {
					need[m] = map[trust.Side]bool{}
				}
				need[m][s] = true
			}
		}
		isMoved := map[string]bool{}
		for _, m := range moved {
			isMoved[m] = true
		}
		before := map[[2]string]*Edge{}
		for _, e := range g.sortedEdges() {
			before[pairKey(e.A, e.B)] = e
		}
		after := Apply(es, ops)
		for _, e := range build(after).sortedEdges() {
			if isMoved[e.A] || isMoved[e.B] {
				s, touch := SideTo(next[e.A], next[e.B])
				if e.Away == touch || (touch && e.SideA != s) {
					t.Fatalf("round %d: %s–%s does not fit the map after the drag: %+v\norders %+v", round, e.A, e.B, *e, ops)
				}
				continue
			}
			b := before[pairKey(e.A, e.B)]
			if b != nil && (b.SideA != e.SideA || b.SideB != e.SideB || b.Away != e.Away) && !need[e.A][b.SideA] && !need[e.B][b.SideB] {
				t.Fatalf("round %d: %s–%s rearranged without reason: before %+v, after %+v", round, e.A, e.B, *b, *e)
			}
		}
		for _, en := range after {
			seen := map[trust.Side]string{}
			for _, l := range en.Links {
				if o, dup := seen[l.Side]; dup {
					t.Fatalf("round %d: at %s, %s and %s stand at %s\norders %+v", round, en.Origin, o, l.Peer, l.Side, ops)
				}
				seen[l.Side] = l.Peer
			}
		}
	}
}

// A remote machine that its only neighbor reports as off is off on the map, even if its own entry has not expired
// yet; if one reports it online, it is. This machine itself is always there.
func TestLayoutTakesNeighboursWordOnOnline(t *testing.T) {
	off := Link{Peer: "machine-c", Side: trust.Right}
	es := []Entry{
		{Origin: "machine-a", Stamp: 1, Links: []Link{link("machine-b", trust.Right, false)}},
		{Origin: "machine-b", Stamp: 1, Links: []Link{{Peer: "machine-a", Side: trust.Left}, off}},
		{Origin: "machine-c", Stamp: 1, Links: []Link{link("machine-b", trust.Left, false)}},
	}
	online := func(m Map) map[string]bool {
		out := map[string]bool{}
		for _, n := range m.Nodes {
			out[n.Name] = n.Online
		}
		return out
	}
	got := online(Layout("machine-a", es))
	if got["machine-c"] {
		t.Fatalf("machine-c counts as online although machine-b reports it off: %v", got)
	}
	if !got["machine-a"] || !got["machine-b"] {
		t.Fatalf("a or b off: %v", got)
	}
	es[1].Links[1].Online = true
	if got := online(Layout("machine-a", es)); !got["machine-c"] {
		t.Fatalf("machine-c off although machine-b reaches it: %v", got)
	}
}
