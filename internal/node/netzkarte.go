// Das ganze Netz: Jeder Dienst meldet im Ping (Schlüssel „netz“) seinen eigenen Eintrag und die Einträge, die er von
// anderen gehört hat (netz.View). Daraus zeigt die Oberfläche alle Rechner, auch die, mit denen dieser Rechner nicht
// direkt gekoppelt ist.
//
// Umstellen über die Karte: ApplyLayout rechnet aus einer neuen Lage die Aufträge aus (netz.Plan) und führt sie aus.
// Ein Auftrag für einen Übergang, an dem dieser Rechner nicht beteiligt ist, geht als „netzauftrag“ an eines seiner
// Enden, über gekoppelte Zwischenstationen (höchstens orderTTL), und dort durch arrangeLink wie ein eigenes
// `seamwalk anordnen`. Ein Rechner mit „anordnung_sperren“ lehnt solche Aufträge ab; jeder Nachbar bremst Aufträge
// je Absender (orderBurst in orderWindow). Ein Auftrag koppelt oder entkoppelt nie.

package node

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/netz"
	"github.com/datlippi/seamwalk/internal/trust"
	"github.com/datlippi/seamwalk/internal/ui"
)

// Grenzen der Aufträge über die Karte.
const (
	orderTTL     = 6                // so viele Stationen geht ein Auftrag höchstens
	orderTimeout = 8 * time.Second  // Frist für einen Auftrag samt Weiterleitung
	orderBurst   = 24               // so viele Aufträge nimmt ein Rechner je Absender in orderWindow an
	orderWindow  = 10 * time.Second //
	planRounds   = 8                // so oft versucht ApplyLayout Aufträge, deren Kante noch belegt war
)

// ownEntryLocked baut den eigenen Eintrag (n.mu gehalten). bump zählt den Stand weiter, wie es ein Bericht braucht.
// Stehen in einer alten peers.json zwei Nachbarn an einer Kante, meldet er nur den ersten nach Namen (wie sidePeers).
func (n *Node) ownEntryLocked(bump bool) netz.Entry {
	stand := n.netStand
	if bump {
		stand = time.Now().UnixMilli()
		if stand <= n.netStand {
			stand = n.netStand + 1
		}
		n.netStand = stand
	}
	e := netz.Entry{Origin: n.cfg.Name, Stand: stand, Seat: n.cfg.Seat, Links: []netz.Link{}}
	used := map[trust.Side]bool{}
	for _, p := range n.store.List() {
		if used[p.Side] || len(e.Links) == netz.MaxLinks {
			continue
		}
		used[p.Side] = true
		e.Links = append(e.Links, netz.Link{Peer: p.Name, Side: p.Side, There: p.SideThere, Away: p.Away, Online: n.online[p.Name]})
	}
	return e
}

func (n *Node) ownEntry() netz.Entry {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.ownEntryLocked(true)
}

// netReport ist der Bericht für den Ping an to.
func (n *Node) netReport(to string) string { return n.net.Report(n.ownEntry(), to) }

// learnNet übernimmt den Netzbericht eines gekoppelten Nachbarn. Ein unlesbarer Bericht ändert nichts und steht höchstens
// einmal in der Minute je Nachbar im Protokoll.
func (n *Node) learnNet(from, report string) {
	changed, err := n.net.MergeFrom(from, report)
	if err != nil {
		if n.brakes.allow("netzbericht", from, time.Minute) {
			n.log.Printf("Netzbericht von %s verworfen: %v", from, err)
		}
		return
	}
	if changed {
		n.publish()
		n.kickNet()
	}
}

// NetEntries liefert den eigenen Eintrag und alle gehörten, für Karte und Status.
func (n *Node) NetEntries() []netz.Entry {
	own := n.ownEntry()
	return append([]netz.Entry{own}, n.net.Entries()...)
}

// LayoutResult ist das Ergebnis von ApplyLayout.
type LayoutResult struct {
	Applied []netz.Op `json:"umgestellt,omitempty"` // die erledigten Aufträge, damit die Karte sie sofort zeigt
	Done    []string  `json:"erledigt"`
	Notes   []string  `json:"hinweise,omitempty"`
	Failed  []string  `json:"fehler,omitempty"`
}

