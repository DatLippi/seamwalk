// Package edge kennt den Kantenmodus (nahtlos oder gesperrt) der Kanten zwischen Rechnern.
//
// Kantenmodus: nahtlos heißt, jede Kante zu einem Nachbarn ist offen. Gesperrt heißt, die Kanten sind zu und
// öffnen nur mit der Freigabe-Taste – beim Modus halten solange sie gedrückt ist, beim Modus umschalten von
// einem Druck bis zum nächsten. Ein einzelner Übergang kann einen eigenen Modus haben (trust.Peer.Edge), dazu
// „gesperrt“: zu, auch mit Taste. Der Rückweg zum Platz-Rechner (dort, wo man sitzt) ist nie gesperrt, sonst
// könnte man auf einem fremden Rechner hängen bleiben.
package edge

import (
	"fmt"
	"sync"

	"github.com/lippistudio/seamwalk/internal/config"
	"github.com/lippistudio/seamwalk/internal/trust"
)

// Mode ist der Kantenmodus samt Tastenzustand.
type Mode struct {
	mu      sync.Mutex
	kind    string // config.EdgeSeamless, EdgeHold, EdgeToggle
	held    bool
	toggled bool
}

// NewMode startet im Modus kind.
func NewMode(kind string) (*Mode, error) {
	m := &Mode{}
	return m, m.Set(kind)
}

// Set wechselt den Modus; Tastenzustände beginnen geschlossen.
func (m *Mode) Set(kind string) error {
	switch kind {
	case config.EdgeSeamless, config.EdgeHold, config.EdgeToggle:
	default:
		return fmt.Errorf("Kantenmodus %q unbekannt (nahtlos, halten, umschalten)", kind)
	}
	m.mu.Lock()
	m.kind, m.held, m.toggled = kind, false, false
	m.mu.Unlock()
	return nil
}

// Kind liefert den Modus.
func (m *Mode) Kind() string { m.mu.Lock(); defer m.mu.Unlock(); return m.kind }

// Press: Freigabe-Taste gedrückt. Release: losgelassen. Toggle: einmal gedrückt im Umschalt-Modus.
func (m *Mode) Press()   { m.mu.Lock(); m.held = true; m.mu.Unlock() }
func (m *Mode) Release() { m.mu.Lock(); m.held = false; m.mu.Unlock() }
func (m *Mode) Toggle()  { m.mu.Lock(); m.toggled = !m.toggled; m.mu.Unlock() }

// Open sagt, ob die Kanten im allgemeinen Modus gerade offen sind.
func (m *Mode) Open() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.openLocked(m.kind)
}

// openLocked sagt, ob eine Kante im Modus kind gerade offen ist (unter mu).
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

// KindFor liefert den Modus, der für den Übergang zu peer gilt: den eigenen des Übergangs oder den allgemeinen.
func (m *Mode) KindFor(peer trust.Peer) string {
	if peer.Edge != "" && config.ValidPeerEdge(peer.Edge) { // ein unbekannter Eintrag in peers.json gilt als „wie alle“
		return peer.Edge
	}
	return m.Kind()
}

// Allowed sagt, ob die Kante zu peer offen sein soll. selfSeat: dieser Rechner ist der Platz-Rechner.
func (m *Mode) Allowed(peer trust.Peer, selfSeat bool) bool {
	if peer.Seat && !selfSeat {
		return true // Rückweg zum Platz-Rechner
	}
	kind := m.KindFor(peer)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.openLocked(kind)
}
