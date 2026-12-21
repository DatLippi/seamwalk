// Status of the service for the display, the commands and the interface.

package node

import (
	"errors"
	"strings"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/mesh"
)

// ---- Status ----

// Neighbour is a neighbor in the status.
type Neighbour struct {
	Name   string `json:"name"`
	Side   string `json:"side"`
	There  string `json:"there,omitempty"` // across a corner: the edge at which this machine stands over there; empty = opposite
	Online bool   `json:"online"`
	Seat   bool   `json:"seat,omitempty"`   // it reports as the seat machine (its claim, opens nothing)
	Edge   string `json:"edge,omitempty"`   // own mode of the transition there; empty = like all
	Open   bool   `json:"open"`             // the transition there is open by its mode right now, or it is the way back of the running visit
	Why    string `json:"reason,omitempty"` // why it is unreachable (short, for people)
	Drift  string `json:"drift,omitempty"`  // it sees the layout differently and that does not settle by itself
	Away   bool   `json:"away,omitempty"`   // paired, but the transition is closed (not adjacent on the map)
}

// OldPeerReason is the reason for a neighbor that runs seamwalk 0.6 or older: it answers in the old header format
// (channel.OldPeerError) and understands none of this version's requests.
const OldPeerReason = "runs seamwalk 0.6 or older – update it"

// Reason says in a few words why a neighbor does not answer.
func Reason(err error) string {
	if err == nil {
		return ""
	}
	var old *channel.OldPeerError
	if errors.As(err, &old) {
		return OldPeerReason
	}
	s := err.Error()
	switch {
	case strings.Contains(s, "connection refused"), strings.Contains(s, "service is not running"):
		return "service is not running there"
	case strings.Contains(s, "i/o timeout"), strings.Contains(s, "deadline"), strings.Contains(s, "no route"), strings.Contains(s, "unreachable"):
		return "no answer (off, another network or a firewall)"
	case strings.Contains(s, "bad certificate"), strings.Contains(s, "unknown machine"), strings.Contains(s, "not paired there"), errors.Is(err, channel.ErrUnknownPeer):
		return "no longer knows this machine – pair again"
	}
	if r := []rune(s); len(r) > 120 {
		return string(r[:119]) + "…"
	}
	return s
}

// Status is the state for the display and `seamwalk status`.
type Status struct {
	Name       string       `json:"machine"`
	Active     string       `json:"active"`
	Mic        string       `json:"mic"`
	Edge       string       `json:"edge"`
	EdgeOpen   bool         `json:"edge_open"`
	Dictation  string       `json:"dictation"`
	Desktop    string       `json:"desktop"`
	Neighbours []Neighbour  `json:"neighbors"`
	ClipSent   int          `json:"clipboard_sent"`
	ClipRecv   int          `json:"clipboard_received"`
	Net        []mesh.Entry `json:"mesh"` // own entry first, then the heard ones (the whole network)
}

// Status returns the current state.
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

// Subscribe returns status changes until cancel is called. The first value comes at once.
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
		default: // a slow reader misses intermediate states, never the service
		}
	}
}

func (n *Node) setActive(name string) {
	n.mu.Lock()
	changed := n.active != name
	n.active = name
	if changed { // only a real change counts up: otherwise a receiver overtakes its sender's counter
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