// ApplyLayout stellt die Übergänge so, dass die Karte mit der Lage pos die Einstellung ist. pos nennt jeden Rechner der
// Karte. Aufträge, deren Kante noch belegt ist (ein anderer Auftrag macht sie erst frei), versucht es in weiteren Runden
// noch einmal. Blockieren sie sich gegenseitig (zwei Nachbarn tauschen die Seiten), stellt es einen davon kurz auf eine
// freie Kante abseits (Zwischenschritt) und macht dann weiter.
func (n *Node) ApplyLayout(ctx context.Context, pos map[string]netz.Pos, moved []string) (LayoutResult, error) {
	n.layoutMu.Lock() // ein zweiter Zug plant erst auf der Sicht nach dem ersten
	defer n.layoutMu.Unlock()
	res := LayoutResult{Done: []string{}}
	sim := n.NetEntries() // was dieser Rechner vom Netz weiß, nach jedem erledigten Auftrag nachgeführt
	ops, err := netz.Plan(sim, pos)
	if err != nil {
		return res, err
	}
	ops = netz.Focus(sim, ops, moved) // ein Zug stellt nur um, was er berührt
	pending := ops
	stashed := map[[2]string]bool{}
	for round := 1; round <= planRounds && len(pending) > 0; round++ {
		var again []netz.Op
		var last []string
		for _, op := range pending {
			err := n.runOp(ctx, op)
			var nr *NotReached
			switch {
			case err == nil:
				res.Done = append(res.Done, opText(op))
				res.Applied = append(res.Applied, op)
				sim = netz.Apply(sim, []netz.Op{op})
			case errors.As(err, &nr):
				res.Done = append(res.Done, opText(op))
				res.Applied = append(res.Applied, op)
				res.Notes = append(res.Notes, err.Error())
				sim = netz.Apply(sim, []netz.Op{op})
			case sideTakenText(err) && round < planRounds:
				again = append(again, op)
				last = append(last, err.Error())
			default:
				res.Failed = append(res.Failed, ui.Clean(err.Error()))
			}
		}
		if len(again) > 0 && len(again) == len(pending) {
			// Kein Fortschritt: Die Aufträge halten sich gegenseitig die Kanten besetzt. Einen davon auf freie Kanten
			// abseits stellen; danach ist seine alte Kante frei.
			unblocked := false
			for _, op := range again {
				k := [2]string{op.A, op.B}
				if stashed[k] {
					continue
				}
				fa, okA := freeSide(sim, op.A, op.Side)
				fb, okB := freeSide(sim, op.B, op.There)
				if !okA || !okB {
					continue
				}
				tmp := netz.Op{A: op.A, B: op.B, Side: fa, There: fb, Away: true}
				if err := n.runOp(ctx, tmp); err != nil {
					continue
				}
				stashed[k] = true
				sim = netz.Apply(sim, []netz.Op{tmp})
				unblocked = true
				break
			}
			if !unblocked {
				res.Failed = append(res.Failed, last...)
				break
			}
		}
		pending = again
	}
	if len(ops) > 0 {
		pctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		n.PingAll(pctx) // die neue Lage gleich weitersagen
		cancel()
		n.publish()
	}
	return res, nil
}

// freeSide sucht beim Rechner m eine Kante, an der laut sim kein Übergang steht und die nicht want ist (die braucht
// der eigentliche Auftrag gleich).
func freeSide(sim []netz.Entry, m string, want trust.Side) (trust.Side, bool) {
	for _, e := range sim {
		if e.Origin != m {
			continue
		}
		used := map[trust.Side]bool{want: true}
		for _, l := range e.Links {
			used[l.Side] = true
		}
		for _, s := range []trust.Side{trust.Left, trust.Right, trust.Top, trust.Bottom} {
			if !used[s] {
				return s, true
			}
		}
		return "", false
	}
	// Ohne Eintrag (älteres seamwalk, aus): keine Kante raten.
	return "", false
}

// sideTakenText erkennt an der Meldung, dass eine Kante noch belegt war (hier: trust.SideTakenError, beim Nachbarn:
// die Ablehnung aus handleArrange „bei X steht Y schon SEITE“). Über das Netz kommt nur der Text an.
func sideTakenText(err error) bool {
	s := err.Error()
	return strings.Contains(s, "already on side") || strings.Contains(s, "steht schon") || (strings.Contains(s, " steht ") && strings.Contains(s, " schon "))
}

// opText sagt einen Auftrag in Worten.
func opText(o netz.Op) string {
	if o.Away {
		return o.A + " und " + o.B + " stehen abseits (Übergang zu)"
	}
	return wherePhrase(o.B, o.A, o.Side)
}

