package edge

import (
	"testing"

	"github.com/lippistudio/seamwalk/internal/config"
	"github.com/lippistudio/seamwalk/internal/trust"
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

func TestSeatPathNeverLocked(t *testing.T) {
	m, _ := NewMode(config.EdgeHold)
	seat := trust.Peer{Name: "platz", Seat: true}
	other := trust.Peer{Name: "andere"}
	if !m.Allowed(seat, false) {
		t.Fatal("Rückweg zum Platz-Rechner gesperrt")
	}
	if m.Allowed(other, false) || m.Allowed(other, true) {
		t.Fatal("gesperrte Kante offen")
	}
	if m.Allowed(seat, true) { // auf dem Platz-Rechner selbst gibt es keinen Rückweg zu sich
		t.Fatal("Platz-Rechner sieht sich selbst als Rückweg")
	}
}
