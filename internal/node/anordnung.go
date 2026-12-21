// Betreten, Anordnung (auch über Eck) und Abmelden.

package node

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/trust"
)

// ---- Betreten und Anordnung ----

// announceActive sagt allen außer from, dass jetzt dieser Rechner aktiv ist.
func (n *Node) announceActive(ctx context.Context, from string) {
	for _, p := range n.store.List() {
		if p.Name == from {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		n.mu.Lock()
		seq := n.activeSeq
		n.mu.Unlock()
		n.client.Call(cctx, p, "aktiv", map[string]string{"name": n.cfg.Name, "aktiv_zaehler": strconv.FormatUint(seq, 10)}, nil, 0, 1<<10)
		cancel()
	}
}

func (n *Node) handleActive(_ context.Context, r *channel.Request) channel.Response {
	name := r.Meta["name"]
	if name != r.From.Name { // jeder darf nur sich selbst als aktiv melden
		return channel.Response{Err: errors.New("nur der Rechner selbst meldet sich aktiv")}
	}
	n.raiseSeq(r.Meta["aktiv_zaehler"])
	n.setActive(name)
	return channel.Response{}
}

// Arrange setzt die Seite eines Nachbarn und sagt dem Nachbarn, wo dieser Rechner bei ihm steht. there ist die Kante
// drüben; leer oder die Gegenseite heißt: wie üblich gegenüber. Über Eck (etwa hier links, drüben unten) geht nur zu
// einem Nachbarn, der im Ping „ueber_eck=ja“ meldet, sonst würde er die Anordnung beim nächsten Abgleich zurückdrehen.
func (n *Node) Arrange(ctx context.Context, name string, side, there trust.Side) error {
	return n.arrangeLink(ctx, name, side, there, false, false)
}

// arrangeLink ist Arrange mit dem Schalter abseits (away): Der Übergang bleibt gekoppelt, aber zu, weil die beiden
// Rechner auf der Karte nicht nebeneinander liegen. Der Nachbar bekommt den Schalter im Auftrag „anordnen“ mit. Ein
// abseits stehender Übergang trägt keine Maus, darum braucht er auch über Eck kein „ueber_eck“ beim Nachbarn.
// viaMap: die Änderung kommt von der Karte (ApplyLayout oder ein Auftrag); ein Nachbar mit „anordnung_sperren“ lehnt
// sie dann ab.
func (n *Node) arrangeLink(ctx context.Context, name string, side, there trust.Side, away, viaMap bool) error {
	there = trust.ThereFor(side, there)
	if there != "" && !away && !n.takesCorner(name) {
		return fmt.Errorf("%s meldet keinen Übergang über Eck (älteres seamwalk oder gerade nicht erreichbar) – nichts geändert", name)
	}
	before, ok := n.store.Get(name)
	if !ok {
		return fmt.Errorf("%q ist nicht gekoppelt", name)
	}
	now := time.Now().UnixMilli()
	if err := n.store.SetLink(name, side, there, now, away, viaMap); err != nil {
		var taken *trust.SideTakenError
		if errors.As(err, &taken) {
			return fmt.Errorf("%v; nichts geändert", err)
		}
		return err
	}
	p, _ := n.store.Get(name)
	n.refreshEdges()
	// Erst nach der Antwort melden: Eine abgelehnte Änderung soll nicht kurz als „steht jetzt …“ im Verlauf stehen.
	meta := map[string]string{"seite": string(p.There()), "zeit": strconv.FormatInt(now, 10)}
	if there != "" {
		meta["drueben"] = string(side)
	}
	if away {
		meta["abseits"] = "ja"
	}
	if viaMap {
		meta["karte"] = "ja"
	}
	_, _, err := n.client.Call(ctx, p, "anordnen", meta, nil, 0, 1<<10)
	var refused *channel.RemoteError
	if errors.As(err, &refused) { // der Nachbar hat abgelehnt (etwa: dort steht schon einer): hier zurücknehmen
		n.store.Update(name, func(x *trust.Peer) {
			x.Side, x.SideThere, x.SideSet, x.Away, x.SideByMap = before.Side, before.SideThere, before.SideSet, before.Away, before.SideByMap
		})
		n.refreshEdges()
		n.publish()
		return fmt.Errorf("%v – nichts geändert", err)
	}
	if err != nil {
		n.setReachable(name, err)
		n.publish()
		return &NotReached{Peer: name, Why: Reason(err)}
	}
	n.mu.Lock()
	delete(n.drift, name) // beide sehen es jetzt gleich: der Hinweis gilt nicht mehr
	n.mu.Unlock()
	n.publish()
	n.kickNet()
	return nil
}

// NotReached heißt: hier eingetragen, der Nachbar war aber nicht da. Er übernimmt die Anordnung beim nächsten Ping.
type NotReached struct{ Peer, Why, At string } // At: wer es eingetragen hat, wenn nicht dieser Rechner (Auftrag über die Karte)

func (e *NotReached) Error() string {
	where := "Hier eingetragen. "
	if e.At != "" {
		where = "Auf " + e.At + " eingetragen. "
	}
	return where + e.Peer + " ist gerade nicht erreichbar (" + e.Why + ") und übernimmt es, sobald er wieder da ist."
}

// handleFarewell: Ein gekoppelter Nachbar hat uns vergessen und sagt es. Wir vergessen ihn auch, statt auf Dauer
// halb gekoppelt zu bleiben. Der Aufruf kommt nur über den geprüften Kanal,
// also vom Nachbarn selbst.
func (n *Node) handleFarewell(_ context.Context, r *channel.Request) channel.Response {
	p, ok := n.store.Get(r.From.Name)
	if !ok {
		return channel.Response{}
	}
	if err := n.store.Remove(p.Name); err != nil {
		return channel.Response{Err: err}
	}
	n.log.Printf("%s hat uns entkoppelt – hier ebenfalls vergessen", p.Name)
	if n.desk != nil {
		n.desk.Notify("seamwalk", p.Name+" hat die Kopplung beendet")
	}
	n.forget(p, "hat die Kopplung beendet")
	n.refreshEdges()
	n.publish()
	n.kickNet() // die neue Anordnung gleich dem übrigen Netz melden
	return channel.Response{}
}

func (n *Node) handleArrange(_ context.Context, r *channel.Request) channel.Response {
	side, err := trust.ParseSide(r.Meta["seite"])
	if err != nil {
		return channel.Response{Err: err}
	}
	there := side.Opposite()
	if d := r.Meta["drueben"]; d != "" {
		if there, err = trust.ParseSide(d); err != nil {
			return channel.Response{Err: err}
		}
	}
	at, err := strconv.ParseInt(r.Meta["zeit"], 10, 64)
	if err != nil || at <= 0 {
		at = time.Now().UnixMilli()
	}
	// An einer Kante steht nur ein Rechner: Ein Nachbar darf uns keinen anderen von seiner Kante schieben. SetLink prüft
	// das unter derselben Sperre, unter der es schreibt; zwei Nachbarn, die gleichzeitig dieselbe Kante wollen, landen
	// so nie beide dort. „abseits=ja“ schließt den Übergang; ohne den Schlüssel (auch von älteren Versionen) ist er offen.
	if !n.stillPaired(r) {
		return channel.Response{Err: errors.New("nicht (mehr) gekoppelt")}
	}
	if r.Meta["karte"] == "ja" && n.cfg.ArrangeLocked {
		return channel.Response{Err: fmt.Errorf("auf %s ist das Umstellen über die Karte abgeschaltet (Einstellung „Anordnung sperren“)", n.cfg.Name)}
	}
	if err := n.store.SetLink(r.From.Name, side, there, at, r.Meta["abseits"] == "ja", r.Meta["karte"] == "ja"); err != nil {
		var taken *trust.SideTakenError
		if errors.As(err, &taken) {
			err = fmt.Errorf("bei %s steht %s schon %s; über Eck kann die Maus dort an einer anderen Kante ankommen", n.cfg.Name, taken.Holder, side)
		}
		return channel.Response{Err: err}
	}
	n.refreshEdges()
	n.publish()
	n.kickNet() // die neue Anordnung gleich dem übrigen Netz melden
	return channel.Response{}
}
