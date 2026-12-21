// Package edge knows the edge mode (seamless or closed) of the edges between machines.
//
// Edge mode: seamless means every edge to a neighbor is open. Closed means the edges are shut and open only with the
// release key – in mode hold for as long as it is held down, in mode toggle from one press to the next. A single
// transition can have its own mode (trust.Peer.Edge), plus "locked": closed, even with the key; an unknown own mode
// counts as locked. The mode applies only to the way out from here; an incoming visit is accepted regardless. The way
// back to the neighbor this machine is receiving a visit from is always open, otherwise one would be stuck on this
// machine. A neighbor calling itself the seat machine (ping, pairing) opens nothing: it reports that itself, and it
// would open a locked transition for anyone who claims it.
package edge

import (
	"fmt"
	"sync"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/trust"
)

// Mode is the edge mode together with the key state.
type Mode struct {
	mu      sync.Mutex
	kind    string // config.EdgeSeamless, EdgeHold, EdgeToggle
	held    bool
	toggled bool
}

// NewMode starts in mode kind.
func NewMode(kind string) (*Mode, error) {
	m := &Mode{}
	return m, m.Set(kind)
}

// Set changes the mode; key states start closed.
func (m *Mode) Set(kind string) error {
	switch kind {
	case config.EdgeSeamless, config.EdgeHold, config.EdgeToggle:
	default:
		return fmt.Errorf("edge mode %q unknown (seamless, hold, toggle)", kind)
	}
	m.mu.Lock()
	m.kind, m.held, m.toggled = kind, false, false
	m.mu.Unlock()
	return nil
}

// Kind returns the mode.
func (m *Mode) Kind() string { m.mu.Lock(); defer m.mu.Unlock(); return m.kind }

// Press: release key pressed. Release: let go. Toggle: pressed once in toggle mode.
func (m *Mode) Press()   { m.mu.Lock(); m.held = true; m.mu.Unlock() }
func (m *Mode) Release() { m.mu.Lock(); m.held = false; m.mu.Unlock() }
func (m *Mode) Toggle()  { m.mu.Lock(); m.toggled = !m.toggled; m.mu.Unlock() }

// Open says whether the edges are open right now in the general mode.
func (m *Mode) Open() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.openLocked(m.kind)
}

// openLocked says whether an edge in mode kind is open right now (under mu).
func (m *Mode) openLocked(kind string) bool {
	switch kind {
	case config.EdgeHold:
		return m.held
	case config.EdgeToggle:
		return m.toggled
	case config.EdgeLocked:
		return false
	}
	return true
}

// KindFor returns the mode that applies to the transition to peer: the transition's own or the general one.
// An unknown own mode counts as locked: trust already refuses it when reading peers.json, and if it arrives anyway,
// the edge stays closed instead of open.
func (m *Mode) KindFor(peer trust.Peer) string {
	switch {
	case peer.Edge == "":
		return m.Kind()
	case config.ValidPeerEdge(peer.Edge):
		return peer.Edge
	}
	return config.EdgeLocked
}

// Allowed says whether the edge to peer should be open. receivingFrom: the neighbor this machine is receiving a visit
// from right now ("" = none); the way back to it is open, even when the transition is locked.
func (m *Mode) Allowed(peer trust.Peer, receivingFrom string) bool {
	if receivingFrom != "" && peer.Name == receivingFrom {
		return true // way back of the running visit
	}
	if peer.Away {
		return false // away: not next to each other on the map
	}
	kind := m.KindFor(peer)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.openLocked(kind)
}
