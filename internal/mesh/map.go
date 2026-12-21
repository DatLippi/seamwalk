// Map and plan: the map puts every machine on a cell of a grid, so that paired machines with an open link lie next to
// each other. Per link the map follows the side at machine A (the smaller one by name); across a corner B may have an
// edge other than the opposite side. Plan works out the links from a new layout of the map: the map is the setting.
// Two paired machines that touch have the link on that side; two paired ones that do not touch are away (link
// closed). Machines that are not paired never have a link.

package mesh

import (
	"fmt"
	"sort"

	"github.com/datlippi/seamwalk/internal/trust"
)

// Pos is a cell of the grid; x grows to the right, y downward.
type Pos struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// MaxCoord limits the cells a new layout may name.
const MaxCoord = 64

var sideOrder = []trust.Side{trust.Left, trust.Right, trust.Top, trust.Bottom}

// Step is the step to the neighboring cell at side.
func Step(side trust.Side) Pos {
	switch side {
	case trust.Left:
		return Pos{-1, 0}
	case trust.Right:
		return Pos{1, 0}
	case trust.Top:
		return Pos{0, -1}
	case trust.Bottom:
		return Pos{0, 1}
	}
	return Pos{}
}

func (p Pos) add(q Pos) Pos { return Pos{p.X + q.X, p.Y + q.Y} }

// SideTo says on which side of a the cell b lies; ok is false if they do not touch.
func SideTo(a, b Pos) (trust.Side, bool) {
	for _, s := range sideOrder {
		if a.add(Step(s)) == b {
			return s, true
		}
	}
	return "", false
}

// Edge is a link between two paired machines (A < B by name).
type Edge struct {
	A      string     `json:"a"`
	B      string     `json:"b"`
	SideA  trust.Side `json:"side_a"` // where B stands as seen from A
	SideB  trust.Side `json:"side_b"` // where A stands as seen from B
	Away   bool       `json:"away,omitempty"`
	Drift  bool       `json:"drift,omitempty"` // A and B report it differently (settles at the ping)
	Clash  bool       `json:"clash,omitempty"` // does not fit the layout on the map (ring, cell taken twice)
	Online bool       `json:"online,omitempty"`
}

func (e Edge) sideAt(m string) trust.Side {
	if m == e.A {
		return e.SideA
	}
	return e.SideB
}

// stepFrom is the step on the map from m to the other end. The map always follows the side at A: across a corner the
// two ends report different sides, and only one can fit the map.
func (e Edge) stepFrom(m string) Pos {
	if m == e.A {
		return Step(e.SideA)
	}
	return Step(e.SideA.Opposite())
}

func (e Edge) other(m string) string {
	if m == e.A {
		return e.B
	}
	return e.A
}

// Node is a machine on the map.
type Node struct {
	Name  string `json:"name"`
	Pos   Pos    `json:"pos"`
	Known bool   `json:"known"` // it reported an entry itself (otherwise only named as a neighbor)
	Seat  bool   `json:"seat,omitempty"`
	Off   bool   `json:"shifted,omitempty"` // its cell was taken; it lies next to it
	// Online: it is reporting itself right now (entries expire after Expiry), or a neighbor reached it last.
	Online bool `json:"online"`
}

// Map is the map of the network.
type Map struct {
	Nodes []Node `json:"machines"`
	Edges []Edge `json:"links"`
}

// graph collects machines and links from the entries.
type graph struct {
	entries map[string]Entry
	names   []string
	edges   map[[2]string]*Edge
}

func pairKey(a, b string) [2]string {
	if a > b {
		a, b = b, a
	}
	return [2]string{a, b}
}

