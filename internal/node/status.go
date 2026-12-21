// Status des Dienstes für Anzeige, Befehle und Oberfläche.

package node

import (
	"errors"
	"strings"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/mesh"
)

// ---- Status ----

// Neighbour ist ein Nachbar im Status.
type Neighbour struct {
	Name   string `json:"name"`
	Side   string `json:"seite"`
	There  string `json:"seite_drueben,omitempty"` // über Eck: Kante, an der dieser Rechner drüben steht; leer = gegenüber
	Online bool   `json:"erreichbar"`
	Seat   bool   `json:"platz,omitempty"`    // er meldet sich als Platz-Rechner (seine Angabe, öffnet nichts)
	Edge   string `json:"kante,omitempty"`    // eigener Modus des Übergangs dorthin; leer = wie alle
	Open   bool   `json:"offen"`              // der Übergang dorthin ist nach seinem Modus gerade offen, oder er ist der Rückweg des laufenden Besuchs
	Why    string `json:"grund,omitempty"`    // warum er nicht erreichbar ist (kurz, für Menschen)
	Drift  string `json:"abgleich,omitempty"` // er sieht die Anordnung anders und es gleicht sich nicht von selbst ab
	Away   bool   `json:"abseits,omitempty"`  // gekoppelt, aber der Übergang ist zu (steht auf der Karte nicht daneben)
}

// Reason sagt in wenigen Worten, warum ein Nachbar nicht antwortet.
func Reason(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	switch {
	case strings.Contains(s, "connection refused"), strings.Contains(s, "service is not running"):
		return "Dienst läuft dort nicht"
	case strings.Contains(s, "i/o timeout"), strings.Contains(s, "deadline"), strings.Contains(s, "no route"), strings.Contains(s, "unreachable"):
		return "keine Antwort (aus, anderes Netz oder Firewall)"
	case strings.Contains(s, "bad certificate"), strings.Contains(s, "unknown machine"), strings.Contains(s, "not paired there"), errors.Is(err, channel.ErrUnknownPeer):
		return "kennt diesen Rechner nicht mehr – neu koppeln"
	}
	if r := []rune(s); len(r) > 120 {
		return string(r[:119]) + "…"
	}
	return s
}

// Status ist der Zustand für Anzeige und `seamwalk status`.
type Status struct {
	Name       string       `json:"rechner"`
	Active     string       `json:"aktiv"`
	Mic        string       `json:"mikro"`
	Edge       string       `json:"kante"`
	EdgeOpen   bool         `json:"kante_offen"`
	Dictation  string       `json:"diktat"`
	Desktop    string       `json:"desktop"`
	Neighbours []Neighbour  `json:"nachbarn"`
	ClipSent   int          `json:"zwischenablage_gesendet"`
	ClipRecv   int          `json:"zwischenablage_empfangen"`
	Net        []mesh.Entry `json:"netz"` // eigener Eintrag zuerst, dann die gehörten (das ganze Netz)
}

// Status liefert den aktuellen Zustand.
func (n *Node) Status() Status {
	n.mu.Lock()
	defer n.mu.Unlock()
	st := Status{
		Name: n.cfg.Name, Active: n.active, Mic: n.cfg.Dictation.Mic,
		Edge: n.edge.Kind(), EdgeOpen: n.edge.Open(), Dictation: n.dict.phase,
		ClipSent: n.clipSent, ClipRecv: n.clipRecv,
	}
	if n.desk != nil {
		st.Desktop = n.desk.Name
	}
	st.Net = append([]mesh.Entry{n.ownEntryLocked(false)}, n.net.Entries()...)
	for _, p := range n.store.List() {
		st.Neighbours = append(st.Neighbours, Neighbour{Name: p.Name, Side: string(p.Side), There: string(p.SideThere), Online: n.online[p.Name], Seat: p.Seat,
			Edge: p.Edge, Open: n.edge.Allowed(p, n.visPrev.ReceivingFrom), Why: n.why[p.Name], Drift: n.drift[p.Name], Away: p.Away})
	}
	return st
}

// Subscribe liefert Statusänderungen, bis cancel aufgerufen wird. Der erste Wert kommt sofort.
func (n *Node) Subscribe() (<-chan Status, func()) {
	ch := make(chan Status, 8)
	n.mu.Lock()
	n.subs[ch] = struct{}{}
	n.mu.Unlock()
	ch <- n.Status()
	return ch, func() {
		n.mu.Lock()
		delete(n.subs, ch)
		n.mu.Unlock()
	}
}

func (n *Node) publish() {
	st := n.Status()
	n.mu.Lock()
	defer n.mu.Unlock()
	for ch := range n.subs {
		select {
		case ch <- st:
		default: // langsamer Leser verpasst Zwischenstände, nie den Dienst
		}
	}
}

func (n *Node) setActive(name string) {
	n.mu.Lock()
	changed := n.active != name
	n.active = name
	if changed { // nur eine echte Änderung zählt hoch: sonst überholt ein Empfänger den Zähler seines Senders
		n.activeSeq++
	}
	if name != n.cfg.Name {
		n.lastVisited = name
	}
	n.mu.Unlock()
	if changed {
		n.publish()
	}
}
