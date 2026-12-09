package edge

import (
	"testing"

	"github.com/lippistudio/seamwalk/internal/config"
	"github.com/lippistudio/seamwalk/internal/trust"
)

// Eigenschaften des Kantenmodus, erschöpfend: alle Folgen aus sechs Ereignissen bis Länge 7 (6^7 = 279 936),
// echte Mode gegen eine unabhängige Beschreibung.
//
// Zustand:      Modus nahtlos|halten|umschalten, Taste gedrückt, umgeschaltet.
// Übergänge:    Set(nahtlos|halten|umschalten), Press, Release, Toggle.
// Nachbed.:     Set setzt den Modus und löst Taste und Umschalter.
// Invarianten:  nahtlos ⇒ offen; halten ⇒ offen ⇔ gedrückt; umschalten ⇒ offen ⇔ umgeschaltet;
//               ein Übergang mit eigenem Modus folgt diesem statt dem allgemeinen, gesperrt ⇒ zu,
//               ein unbekannter eigener Modus gilt als „wie alle“;
//               der Weg zum Platz-Rechner ist von einem anderen Rechner aus immer offen, auch wenn er gesperrt ist.
// Annahmen:     Ereignisse nacheinander; der Platz-Rechner selbst sperrt seine Kanten wie jeder andere.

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

// allowed ist die Beschreibung von Allowed: eigener Modus des Übergangs vor dem allgemeinen, Platz-Rückweg zuerst.
func (s edgeSpec) allowed(p trust.Peer, selfSeat bool) bool {
	if p.Seat && !selfSeat {
		return true
	}
	switch p.Edge {
	case config.EdgeSeamless, config.EdgeHold, config.EdgeToggle, config.EdgeLocked:
		return s.openAs(p.Edge)
	}
	return s.open()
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
	seat := trust.Peer{Name: "platz", Seat: true}
	other := trust.Peer{Name: "anderer"}
	var own []trust.Peer // Übergänge mit eigenem Modus, auch zum Platz-Rechner und mit kaputtem Eintrag
	for _, e := range []string{config.EdgeSeamless, config.EdgeHold, config.EdgeToggle, config.EdgeLocked, "kaputt"} {
		own = append(own, trust.Peer{Name: "eigen", Edge: e}, trust.Peer{Name: "platz", Seat: true, Edge: e})
	}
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
					t.Fatalf("Start %s, nach %d Schritten (%s): Modus %s offen=%v, erwartet %s offen=%v", start, i+1, ops[o].name, m.Kind(), m.Open(), s.kind, s.open())
				}
				if !m.Allowed(seat, false) {
					t.Fatalf("Rückweg zum Platz-Rechner gesperrt (Modus %s)", s.kind)
				}
				if m.Allowed(other, false) != s.open() || m.Allowed(seat, true) != s.open() {
					t.Fatalf("Allowed weicht von offen ab (Modus %s)", s.kind)
				}
				for _, p := range own {
					for _, selfSeat := range []bool{false, true} {
						if got, want := m.Allowed(p, selfSeat), s.allowed(p, selfSeat); got != want {
							t.Fatalf("Übergang %s (eigener Modus %q, Platz %v, hier Platz %v) offen=%v, erwartet %v (allgemein %s)", p.Name, p.Edge, p.Seat, selfSeat, got, want, s.kind)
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
		t.Fatalf("%d Folgen", n)
	}
	t.Logf("%d Folgen erschöpfend", n)
}

func TestPropEdgeModeRejectsUnknown(t *testing.T) {
	m, _ := NewMode(config.EdgeHold)
	m.Press()
	if err := m.Set("offen"); err == nil {
		t.Fatal("unbekannter Modus angenommen")
	}
	if m.Kind() != config.EdgeHold || !m.Open() {
		t.Fatal("abgelehnter Modus hat den Zustand verändert")
	}
}