func build(es []Entry) graph {
	g := graph{entries: map[string]Entry{}, edges: map[[2]string]*Edge{}}
	seen := map[string]bool{}
	add := func(n string) {
		if !seen[n] {
			seen[n] = true
			g.names = append(g.names, n)
		}
	}
	for _, e := range es {
		if e.Check() != nil {
			continue
		}
		if _, dup := g.entries[e.Origin]; dup {
			continue
		}
		g.entries[e.Origin] = e
		add(e.Origin)
	}
	for _, e := range es {
		if g.entries[e.Origin].Stamp != e.Stamp || e.Check() != nil {
			continue
		}
		for _, l := range e.Links {
			add(l.Peer)
			k := pairKey(e.Origin, l.Peer)
			ed, ok := g.edges[k]
			if !ok {
				ed = &Edge{A: k[0], B: k[1]}
				g.edges[k] = ed
				if e.Origin == ed.A {
					ed.SideA, ed.SideB = l.Side, l.ThereSide()
				} else {
					ed.SideB, ed.SideA = l.Side, l.ThereSide()
				}
				ed.Away, ed.Online = l.Away, l.Online
				continue
			}
			// The second report: each machine's own side comes from its own entry.
			mineA := e.Origin == ed.A
			if (mineA && (ed.SideA != l.Side || ed.SideB != l.ThereSide())) || (!mineA && (ed.SideB != l.Side || ed.SideA != l.ThereSide())) || ed.Away != l.Away {
				ed.Drift = true
			}
			if mineA {
				ed.SideA = l.Side
			} else {
				ed.SideB = l.Side
			}
			ed.Away = ed.Away || l.Away
			ed.Online = ed.Online || l.Online
		}
	}
	sort.Strings(g.names)
	return g
}

// sortedEdges returns the links sorted by name.
func (g graph) sortedEdges() []*Edge {
	out := make([]*Edge, 0, len(g.edges))
	for _, e := range g.edges {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].A != out[j].A {
			return out[i].A < out[j].A
		}
		return out[i].B < out[j].B
	})
	return out
}

// edgesOf returns the links of m, ordered by the side at m (left, right, top, bottom), then by name.
func (g graph) edgesOf(m string) []*Edge {
	var out []*Edge
	for _, e := range g.sortedEdges() {
		if e.A == m || e.B == m {
			out = append(out, e)
		}
	}
	rank := map[trust.Side]int{trust.Left: 0, trust.Right: 1, trust.Top: 2, trust.Bottom: 3}
	sort.SliceStable(out, func(i, j int) bool { return rank[out[i].sideAt(m)] < rank[out[j].sideAt(m)] })
	return out
}

// nearestFree returns the free cell closest to from (Manhattan distance, then a fixed order).
func nearestFree(from Pos, taken map[Pos]string) Pos {
	if _, ok := taken[from]; !ok {
		return from
	}
	for d := 1; ; d++ {
		for dy := -d; dy <= d; dy++ {
			r := d - abs(dy)
			for _, dx := range []int{r, -r} {
				p := Pos{from.X + dx, from.Y + dy}
				if _, ok := taken[p]; !ok {
					return p
				}
				if r == 0 {
					break
				}
			}
		}
	}
}

