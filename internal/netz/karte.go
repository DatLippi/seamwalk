// Karte und Plan: Die Karte legt jeden Rechner auf ein Feld eines Rasters, so dass gekoppelte Rechner mit offenem
// Übergang nebeneinander liegen. Plan rechnet aus einer neuen Lage der Karte die Übergänge aus: Die Karte ist die
// Einstellung. Zwei gekoppelte Rechner, die sich berühren, haben den Übergang an dieser Seite; zwei gekoppelte, die
// sich nicht berühren, stehen abseits (Übergang zu). Rechner, die nicht gekoppelt sind, haben nie einen Übergang.

package netz

import (
	"fmt"
	"sort"

	"github.com/datlippi/seamwalk/internal/trust"
)

// Pos ist ein Feld des Rasters; x wächst nach rechts, y nach unten.
type Pos struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// MaxCoord begrenzt die Felder, die eine neue Lage nennen darf.
const MaxCoord = 64

var sideOrder = []trust.Side{trust.Left, trust.Right, trust.Top, trust.Bottom}

// Step ist der Schritt zum Nachbarfeld an side.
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

// SideTo sagt, an welcher Seite von a das Feld b liegt; ok ist false, wenn sie sich nicht berühren.
func SideTo(a, b Pos) (trust.Side, bool) {
	for _, s := range sideOrder {
		if a.add(Step(s)) == b {
			return s, true
		}
	}
	return "", false
}

// Edge ist ein Übergang zwischen zwei gekoppelten Rechnern (A < B nach Namen).
type Edge struct {
	A      string     `json:"a"`
	B      string     `json:"b"`
	SideA  trust.Side `json:"seite_a"` // wo B von A aus steht
	SideB  trust.Side `json:"seite_b"` // wo A von B aus steht
	Away   bool       `json:"abseits,omitempty"`
	Drift  bool       `json:"abweichung,omitempty"`  // A und B melden ihn verschieden (gleicht sich beim Ping ab)
	Clash  bool       `json:"widerspruch,omitempty"` // passt nicht zur Lage auf der Karte (Ring, doppelt belegtes Feld)
	Online bool       `json:"erreichbar,omitempty"`
}

func (e Edge) sideAt(m string) trust.Side {
	if m == e.A {
		return e.SideA
	}
	return e.SideB
}

func (e Edge) other(m string) string {
	if m == e.A {
		return e.B
	}
	return e.A
}

// Node ist ein Rechner auf der Karte.
type Node struct {
	Name  string `json:"name"`
	Pos   Pos    `json:"lage"`
	Known bool   `json:"bekannt"` // er hat selbst einen Eintrag gemeldet (sonst nur als Nachbar genannt)
	Seat  bool   `json:"platz,omitempty"`
	Off   bool   `json:"versetzt,omitempty"` // sein Feld war belegt; er liegt daneben
	// Online: er meldet gerade selbst (Einträge verfallen nach Expiry), oder ein Nachbar hat ihn zuletzt erreicht.
	Online bool `json:"erreichbar"`
}

// Map ist die Karte des Netzes.
type Map struct {
	Nodes []Node `json:"rechner"`
	Edges []Edge `json:"uebergaenge"`
}