// runOp führt einen Auftrag aus: selbst, wenn dieser Rechner ein Ende ist, sonst über ein Ende (erst A, dann B).
func (n *Node) runOp(ctx context.Context, op netz.Op) error {
	switch n.cfg.Name {
	case op.A:
		return n.arrangeLink(ctx, op.B, op.Side, op.There, op.Away, true)
	case op.B:
		s := op.Swap()
		return n.arrangeLink(ctx, s.B, s.Side, s.There, s.Away, true)
	}
	err := n.sendOrder(ctx, op, orderTTL, "", n.cfg.Name)
	var nr *NotReached
	if err == nil || errors.As(err, &nr) || sideTakenText(err) || strings.Contains(err.Error(), "abgeschaltet") {
		return err
	}
	// Das erste Ende war nicht zu erreichen: über das andere. Trägt es den Auftrag ein, obwohl das erste Ende aus ist
	// (NotReached), gilt dessen gelber Hinweis, nicht der erste Fehler.
	err2 := n.sendOrder(ctx, op.Swap(), orderTTL, "", n.cfg.Name)
	if err2 == nil || errors.As(err2, &nr) {
		return err2
	}
	return err
}

// sendOrder schickt den Auftrag op an op.A, über den nächsten gekoppelten Rechner auf dem Weg dorthin (nicht über
// exclude, von dem er kam). origin ist der Rechner, auf dem jemand die Karte umgestellt hat; er reist mit, damit der
// ausführende Rechner ihn bremsen und ins Protokoll schreiben kann (Angabe der Zwischenstation, nicht beglaubigt).
func (n *Node) sendOrder(ctx context.Context, op netz.Op, ttl int, exclude, origin string) error {
	hop, ok := n.nextHop(op.A, exclude)
	if !ok {
		return fmt.Errorf("%s ist von %s aus nicht erreichbar", op.A, n.cfg.Name)
	}
	p, ok := n.store.Get(hop)
	if !ok {
		return fmt.Errorf("%s ist nicht gekoppelt", hop)
	}
	meta := map[string]string{"ziel": op.A, "mit": op.B, "seite": string(op.Side), "drueben": string(op.There), "ttl": strconv.Itoa(ttl), "von": origin}
	if op.Away {
		meta["abseits"] = "ja"
	}
	cctx, cancel := context.WithTimeout(ctx, orderTimeout)
	defer cancel()
	hdr, _, err := n.client.Call(cctx, p, "netzauftrag", meta, nil, 0, 1<<10)
	if err == nil && trust.ValidName(hdr.Meta["nicht_erreicht"]) && trust.ValidName(hdr.Meta["eingetragen"]) {
		// Ausgeführt, aber das andere Ende war aus: Es übernimmt es beim nächsten Ping (wie bei seamwalk anordnen).
		return &NotReached{Peer: hdr.Meta["nicht_erreicht"], Why: ui.Clean(hdr.Meta["grund"]), At: hdr.Meta["eingetragen"]}
	}
	var re *channel.RemoteError
	if errors.As(err, &re) {
		return errors.New(ui.Clean(re.Msg)) // die Meldung des Rechners, der abgelehnt hat, ohne Kette davor
	}
	if err != nil {
		n.setReachable(hop, err)
		why := Reason(err)
		if strings.HasPrefix(why, hop) {
			return errors.New(why) // nennt den Rechner schon
		}
		return fmt.Errorf("%s: %s", hop, why)
	}
	return nil
}

// nextHop sucht den kürzesten Weg zu target über gekoppelte Rechner (Breitensuche über die Netzsicht) und liefert den
// ersten Schritt: einen erreichbaren eigenen Nachbarn außer exclude. Weiterleiten kann nur ein Rechner mit eigenem
// Eintrag (er läuft und kennt die Netzkarte).
func (n *Node) nextHop(target, exclude string) (string, bool) {
	es := n.net.Entries()
	adj := map[string][]string{}
	hasEntry := map[string]bool{}
	for _, e := range es {
		hasEntry[e.Origin] = true
		for _, l := range e.Links {
			adj[e.Origin] = append(adj[e.Origin], l.Peer)
			adj[l.Peer] = append(adj[l.Peer], e.Origin)
		}
	}
	first := map[string]string{}
	var queue []string
	n.mu.Lock()
	for _, p := range n.store.List() {
		if p.Name != exclude && n.online[p.Name] {
			first[p.Name] = p.Name
			queue = append(queue, p.Name)
		}
	}
	n.mu.Unlock()
	for len(queue) > 0 {
		m := queue[0]
		queue = queue[1:]
		if m == target {
			return first[m], true
		}
		if !hasEntry[m] {
			continue
		}
		for _, o := range adj[m] {
			if _, seen := first[o]; !seen && o != n.cfg.Name && o != exclude {
				first[o] = first[m]
				queue = append(queue, o)
			}
		}
	}
	return "", false
}

