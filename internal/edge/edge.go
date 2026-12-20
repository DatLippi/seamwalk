// Package edge kennt den Kantenmodus (nahtlos oder gesperrt) der Kanten zwischen Rechnern.
//
// Kantenmodus: nahtlos heißt, jede Kante zu einem Nachbarn ist offen. Gesperrt heißt, die Kanten sind zu und
// öffnen nur mit der Freigabe-Taste – beim Modus halten solange sie gedrückt ist, beim Modus umschalten von
// einem Druck bis zum nächsten. Ein einzelner Übergang kann einen eigenen Modus haben (trust.Peer.Edge), dazu
// „gesperrt“: zu, auch mit Taste; ein unbekannter eigener Modus gilt als gesperrt. Der Modus gilt nur für den Weg
// von hier hinaus; ein eingehender Besuch wird unabhängig davon angenommen. Offen ist immer der Rückweg zu dem
// Nachbarn, von dem gerade ein Besuch empfangen wird, sonst bliebe man auf diesem Rechner hängen. Dass ein Nachbar sich Platz-Rechner nennt (Ping, Kopplung), öffnet
// nichts: Das meldet er selbst, und es würde einen gesperrten Übergang für jeden öffnen, der es behauptet.
package edge

import (
	"fmt"
	"sync"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/trust"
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
// Ein unbekannter eigener Modus gilt als gesperrt: trust lehnt ihn beim Lesen von peers.json schon ab, und wenn er
// doch ankommt, bleibt die Kante zu statt offen.
func (m *Mode) KindFor(peer trust.Peer) string {
	switch {
	case peer.Edge == "":
		return m.Kind()
	case config.ValidPeerEdge(peer.Edge):
		return peer.Edge
	}
	return config.EdgeLocked
}

// Allowed sagt, ob die Kante zu peer offen sein soll. receivingFrom: der Nachbar, von dem dieser Rechner gerade
// einen Besuch empfängt ("" = keiner); der Weg zurück zu ihm ist offen, auch wenn der Übergang gesperrt ist.
func (m *Mode) Allowed(peer trust.Peer, receivingFrom string) bool {
	if receivingFrom != "" && peer.Name == receivingFrom {
		return true // Rückweg des laufenden Besuchs
	}
	if peer.Away {
		return false // abseits: auf der Karte nicht benachbart
	}
	kind := m.KindFor(peer)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.openLocked(kind)
}
