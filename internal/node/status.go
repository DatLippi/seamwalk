// Status des Dienstes für Anzeige, Befehle und Oberfläche.

package node

// ---- Status ----

// Neighbour ist ein Nachbar im Status.
type Neighbour struct {
	Name   string `json:"name"`
	Side   string `json:"seite"`
	Online bool   `json:"erreichbar"`
	Seat   bool   `json:"platz,omitempty"`
	Edge   string `json:"kante,omitempty"` // eigener Modus des Übergangs dorthin; leer = wie alle
	Open   bool   `json:"offen"`           // der Übergang dorthin ist nach seinem Modus gerade offen
}

// Status ist der Zustand für Anzeige und `seamwalk status`.
type Status struct {
	Name       string      `json:"rechner"`
	Active     string      `json:"aktiv"`
	Mic        string      `json:"mikro"`
	Edge       string      `json:"kante"`
	EdgeOpen   bool        `json:"kante_offen"`
	Dictation  string      `json:"diktat"`
	Desktop    string      `json:"desktop"`
	Neighbours []Neighbour `json:"nachbarn"`
	ClipSent   int         `json:"zwischenablage_gesendet"`
	ClipRecv   int         `json:"zwischenablage_empfangen"`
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
	for _, p := range n.store.List() {
		st.Neighbours = append(st.Neighbours, Neighbour{Name: p.Name, Side: string(p.Side), Online: n.online[p.Name], Seat: p.Seat,
			Edge: p.Edge, Open: n.edge.Allowed(p, n.cfg.Seat)})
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