// pairedWith returns all machines m is paired with.
func (g graph) pairedWith(m string) map[string]bool {
	out := map[string]bool{}
	for _, e := range g.edges {
		if e.A == m {
			out[e.B] = true
		} else if e.B == m {
			out[e.A] = true
		}
	}
	return out
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// Layout lays out the map: self at (0,0), its neighbors with an open link at their side, their neighbors further out
// and so on (breadth-first search). If a cell is taken (ring, clash), the machine lies on the nearest free cell and
// counts as shifted. Parts of the network that hang on only through away links lie as a whole with a gap next to their
// neighbor, so that no machine touches one it is paired with as away; completely unconnected ones go to the right.
func Layout(self string, es []Entry) Map { return LayoutHinted(self, es, nil) }

// LayoutHinted is Layout with remembered cells (hints, relative to self): a part of the network that does not hang
// firmly on self (away or not connected at all) lies where it was last dragged, as long as it fits there. So a
// machine also stays next to one it is not paired with.
func LayoutHinted(self string, es []Entry, hints map[string]Pos) Map {
	g := build(es)
	if !contains(g.names, self) {
		g.names = append(g.names, self)
		sort.Strings(g.names)
	}
	pos := map[string]Pos{}
	taken := map[Pos]string{}
	off := map[string]bool{}
	placed := map[string]bool{}
	// shape lays out the part around root (open links) relative to root.
	shape := func(root string) map[string]Pos {
		rel := map[string]Pos{root: {}}
		used := map[Pos]string{{}: root}
		queue := []string{root}
		for len(queue) > 0 {
			m := queue[0]
			queue = queue[1:]
			for _, e := range g.edgesOf(m) {
				o := e.other(m)
				if _, done := rel[o]; done || e.Away || placed[o] {
					continue
				}
				want := rel[m].add(e.stepFrom(m))
				q := nearestFree(want, used)
				if q != want {
					off[o] = true
				}
				rel[o], used[q] = q, o
				queue = append(queue, o)
			}
		}
		return rel
	}
	fits := func(rel map[string]Pos, at Pos) bool {
		for n, r := range rel {
			p := r.add(at)
			if _, t := taken[p]; t {
				return false
			}
			paired := g.pairedWith(n)
			for _, sd := range sideOrder {
				if o, t := taken[p.add(Step(sd))]; t && paired[o] {
					return false // would touch a machine paired as away
				}
			}
		}
		return true
	}
	put := func(rel map[string]Pos, want Pos) {
		at := want
		for d := 0; d < 4*MaxCoord && !fits(rel, at); d++ {
			found := false
			for dy := -d; dy <= d && !found; dy++ {
				r := d - abs(dy)
				for _, dx := range []int{r, -r} {
					if c := (Pos{want.X + dx, want.Y + dy}); fits(rel, c) {
						at, found = c, true
						break
					}
					if r == 0 {
						break
					}
				}
			}
			if found {
				break
			}
		}
		for n, r := range rel {
			p := r.add(at)
			pos[n], taken[p], placed[n] = p, n, true
		}
	}
	put(shape(self), Pos{})
	for {
		// A part that hangs away on a placed machine: one cell apart in its direction.
		var next *Edge
		for _, e := range g.sortedEdges() {
			if placed[e.A] != placed[e.B] {
				next = e
				break
			}
		}
		if next != nil {
			m, o := next.A, next.B
			if placed[o] {
				m, o = o, m
			}
			rel := shape(o)
			want := pos[m].add(next.stepFrom(m)).add(next.stepFrom(m))
			if h, ok := hints[o]; ok {
				want = h
			}
			put(rel, want)
			continue
		}
		var rest string
		for _, n := range g.names {
			if !placed[n] {
				rest = n
				break
			}
		}
		if rest == "" {
			break
		}
		maxX := 0
		for p := range taken {
			if p.X > maxX {
				maxX = p.X
			}
		}
		want := Pos{maxX + 2, 0}
		if h, ok := hints[rest]; ok {
			want = h
		}
		put(shape(rest), want)
	}
	m := Map{Nodes: []Node{}, Edges: []Edge{}}
	// Online: what its neighbors report about it counts before its own entry. That lives on after shutdown until
	// Expiry, the neighbors notice it after two pings (judge round 2, F1).
	reached, reported := map[string]bool{}, map[string]bool{}
	for _, e := range es {
		for _, l := range e.Links {
			reached[l.Peer] = reached[l.Peer] || l.Online
			reported[l.Peer] = true
		}
	}
	for _, n := range g.names {
		_, known := g.entries[n]
		online := known
		if reported[n] && n != self {
			online = reached[n]
		}
		m.Nodes = append(m.Nodes, Node{Name: n, Pos: pos[n], Known: known, Seat: g.entries[n].Seat, Off: off[n], Online: online || n == self})
	}
	for _, e := range g.sortedEdges() {
		ed := *e
		s, touch := SideTo(pos[e.A], pos[e.B])
		if (!ed.Away && (!touch || s != ed.SideA)) || (ed.Away && touch) {
			ed.Clash = true // does not fit the map: open but not adjacent, or adjacent but away
		}
		m.Edges = append(m.Edges, ed)
	}
	return m
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// Op is an order for a link: A puts B at Side, A then stands at There at B, Away closes it.
type Op struct {
	A     string     `json:"a"`
	B     string     `json:"b"`
	Side  trust.Side `json:"side"`
	There trust.Side `json:"there"`
	Away  bool       `json:"away,omitempty"`
}

// Swap returns the same order as seen from B.
func (o Op) Swap() Op { return Op{A: o.B, B: o.A, Side: o.There, There: o.Side, Away: o.Away} }

// Plan works out, from a new layout of all machines, the orders after which the map is the setting. pos must name
// every machine of the map, no other, and every cell at most once. Orders that close a link come first: they free
// edges that others need.
func Plan(es []Entry, pos map[string]Pos) ([]Op, error) {
	g := build(es)
	cells := map[Pos]string{}
	for n, p := range pos {
		if !contains(g.names, n) {
			return nil, fmt.Errorf("%q is not on the map", n)
		}
		if abs(p.X) > MaxCoord || abs(p.Y) > MaxCoord {
			return nil, fmt.Errorf("cell of %s lies outside the map", n)
		}
		if o, dup := cells[p]; dup {
			return nil, fmt.Errorf("%s and %s lie on the same cell", o, n)
		}
		cells[p] = n
	}
	for _, n := range g.names {
		if _, ok := pos[n]; !ok {
			return nil, fmt.Errorf("position of %s missing", n)
		}
	}
	type want struct{ a, b trust.Side }
	wanted := map[[2]string]*want{}
	used := map[string]map[trust.Side]bool{}
	use := func(m string, s trust.Side) {
		if used[m] == nil {
			used[m] = map[trust.Side]bool{}
		}
		used[m][s] = true
	}
	free := func(m string, s trust.Side) bool { return !used[m][s] }
	edges := g.sortedEdges()
	// 1. Links between machines that touch: on the side of the map. Across a corner (the side at A fits the map, the
	// side at B is not the opposite side) the edge at B stays if it stays free there.
	var corners []*Edge
	geo := map[string]map[trust.Side]bool{} // sides where a neighbor lies on the map: never for across a corner
	for _, e := range edges {
		if s, touch := SideTo(pos[e.A], pos[e.B]); touch {
			for m, x := range map[string]trust.Side{e.A: s, e.B: s.Opposite()} {
				if geo[m] == nil {
					geo[m] = map[trust.Side]bool{}
				}
				geo[m][x] = true
			}
		}
	}
	for _, e := range edges {
		s, touch := SideTo(pos[e.A], pos[e.B])
		if !touch {
			continue
		}
		w := &want{a: s, b: s.Opposite()}
		wanted[pairKey(e.A, e.B)] = w
		use(e.A, w.a)
		if !e.Away && e.SideA == s && e.SideB != s.Opposite() {
			corners = append(corners, e)
			continue
		}
		use(e.B, w.b)
	}
	for _, e := range corners {
		w := wanted[pairKey(e.A, e.B)]
		if free(e.B, e.SideB) && !geo[e.B][e.SideB] {
			w.b = e.SideB
		}
		if !free(e.B, w.b) {
			return nil, fmt.Errorf("at %s the edge %s is taken twice", e.B, w.b)
		}
		use(e.B, w.b)
	}
	// 2. Away: paired but not adjacent. The previous edge stays if it is free, otherwise the first free one.
	pick := func(m string, cur trust.Side) (trust.Side, error) {
		if cur != "" && free(m, cur) {
			use(m, cur)
			return cur, nil
		}
		for _, s := range sideOrder {
			if free(m, s) {
				use(m, s)
				return s, nil
			}
		}
		return "", fmt.Errorf("%s has more than %d links", m, MaxLinks)
	}
	for _, e := range edges {
		if wanted[pairKey(e.A, e.B)] != nil {
			continue
		}
		a, err := pick(e.A, e.SideA)
		if err != nil {
			return nil, err
		}
		b, err := pick(e.B, e.SideB)
		if err != nil {
			return nil, err
		}
		wanted[pairKey(e.A, e.B)] = &want{a: a, b: b}
	}
	var closing, rest []Op
	for _, e := range edges {
		w := wanted[pairKey(e.A, e.B)]
		_, touch := SideTo(pos[e.A], pos[e.B])
		away := !touch
		if w.a == e.SideA && w.b == e.SideB && away == e.Away && !e.Drift {
			continue
		}
		op := Op{A: e.A, B: e.B, Side: w.a, There: w.b, Away: away}
		if away {
			closing = append(closing, op)
		} else {
			rest = append(rest, op)
		}
	}
	return append(closing, rest...), nil
}

// Focus keeps of a plan's orders only those a drag really needs: every link of a moved machine and every one whose
// current edge a kept order takes (until nothing more is added). Everything else stays as it is, including what did
// not fit the map before (ring, across a corner, drift): only "Apply as shown" (without moved) straightens that.
// Without moved the whole plan stays.
func Focus(es []Entry, ops []Op, moved []string) []Op {
	if len(moved) == 0 {
		return ops
	}
	g := build(es)
	cur := map[[2]string]*Edge{}
	for _, e := range g.sortedEdges() {
		cur[pairKey(e.A, e.B)] = e
	}
	isMoved := map[string]bool{}
	for _, m := range moved {
		isMoved[m] = true
	}
	keep := make([]bool, len(ops))
	taken := map[string]map[trust.Side]string{} // machine → edge → partner of a kept order
	take := func(o Op) {
		for m, x := range map[string][2]string{o.A: {string(o.Side), o.B}, o.B: {string(o.There), o.A}} {
			if taken[m] == nil {
				taken[m] = map[trust.Side]string{}
			}
			taken[m][trust.Side(x[0])] = x[1]
		}
	}
	for i, o := range ops {
		if isMoved[o.A] || isMoved[o.B] {
			keep[i] = true
			take(o)
		}
	}
	for grew := true; grew; {
		grew = false
		for i, o := range ops {
			if keep[i] {
				continue
			}
			e := cur[pairKey(o.A, o.B)]
			if e == nil {
				continue
			}
			for _, m := range []string{e.A, e.B} {
				if p, ok := taken[m][e.sideAt(m)]; ok && p != e.other(m) {
					keep[i] = true
				}
			}
			if keep[i] {
				take(o)
				grew = true
			}
		}
	}
	var out []Op
	for i, o := range ops {
		if keep[i] {
			out = append(out, o)
		}
	}
	return out
}

// Apply runs orders on entries the way the machines would (for tests and the preview): at A and at B the link then
// stands as the order says. Machines without an entry stay without.
func Apply(es []Entry, ops []Op) []Entry {
	out := make([]Entry, len(es))
	idx := map[string]int{}
	for i, e := range es {
		out[i] = Entry{Origin: e.Origin, Stamp: e.Stamp, Seat: e.Seat, Links: append([]Link(nil), e.Links...)}
		idx[e.Origin] = i
	}
	set := func(m, peer string, side, there trust.Side, away bool) {
		i, ok := idx[m]
		if !ok {
			return
		}
		for j, l := range out[i].Links {
			if l.Peer == peer {
				out[i].Links[j] = Link{Peer: peer, Side: side, There: trust.ThereFor(side, there), Away: away, Online: l.Online}
			}
		}
	}
	for _, o := range ops {
		set(o.A, o.B, o.Side, o.There, o.Away)
		set(o.B, o.A, o.There, o.Side, o.Away)
	}
	return out
}

// Fits checks whether the entries fit the layout: paired machines that touch have the link open and at A on the side
// of the map (across a corner B may have another edge); paired ones that do not touch are away; both ends report the
// same; at most one link per machine and edge.
func Fits(es []Entry, pos map[string]Pos) error {
	for _, e := range es {
		if err := e.Check(); err != nil {
			return err
		}
	}
	g := build(es)
	for _, e := range g.sortedEdges() {
		p, okA := pos[e.A]
		q, okB := pos[e.B]
		if !okA || !okB {
			return fmt.Errorf("position of %s or %s missing", e.A, e.B)
		}
		s, touch := SideTo(p, q)
		switch {
		case e.Drift:
			return fmt.Errorf("%s and %s report the link differently", e.A, e.B)
		case touch && e.Away:
			return fmt.Errorf("%s and %s touch, but the link is closed", e.A, e.B)
		case touch && e.SideA != s:
			return fmt.Errorf("%s sees %s %s, on the map it lies %s", e.A, e.B, e.SideA, s)
		case !touch && !e.Away:
			return fmt.Errorf("%s and %s do not touch, but the link is open", e.A, e.B)
		}
	}
	return nil
}