// graph sammelt Rechner und Übergänge aus den Einträgen.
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
		if g.entries[e.Origin].Stand != e.Stand || e.Check() != nil {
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
			// Der zweite Bericht: Die eigene Seite jedes Rechners kommt aus seinem eigenen Eintrag.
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

// sortedEdges liefert die Übergänge nach Namen sortiert.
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

// edgesOf liefert die Übergänge von m, nach der Seite bei m geordnet (links, rechts, oben, unten), dann nach Namen.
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

// nearestFree liefert das freie Feld, das from am nächsten liegt (Manhattan-Abstand, dann feste Reihenfolge).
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

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// Layout legt die Karte: self auf (0,0), seine Nachbarn mit offenem Übergang an ihre Seite, deren Nachbarn weiter
// außen und so fort (Breitensuche). Ist ein Feld belegt (Ring, Widerspruch), liegt der Rechner auf dem nächsten freien
// Feld und gilt als versetzt. Rechner, die nur abseits angebunden sind, liegen neben ihrem Nachbarn; ganz
// unverbundene rechts neben der Karte.
func Layout(self string, es []Entry) Map {
	g := build(es)
	pos := map[string]Pos{}
	taken := map[Pos]string{}
	off := map[string]bool{}
	place := func(n string, p Pos, geometric bool) {
		q := nearestFree(p, taken)
		if q != p && geometric {
			off[n] = true
		}
		pos[n], taken[q] = q, n
	}
	bfs := func(start string) {
		queue := []string{start}
		for len(queue) > 0 {
			m := queue[0]
			queue = queue[1:]
			for _, e := range g.edgesOf(m) {
				o := e.other(m)
				if e.Away {
					continue
				}
				if _, done := pos[o]; done {
					continue
				}
				place(o, pos[m].add(Step(e.sideAt(m))), true)
				queue = append(queue, o)
			}
		}
	}
	if !contains(g.names, self) {
		g.names = append(g.names, self)
		sort.Strings(g.names)
	}
	place(self, Pos{}, false)
	bfs(self)
	for {
		// Abseits angebundene Rechner neben ihren schon gelegten Nachbarn.
		progress := false
		for _, e := range g.sortedEdges() {
			_, pa := pos[e.A]
			_, pb := pos[e.B]
			if pa == pb {
				continue
			}
			m, o := e.A, e.B
			if pb {
				m, o = e.B, e.A
			}
			place(o, pos[m].add(Step(e.sideAt(m))), false)
			bfs(o)
			progress = true
		}
		if progress {
			continue
		}
		// Ganz unverbundene rechts neben die Karte.
		var rest string
		for _, n := range g.names {
			if _, ok := pos[n]; !ok {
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
		place(rest, Pos{maxX + 2, 0}, false)
		bfs(rest)
	}
	m := Map{Nodes: []Node{}, Edges: []Edge{}}
	reached := map[string]bool{}
	for _, e := range es {
		for _, l := range e.Links {
			reached[l.Peer] = reached[l.Peer] || l.Online
		}
	}
	for _, n := range g.names {
		_, known := g.entries[n]
		m.Nodes = append(m.Nodes, Node{Name: n, Pos: pos[n], Known: known, Seat: g.entries[n].Seat, Off: off[n], Online: known || reached[n]})
	}
	for _, e := range g.sortedEdges() {
		ed := *e
		s, touch := SideTo(pos[e.A], pos[e.B])
		if !ed.Away && (!touch || (s != ed.SideA && s.Opposite() != ed.SideB)) {
			ed.Clash = true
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

// Op ist ein Auftrag für einen Übergang: A stellt B an Side, A steht dann bei B an There, Away schließt ihn.
type Op struct {
	A     string     `json:"a"`
	B     string     `json:"b"`
	Side  trust.Side `json:"seite"`
	There trust.Side `json:"drueben"`
	Away  bool       `json:"abseits,omitempty"`
}

// Swap liefert denselben Auftrag von B aus gesehen.
func (o Op) Swap() Op { return Op{A: o.B, B: o.A, Side: o.There, There: o.Side, Away: o.Away} }

// Plan rechnet aus einer neuen Lage aller Rechner die Aufträge aus, nach denen die Karte die Einstellung ist. pos muss
// jeden Rechner der Karte nennen, keinen anderen, und jedes Feld höchstens einmal. Aufträge, die einen Übergang
// schließen, kommen zuerst: Sie machen Kanten frei, die andere brauchen.
func Plan(es []Entry, pos map[string]Pos) ([]Op, error) {
	g := build(es)
	cells := map[Pos]string{}
	for n, p := range pos {
		if !contains(g.names, n) {
			return nil, fmt.Errorf("%q ist nicht auf der Karte", n)
		}
		if abs(p.X) > MaxCoord || abs(p.Y) > MaxCoord {
			return nil, fmt.Errorf("Feld von %s liegt außerhalb der Karte", n)
		}
		if o, dup := cells[p]; dup {
			return nil, fmt.Errorf("%s und %s liegen auf demselben Feld", o, n)
		}
		cells[p] = n
	}
	for _, n := range g.names {
		if _, ok := pos[n]; !ok {
			return nil, fmt.Errorf("Lage von %s fehlt", n)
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
	// 1. Übergänge zwischen Rechnern, die sich berühren: an der Seite der Karte. Über Eck (ein Ende passt schon zur
	// Karte, das andere nicht) bleibt die Kante am anderen Ende, wenn sie dort frei bleibt.
	type corner struct {
		e   *Edge
		atA bool // das abweichende Ende ist A
	}
	var corners []corner
	geo := map[string]map[trust.Side]bool{} // Seiten, an denen auf der Karte ein Nachbar liegt: nie für über Eck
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
		switch {
		case !e.Away && e.SideA == s && e.SideB != s.Opposite():
			use(e.A, w.a)
			corners = append(corners, corner{e, false})
		case !e.Away && e.SideB == s.Opposite() && e.SideA != s:
			use(e.B, w.b)
			corners = append(corners, corner{e, true})
		default:
			use(e.A, w.a)
			use(e.B, w.b)
		}
	}
	for _, c := range corners {
		w := wanted[pairKey(c.e.A, c.e.B)]
		m, cur, side := c.e.B, c.e.SideB, &w.b
		if c.atA {
			m, cur, side = c.e.A, c.e.SideA, &w.a
		}
		if free(m, cur) && !geo[m][cur] {
			*side = cur
		}
		if !free(m, *side) {
			return nil, fmt.Errorf("bei %s ist die Kante %s doppelt belegt", m, *side)
		}
		use(m, *side)
	}
	// 2. Abseits: gekoppelt, aber nicht benachbart. Die bisherige Kante bleibt, wenn sie frei ist, sonst die erste freie.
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
		return "", fmt.Errorf("%s hat mehr als %d Übergänge", m, MaxLinks)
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

// Apply führt Aufträge auf Einträgen aus, wie es die Rechner täten (für Tests und die Vorschau): Bei A und bei B steht
// danach der Übergang so, wie der Auftrag sagt. Rechner ohne Eintrag bleiben ohne.
func Apply(es []Entry, ops []Op) []Entry {
	out := make([]Entry, len(es))
	idx := map[string]int{}
	for i, e := range es {
		out[i] = Entry{Origin: e.Origin, Stand: e.Stand, Seat: e.Seat, Links: append([]Link(nil), e.Links...)}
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

// Fits prüft, ob die Einträge zur Lage passen: Gekoppelte Rechner, die sich berühren, haben den Übergang offen und an
// der Seite der Karte (über Eck: an einem der beiden Enden); gekoppelte, die sich nicht berühren, stehen abseits; beide
// Enden melden dasselbe; je Rechner und Kante höchstens ein Übergang.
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
			return fmt.Errorf("Lage von %s oder %s fehlt", e.A, e.B)
		}
		s, touch := SideTo(p, q)
		switch {
		case e.Drift:
			return fmt.Errorf("%s und %s melden den Übergang verschieden", e.A, e.B)
		case touch && e.Away:
			return fmt.Errorf("%s und %s berühren sich, der Übergang ist aber zu", e.A, e.B)
		case touch && e.SideA != s && e.SideB != s.Opposite():
			return fmt.Errorf("%s sieht %s %s, auf der Karte liegt er %s", e.A, e.B, e.SideA, s)
		case !touch && !e.Away:
			return fmt.Errorf("%s und %s berühren sich nicht, der Übergang ist aber offen", e.A, e.B)
		}
	}
	return nil
}