// handleOrder nimmt einen Auftrag über die Karte an: für diesen Rechner selbst ausführen, sonst weiterleiten.
func (n *Node) handleOrder(ctx context.Context, r *channel.Request) channel.Response {
	if !n.brakes.allowN("netzauftrag", r.From.Name, orderBurst, orderWindow) {
		return channel.Response{Err: fmt.Errorf("zu viele Aufträge von %s – später noch einmal", r.From.Name)}
	}
	target, with := r.Meta["ziel"], r.Meta["mit"]
	if !trust.ValidName(target) || !trust.ValidName(with) || target == with {
		return channel.Response{Err: errors.New("ungültiger Auftrag")}
	}
	side, err := trust.ParseSide(r.Meta["seite"])
	if err != nil {
		return channel.Response{Err: err}
	}
	there, err := trust.ParseSide(r.Meta["drueben"])
	if err != nil {
		return channel.Response{Err: err}
	}
	ttl, err := strconv.Atoi(r.Meta["ttl"])
	if err != nil || ttl < 1 || ttl > orderTTL {
		return channel.Response{Err: errors.New("ungültige Zahl der Stationen")}
	}
	away := r.Meta["abseits"] == "ja"
	origin := r.Meta["von"]
	if origin == "" {
		origin = r.From.Name // ältere Fassung ohne „von“
	}
	if !trust.ValidName(origin) {
		return channel.Response{Err: errors.New("ungültiger Auftrag")}
	}
	if !n.stillPaired(r) {
		return channel.Response{Err: errors.New("nicht (mehr) gekoppelt")}
	}
	if target != n.cfg.Name {
		if ttl <= 1 {
			return channel.Response{Err: fmt.Errorf("Auftrag für %s: zu viele Stationen", target)}
		}
		err := n.sendOrder(ctx, netz.Op{A: target, B: with, Side: side, There: there, Away: away}, ttl-1, r.From.Name, origin)
		var nr *NotReached
		if errors.As(err, &nr) {
			return notReachedAnswer(nr)
		}
		if err != nil {
			return channel.Response{Err: err}
		}
		return channel.Response{}
	}
	// Ausführen bremst zusätzlich je Ursprung, gezählt je Station und Ursprung: „von“ ist nur die Angabe der Station,
	// so verbraucht eine Station, die einen fremden Ursprung nennt, nur ihren eigenen Anteil, nie den des Ursprungs.
	if origin != r.From.Name && !n.brakes.allowN("netzauftrag-von", r.From.Name+"\x00"+origin, orderBurst, orderWindow) {
		return channel.Response{Err: fmt.Errorf("zu viele Aufträge von %s – später noch einmal", origin)}
	}
	if n.cfg.ArrangeLocked {
		return channel.Response{Err: fmt.Errorf("auf %s ist das Umstellen über die Karte abgeschaltet (Einstellung „Anordnung sperren“)", n.cfg.Name)}
	}
	if _, ok := n.store.Get(with); !ok {
		return channel.Response{Err: fmt.Errorf("%s ist mit %s nicht gekoppelt", n.cfg.Name, with)}
	}
	cctx, cancel := context.WithTimeout(ctx, orderTimeout)
	defer cancel()
	err = n.arrangeLink(cctx, with, side, there, away, true)
	var nr *NotReached
	if err != nil && !errors.As(err, &nr) {
		return channel.Response{Err: err}
	}
	n.log.Printf("über die Karte umgestellt (Auftrag von %s über %s): %s", origin, r.From.Name, opText(netz.Op{A: n.cfg.Name, B: with, Side: side, There: there, Away: away}))
	if nr != nil {
		nr.At = n.cfg.Name
		return notReachedAnswer(nr)
	}
	return channel.Response{}
}

// notReachedAnswer meldet dem Auftraggeber: hier eingetragen, das andere Ende war aus.
func notReachedAnswer(nr *NotReached) channel.Response {
	return channel.Response{Meta: map[string]string{"nicht_erreicht": nr.Peer, "grund": nr.Why, "eingetragen": nr.At}}
}
