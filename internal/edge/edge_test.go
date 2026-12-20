package edge

import (
	"testing"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/trust"
)

func TestModeSeamless(t *testing.T) {
	m, _ := NewMode(config.EdgeSeamless)
	if !m.Open() {
		t.Fatal("nahtlos ist zu")
	}
}

func TestModeHold(t *testing.T) {
	m, _ := NewMode(config.EdgeHold)
	if m.Open() {
		t.Fatal("halten ohne Taste offen")
	}
	m.Press()
	if !m.Open() {
		t.Fatal("halten mit Taste zu")
	}
	m.Release()
	if m.Open() {
		t.Fatal("halten nach Loslassen offen")
	}
	m.Toggle() // Umschalten wirkt im Halten-Modus nicht
	if m.Open() {
		t.Fatal("Umschalten öffnet im Halten-Modus")
	}
}

func TestModeToggle(t *testing.T) {
	m, _ := NewMode(config.EdgeToggle)
	if m.Open() {
		t.Fatal("umschalten startet offen")
	}
	m.Toggle()
	if !m.Open() {
		t.Fatal("nach einem Druck zu")
	}
	m.Toggle()
	if m.Open() {
		t.Fatal("nach zwei Drücken offen")
	}
	m.Toggle()
	m.Set(config.EdgeToggle)
	if m.Open() {
		t.Fatal("Moduswechsel behält offene Kante")
	}
}

// Der Rückweg ist nur offen, solange gerade ein Besuch von genau diesem Nachbarn läuft. Dass er sich Platz-Rechner
// nennt, öffnet einen gesperrten Übergang nicht (Audit 2026-12-20, S01).
func TestReturnPathOpenOnlyForVisitingPeer(t *testing.T) {
	m, _ := NewMode(config.EdgeHold)
	seat := trust.Peer{Name: "platz", Seat: true}
	locked := trust.Peer{Name: "platz", Seat: true, Edge: config.EdgeLocked}
	other := trust.Peer{Name: "andere"}
	if m.Allowed(seat, "") || m.Allowed(locked, "") {
		t.Fatal("Platz-Angabe allein öffnet die Kante")
	}
	if !m.Allowed(seat, "platz") || !m.Allowed(locked, "platz") {
		t.Fatal("Rückweg des laufenden Besuchs gesperrt")
	}
	if m.Allowed(other, "platz") || m.Allowed(locked, "andere") {
		t.Fatal("Besuch von einem Nachbarn öffnet die Kante zu einem anderen")
	}
	if m.Allowed(trust.Peer{}, "") { // ohne Besuch ist auch ein Eintrag ohne Namen kein Rückweg
		t.Fatal("kein Besuch, trotzdem Rückweg")
	}
}

// Ein unbekannter eigener Modus (etwa von Hand in peers.json) hält den Übergang zu, in jedem allgemeinen Modus und
// auch mit gedrückter Taste oder Umschalter; nur der Rückweg des laufenden Besuchs bleibt offen (Audit 2026-12-20, S38).
func TestUnknownPeerEdgeStaysClosed(t *testing.T) {
	for _, kind := range []string{config.EdgeSeamless, config.EdgeHold, config.EdgeToggle} {
		m, _ := NewMode(kind)
		m.Press()
		m.Toggle()
		for _, e := range []string{"Gesperrt", "offen", " nahtlos", "x"} {
			p := trust.Peer{Name: "rechner-b", Edge: e}
			if m.Allowed(p, "") {
				t.Errorf("allgemein %s: unbekannter Modus %q öffnet den Übergang", kind, e)
			}
			if got := m.KindFor(p); got != config.EdgeLocked {
				t.Errorf("KindFor mit %q = %q, erwartet gesperrt", e, got)
			}
			if !m.Allowed(p, "rechner-b") {
				t.Errorf("Rückweg mit unbekanntem Modus %q gesperrt", e)
			}
		}
	}
}
