package edge

import (
	"testing"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/trust"
)

func TestModeSeamless(t *testing.T) {
	m, _ := NewMode(config.EdgeSeamless)
	if !m.Open() {
		t.Fatal("seamless is closed")
	}
}

func TestModeHold(t *testing.T) {
	m, _ := NewMode(config.EdgeHold)
	if m.Open() {
		t.Fatal("hold open without the key")
	}
	m.Press()
	if !m.Open() {
		t.Fatal("hold closed with the key")
	}
	m.Release()
	if m.Open() {
		t.Fatal("hold open after letting go")
	}
	m.Toggle() // toggling has no effect in hold mode
	if m.Open() {
		t.Fatal("toggling opens in hold mode")
	}
}

func TestModeToggle(t *testing.T) {
	m, _ := NewMode(config.EdgeToggle)
	if m.Open() {
		t.Fatal("toggle starts open")
	}
	m.Toggle()
	if !m.Open() {
		t.Fatal("closed after one press")
	}
	m.Toggle()
	if m.Open() {
		t.Fatal("open after two presses")
	}
	m.Toggle()
	m.Set(config.EdgeToggle)
	if m.Open() {
		t.Fatal("changing the mode keeps an open edge")
	}
}

// The way back is open only while a visit from exactly this neighbor is running. Calling itself the seat machine does
// not open a locked transition (audit 2026-12-20, S01).
func TestReturnPathOpenOnlyForVisitingPeer(t *testing.T) {
	m, _ := NewMode(config.EdgeHold)
	seat := trust.Peer{Name: "seat", Seat: true}
	locked := trust.Peer{Name: "seat", Seat: true, Edge: config.EdgeLocked}
	other := trust.Peer{Name: "other"}
	if m.Allowed(seat, "") || m.Allowed(locked, "") {
		t.Fatal("the seat claim alone opens the edge")
	}
	if !m.Allowed(seat, "seat") || !m.Allowed(locked, "seat") {
		t.Fatal("way back of the running visit locked")
	}
	if m.Allowed(other, "seat") || m.Allowed(locked, "other") {
		t.Fatal("a visit from one neighbor opens the edge to another")
	}
	if m.Allowed(trust.Peer{}, "") { // without a visit, an entry without a name is no way back either
		t.Fatal("no visit, yet a way back")
	}
}

// An unknown own mode (by hand in peers.json, say) keeps the transition closed, in every general mode and also with
// the key held or toggled; only the way back of the running visit stays open (audit 2026-12-20, S38).
func TestUnknownPeerEdgeStaysClosed(t *testing.T) {
	for _, kind := range []string{config.EdgeSeamless, config.EdgeHold, config.EdgeToggle} {
		m, _ := NewMode(kind)
		m.Press()
		m.Toggle()
		for _, e := range []string{"Locked", "open", " seamless", "x"} {
			p := trust.Peer{Name: "machine-b", Edge: e}
			if m.Allowed(p, "") {
				t.Errorf("general %s: unknown mode %q opens the transition", kind, e)
			}
			if got := m.KindFor(p); got != config.EdgeLocked {
				t.Errorf("KindFor with %q = %q, want locked", e, got)
			}
			if !m.Allowed(p, "machine-b") {
				t.Errorf("way back with unknown mode %q locked", e)
			}
		}
	}
}
