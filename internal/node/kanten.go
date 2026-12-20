// Randstreifen, Besuche und Kantenmodus.

package node

import (
	"context"
	"fmt"
	"net"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/trust"
	"github.com/datlippi/seamwalk/internal/visit"
)

// ---- Eingabe und Kanten ----

// toInput übersetzt die Anordnung in eine Bildschirmkante.
func toInput(s trust.Side) input.Side {
	switch s {
	case trust.Left:
		return input.Left
	case trust.Right:
		return input.Right
	case trust.Top:
		return input.Top
	}
	return input.Bottom
}

// neighbourSides sagt, wer an welcher Kante steht.
func (n *Node) neighbourSides() map[input.Side]string {
	m := map[input.Side]string{}
	for _, p := range n.store.List() {
		m[toInput(p.Side)] = p.Name
	}
	return m
}

// sideOpen sagt, ob die Kante side nach dem Kantenmodus offen ist.
// Eine Kante zu einem Nachbarn, der nicht auf den letzten Ping geantwortet hat, bleibt zu: Sonst fängt jede Berührung
// die Maus ein und gibt sie erst nach dem Verbindungsversuch wieder her.
// Den Rückweg des laufenden Besuchs hält visit.Controller selbst offen (EdgeWatch an der Eintrittskante); visPrev
// hinkt dem Controller nach (Notify kommt nach Refresh), deshalb fragt sideOpen ohne Besuch.
func (n *Node) sideOpen(side input.Side) bool {
	for _, p := range n.store.List() {
		if toInput(p.Side) == side {
			n.mu.Lock()
			up := n.online[p.Name] && n.canInput[p.Name]
			n.mu.Unlock()
			return up && n.edge.Allowed(p, "")
		}
	}
	return false
}

// dialInput öffnet den Eingabestrom zu einem Nachbarn.
func (n *Node) dialInput(ctx context.Context, name string) (net.Conn, error) {
	p, ok := n.store.Get(name)
	if !ok {
		return nil, fmt.Errorf("%q ist nicht gekoppelt", name)
	}
	conn, err := n.client.Stream(ctx, p, "eingabe", nil)
	if err != nil {
		n.setOnline(name, false) // schließt die Kante bis zum nächsten guten Ping
	}
	return conn, err
}

// refreshEdges setzt die Randstreifen nach Nachbarn und Kantenmodus neu.
func (n *Node) refreshEdges() {
	if n.vis == nil {
		return
	}
	if err := n.vis.Refresh(); err != nil {
		n.log.Printf("Kanten setzen: %v", err)
	}
}

// onVisit hält „wer hat die Maus“ nach. Geht der Zeiger von hier zu einem Nachbarn, ist der aktiv. Kommt er zurück oder
// wird dieser Rechner gesteuert, ist es dieser Rechner und er sagt es allen anderen (jeder meldet nur sich selbst).
// Endet ein Besuch hier, ohne dass der Zeiger zurückkam (der Sender ist verschwunden), bleibt es bei dem Stand, bis ihn
// der nächste Ping oder `resetActiveIfLost` korrigiert.
func (n *Node) onVisit(st visit.State) {
	n.mu.Lock()
	prev := n.visPrev
	n.visPrev = st
	n.mu.Unlock()
	switch {
	case st.SendingTo != "":
		n.setActive(st.SendingTo)
		n.edge.Release()
	case st.ReceivingFrom != "":
		// Dieser Rechner wird gesteuert. Der Sender weiß es selbst; die übrigen Nachbarn erfahren es von hier, und nur
		// solange der Besuch läuft: eine verspätete Meldung darf den Rückweg nicht überschreiben.
		n.setActive(n.cfg.Name)
		n.edge.Release()
		if prev.ReceivingFrom == "" {
			from := st.ReceivingFrom
			go func() {
				n.mu.Lock()
				still := n.visPrev.ReceivingFrom == from
				n.mu.Unlock()
				if still {
					n.announceActive(context.Background(), from)
				}
			}()
		}
	case prev.SendingTo != "":
		n.setActive(n.cfg.Name) // die Maus ist zurück; die Tastatur auch: ein gehaltener Knopf gilt nicht mehr
		n.edge.Release()
		go n.announceActive(context.Background(), "")
	}
	n.publish()
}

// ---- Kantenmodus ----

// EdgeCommand verarbeitet `seamwalk kante …`.
func (n *Node) EdgeCommand(what string) error {
	switch what {
	case config.EdgeSeamless, config.EdgeHold, config.EdgeToggle:
		if err := n.edge.Set(what); err != nil {
			return err
		}
	case "druecken":
		n.edge.Press()
	case "loslassen":
		n.edge.Release()
	case "wechseln":
		if n.edge.Kind() == config.EdgeSeamless && !n.anyOwnToggle() {
			// Im nahtlosen Modus heißt „wechseln“: sperren (umschalten, zu). Ein zweiter Druck öffnet wieder.
			// Hat ein einzelner Übergang „umschalten“, gilt die Taste nur ihm; die übrigen bleiben nahtlos.
			n.edge.Set(config.EdgeToggle)
		} else {
			n.edge.Toggle()
		}
	default:
		return fmt.Errorf("unbekannt: %q (nahtlos, halten, umschalten, druecken, loslassen, wechseln)", what)
	}
	n.refreshEdges()
	n.publish()
	return nil
}

// anyOwnToggle sagt, ob ein Übergang einen eigenen Modus „umschalten“ hat.
func (n *Node) anyOwnToggle() bool {
	for _, p := range n.store.List() {
		if p.Edge == config.EdgeToggle {
			return true
		}
	}
	return false
}

// SetPeerEdge gibt dem Übergang zu name einen eigenen Modus (nahtlos, halten, umschalten, gesperrt) oder nimmt ihn
// mit "standard" bzw. "" zurück (dann gilt der allgemeine). Er steht in peers.json und gilt nur auf diesem Rechner.
func (n *Node) SetPeerEdge(name, kind string) error {
	if kind == PeerEdgeDefault {
		kind = ""
	}
	if !config.ValidPeerEdge(kind) {
		return fmt.Errorf("unbekannt: %q (nahtlos, halten, umschalten, gesperrt, %s)", kind, PeerEdgeDefault)
	}
	if err := n.store.Update(name, func(p *trust.Peer) { p.Edge = kind }); err != nil {
		return err
	}
	n.refreshEdges()
	n.publish()
	return nil
}

// PeerEdgeDefault nimmt den eigenen Modus eines Übergangs zurück.
const PeerEdgeDefault = "standard"
