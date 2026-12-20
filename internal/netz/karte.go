// Karte und Plan: Die Karte legt jeden Rechner auf ein Feld eines Rasters, so dass gekoppelte Rechner mit offenem
// Übergang nebeneinander liegen. Je Übergang gilt für die Karte die Seite beim Rechner A (dem nach Namen kleineren);
// über Eck darf B eine andere Kante als die Gegenseite haben. Plan rechnet aus einer neuen Lage der Karte die Übergänge aus: Die Karte ist die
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

// stepFrom ist der Schritt auf der Karte von m zum anderen Ende. Die Karte folgt immer der Seite bei A: Über Eck
// melden die beiden Enden verschiedene Seiten, und nur eine kann zur Karte passen.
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

// pairedWith liefert alle Rechner, mit denen m gekoppelt ist.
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

// Layout legt die Karte: self auf (0,0), seine Nachbarn mit offenem Übergang an ihre Seite, deren Nachbarn weiter
// außen und so fort (Breitensuche). Ist ein Feld belegt (Ring, Widerspruch), liegt der Rechner auf dem nächsten freien
// Feld und gilt als versetzt. Teile des Netzes, die nur abseits angebunden sind, liegen als Ganzes mit Abstand neben
// ihrem Nachbarn, so dass kein Rechner einen berührt, mit dem er abseits gekoppelt ist; ganz unverbundene rechts.
func Layout(self string, es []Entry) Map { return LayoutHinted(self, es, nil) }

// LayoutHinted ist Layout mit gemerkten Feldern (hints, relativ zu self): Ein Teil des Netzes, das nicht fest an self
// hängt (abseits oder gar nicht verbunden), liegt dort, wo man es zuletzt hingezogen hat, solange es dort passt.
// So bleibt ein Rechner auch neben einem liegen, mit dem er nicht gekoppelt ist.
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
	// shape legt das Teil um root (offene Übergänge) relativ zu root.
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
					return false // würde einen abseits gekoppelten Rechner berühren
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
		// Ein Teil, das abseits an einem gelegten Rechner hängt: mit einem Feld Abstand in dessen Richtung.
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
	// Erreichbar: Was seine Nachbarn über ihn melden, zählt vor seinem eigenen Eintrag. Der lebt nach dem Ausschalten
	// noch bis Expiry weiter, die Nachbarn merken es nach zwei Pings (Richter Runde 2, F1).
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
			ed.Clash = true // passt nicht zur Karte: offen, aber nicht benachbart, oder benachbart, aber abseits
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
	// 1. Übergänge zwischen Rechnern, die sich berühren: an der Seite der Karte. Über Eck (die Seite bei A passt zur
	// Karte, die Seite bei B ist nicht die Gegenseite) bleibt die Kante bei B, wenn sie dort frei bleibt.
	var corners []*Edge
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
			return nil, fmt.Errorf("bei %s ist die Kante %s doppelt belegt", e.B, w.b)
		}
		use(e.B, w.b)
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

// Focus behält von den Aufträgen eines Plans nur die, die ein Zug wirklich braucht: jeden Übergang eines bewegten
// Rechners und jeden, dessen jetzige Kante ein behaltener Auftrag belegt (bis nichts mehr dazukommt). Alles andere
// bleibt, wie es ist, auch was schon vorher nicht zur Karte passte (Ring, über Eck, Abweichung): Das stellt nur
// „So übernehmen“ (ohne moved) gerade. Ohne moved bleibt der ganze Plan.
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
	taken := map[string]map[trust.Side]string{} // Rechner → Kante → Partner eines behaltenen Auftrags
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

// Fits prüft, ob die Einträge zur Lage passen: Gekoppelte Rechner, die sich berühren, haben den Übergang offen und bei
// A an der Seite der Karte (über Eck darf B eine andere Kante haben); gekoppelte, die sich nicht berühren, stehen abseits; beide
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
		case touch && e.SideA != s:
			return fmt.Errorf("%s sieht %s %s, auf der Karte liegt er %s", e.A, e.B, e.SideA, s)
		case !touch && !e.Away:
			return fmt.Errorf("%s und %s berühren sich nicht, der Übergang ist aber offen", e.A, e.B)
		}
	}
	return nil
}
