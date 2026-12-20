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
	planRounds   = 3                // so oft versucht ApplyLayout Aufträge, deren Kante noch belegt war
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
	changed, err := n.net.Merge(report)
	if err != nil {
		if n.brakes.allow("netzbericht", from, time.Minute) {
			n.log.Printf("Netzbericht von %s verworfen: %v", from, err)
		}
		return
	}
	if changed {
		n.publish()
	}
}

// NetEntries liefert den eigenen Eintrag und alle gehörten, für Karte und Status.
func (n *Node) NetEntries() []netz.Entry {
	own := n.ownEntry()
	return append([]netz.Entry{own}, n.net.Entries()...)
}

// LayoutResult ist das Ergebnis von ApplyLayout.
type LayoutResult struct {
	Done   []string `json:"erledigt"`
	Notes  []string `json:"hinweise,omitempty"`
	Failed []string `json:"fehler,omitempty"`
}

// ApplyLayout stellt die Übergänge so, dass die Karte mit der Lage pos die Einstellung ist. pos nennt jeden Rechner der
// Karte. Aufträge, deren Kante noch belegt ist (ein anderer Auftrag macht sie erst frei), versucht es in bis zu
// planRounds Runden noch einmal.
func (n *Node) ApplyLayout(ctx context.Context, pos map[string]netz.Pos) (LayoutResult, error) {
	res := LayoutResult{Done: []string{}}
	ops, err := netz.Plan(n.NetEntries(), pos)
	if err != nil {
		return res, err
	}
	pending := ops
	for round := 1; round <= planRounds && len(pending) > 0; round++ {
		var again []netz.Op
		var last []string
		for _, op := range pending {
			err := n.runOp(ctx, op)
			var nr *NotReached
			switch {
			case err == nil:
				res.Done = append(res.Done, opText(op))
			case errors.As(err, &nr):
				res.Done = append(res.Done, opText(op))
				res.Notes = append(res.Notes, err.Error())
			case strings.Contains(err.Error(), "steht schon") && round < planRounds:
				again = append(again, op)
				last = append(last, err.Error())
			default:
				res.Failed = append(res.Failed, ui.Clean(err.Error()))
			}
		}
		if len(again) == len(pending) { // kein Fortschritt: die Kanten machen sich gegenseitig nicht frei
			res.Failed = append(res.Failed, last...)
			break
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
	err := n.sendOrder(ctx, op, orderTTL, "")
	if err == nil || strings.Contains(err.Error(), "steht schon") || strings.Contains(err.Error(), "abgeschaltet") {
		return err
	}
	if err2 := n.sendOrder(ctx, op.Swap(), orderTTL, ""); err2 == nil {
		return nil
	}
	return err
}

// sendOrder schickt den Auftrag op an op.A, über den nächsten gekoppelten Rechner auf dem Weg dorthin (nicht über
// exclude, von dem er kam).
func (n *Node) sendOrder(ctx context.Context, op netz.Op, ttl int, exclude string) error {
	hop, ok := n.nextHop(op.A, exclude)
	if !ok {
		return fmt.Errorf("%s ist von %s aus nicht erreichbar", op.A, n.cfg.Name)
	}
	p, ok := n.store.Get(hop)
	if !ok {
		return fmt.Errorf("%s ist nicht gekoppelt", hop)
	}
	meta := map[string]string{"ziel": op.A, "mit": op.B, "seite": string(op.Side), "drueben": string(op.There), "ttl": strconv.Itoa(ttl)}
	if op.Away {
		meta["abseits"] = "ja"
	}
	cctx, cancel := context.WithTimeout(ctx, orderTimeout)
	defer cancel()
	_, _, err := n.client.Call(cctx, p, "netzauftrag", meta, nil, 0, 1<<10)
	var re *channel.RemoteError
	if errors.As(err, &re) {
		return errors.New(ui.Clean(re.Msg)) // die Meldung des Rechners, der abgelehnt hat, ohne Kette davor
	}
	if err != nil {
		n.setReachable(hop, err)
		return fmt.Errorf("%s: %s", hop, Reason(err))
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
	if !n.stillPaired(r) {
		return channel.Response{Err: errors.New("nicht (mehr) gekoppelt")}
	}
	if target != n.cfg.Name {
		if ttl <= 1 {
			return channel.Response{Err: fmt.Errorf("Auftrag für %s: zu viele Stationen", target)}
		}
		if err := n.sendOrder(ctx, netz.Op{A: target, B: with, Side: side, There: there, Away: away}, ttl-1, r.From.Name); err != nil {
			return channel.Response{Err: err}
		}
		return channel.Response{}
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
	n.log.Printf("über die Karte umgestellt (Auftrag über %s): %s", r.From.Name, opText(netz.Op{A: n.cfg.Name, B: with, Side: side, There: there, Away: away}))
	return channel.Response{}
}
