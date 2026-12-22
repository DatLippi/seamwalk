package edge

import (
	"testing"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/trust"
)

// Properties of the edge mode, exhaustive: all sequences of six events up to length 7 (6^7 = 279 936), the real Mode
// against an independent description.
//
// State:        mode seamless|hold|toggle, key held, toggled.
// Transitions:  Set(seamless|hold|toggle), Press, Release, Toggle.
// Postcond.:    Set sets the mode and lets go of key and toggle.
// Invariants:   seamless ⇒ open; hold ⇒ open ⇔ held; toggle ⇒ open ⇔ toggled;
//               a transition with its own mode follows it instead of the general one, locked ⇒ closed,
//               an unknown own mode counts as locked (never open);
//               the way to the seat machine is always open from another machine, even when it is locked.
// Assumptions:  events one after another; the seat machine itself locks its edges like any other.

type edgeSpec struct {
	kind          string
	held, toggled bool
}

func (s edgeSpec) open() bool { return s.openAs(s.kind) }

func (s edgeSpec) openAs(kind string) bool {
	switch kind {
	case config.EdgeHold:
		return s.held
	case config.EdgeToggle:
		return s.toggled
	case config.EdgeLocked:
		return false
	}
	return true
}

// allowed is the description of Allowed: the transition's own mode before the general one, the way back of the running
// visit (receivingFrom) first. The neighbor's seat claim plays no part.
func (s edgeSpec) allowed(p trust.Peer, receivingFrom string) bool {
	if receivingFrom != "" && p.Name == receivingFrom {
		return true
	}
	if p.Away {
		return false // away: closed, whatever the mode
	}
	switch p.Edge {
	case "":
		return s.open()
	case config.EdgeSeamless, config.EdgeHold, config.EdgeToggle, config.EdgeLocked:
		return s.openAs(p.Edge)
	}
	return false // unknown own mode: closed
}

func TestPropEdgeMode(t *testing.T) {
	kinds := []string{config.EdgeSeamless, config.EdgeHold, config.EdgeToggle}
	type op struct {
		name string
		real func(*Mode)
		spec func(edgeSpec) edgeSpec
	}
	var ops []op
	for _, k := range kinds {
		ops = append(ops, op{"Set " + k, func(m *Mode) { m.Set(k) }, func(s edgeSpec) edgeSpec { return edgeSpec{kind: k} }})
	}
	ops = append(ops,
		op{"Press", (*Mode).Press, func(s edgeSpec) edgeSpec { s.held = true; return s }},
		op{"Release", (*Mode).Release, func(s edgeSpec) edgeSpec { s.held = false; return s }},
		op{"Toggle", (*Mode).Toggle, func(s edgeSpec) edgeSpec { s.toggled = !s.toggled; return s }},
	)
	seat := trust.Peer{Name: "seat", Seat: true}
	other := trust.Peer{Name: "other"}
	var own []trust.Peer // transitions with their own mode, also to the seat machine and with a broken entry
	for _, e := range []string{config.EdgeSeamless, config.EdgeHold, config.EdgeToggle, config.EdgeLocked, "broken"} {
		own = append(own, trust.Peer{Name: "own", Edge: e}, trust.Peer{Name: "seat", Seat: true, Edge: e},
			trust.Peer{Name: "own", Edge: e, Away: true}, trust.Peer{Name: "seat", Seat: true, Edge: e, Away: true})
	}
	own = append(own, trust.Peer{Name: "own", Away: true}, trust.Peer{Name: "seat", Seat: true, Away: true})
	const depth = 7
	n := 0
	idx := make([]int, depth)
	for {
		for _, start := range kinds {
			m, err := NewMode(start)
			if err != nil {
				t.Fatal(err)
			}
			s := edgeSpec{kind: start}
			for i, o := range idx {
				ops[o].real(m)
				s = ops[o].spec(s)
				if m.Kind() != s.kind || m.Open() != s.open() {
					t.Fatalf("start %s, after %d steps (%s): mode %s open=%v, want %s open=%v", start, i+1, ops[o].name, m.Kind(), m.Open(), s.kind, s.open())
				}
				if !m.Allowed(seat, "seat") || !m.Allowed(other, "other") {
					t.Fatalf("way back of the running visit locked (mode %s)", s.kind)
				}
				if m.Allowed(other, "") != s.open() || m.Allowed(seat, "") != s.open() || m.Allowed(seat, "other") != s.open() {
					t.Fatalf("Allowed differs from open (mode %s)", s.kind)
				}
				for _, p := range own {
					for _, from := range []string{"", "seat"} { // no visit; a visit from this or another neighbor
						if got, want := m.Allowed(p, from), s.allowed(p, from); got != want {
							t.Fatalf("transition %s (own mode %q, seat %v, visit from %q) open=%v, want %v (general %s)", p.Name, p.Edge, p.Seat, from, got, want, s.kind)
						}
					}
				}
			}
			n++
		}
		k := depth - 1
		for k >= 0 && idx[k] == len(ops)-1 {
			idx[k] = 0
			k--
		}
		if k < 0 {
			break
		}
		idx[k]++
	}
	if n != 3*279936 {
		t.Fatalf("%d sequences", n)
	}
	t.Logf("%d sequences, exhaustive", n)
}

func TestPropEdgeModeRejectsUnknown(t *testing.T) {
	m, _ := NewMode(config.EdgeHold)
	m.Press()
	if err := m.Set("open"); err == nil {
		t.Fatal("unknown mode accepted")
	}
	if m.Kind() != config.EdgeHold || !m.Open() {
		t.Fatal("refused mode changed the state")
	}
}
