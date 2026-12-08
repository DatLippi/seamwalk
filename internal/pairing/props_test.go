package pairing

import (
	"errors"
	"testing"
	"time"
)

// Eigenschaften der Kopplungssitzung, erschöpfend geprüft: alle Folgen aus vier Ereignissen bis Länge 8
// (4^8 = 65 536 Folgen) laufen gegen die echte Session und gegen eine unabhängige Beschreibung (spec).
//
// Zustand:      wartend | gekoppelt | abgelaufen | gesperrt, Fehlversuche 0..3, Uhr.
// Übergänge:    falsch (Finish(false)), richtig (Finish(true)), kurz (Uhr +30 s), lang (Uhr über den Ablauf).
// Vorbedingung: Begin liefert den Code genau im Zustand wartend und vor Ablauf, sonst den passenden Fehler.
// Nachbed.:     falsch im Zustand wartend erhöht die Fehlversuche um genau 1; richtig macht gekoppelt.
// Invarianten:  Fehlversuche ≤ 3; gesperrt ⇔ 3 Fehlversuche; ein Endzustand bleibt (der Code koppelt höchstens einmal).
// Lebendigkeit: von jedem Zustand aus endet die Sitzung spätestens mit dem Ablauf (lang) in einem Endzustand.
// Annahmen:     eine Sitzung, Ereignisse nacheinander (die Sperre im Code macht sie atomar); Uhr nur vorwärts.

type ev int

const (
	evWrong ev = iota
	evRight
	evShort
	evLong
)

type spec struct {
	state    State
	failures int
	elapsed  time.Duration
}

func (s spec) step(e ev) spec {
	if s.state == Waiting && s.elapsed >= CodeLifetime {
		s.state = Expired
	}
	switch e {
	case evShort:
		s.elapsed += 30 * time.Second
	case evLong:
		s.elapsed += CodeLifetime
	case evWrong, evRight:
		if s.state != Waiting {
			return s
		}
		if e == evRight {
			s.state = Paired
		} else if s.failures++; s.failures >= MaxFailures {
			s.state = Locked
		}
	}
	if s.state == Waiting && s.elapsed >= CodeLifetime {
		s.state = Expired
	}
	return s
}

func wantBegin(st State) error {
	switch st {
	case Waiting:
		return nil
	case Paired:
		return ErrUsed
	case Expired:
		return ErrExpired
	}
	return ErrLocked
}

func TestPropSession(t *testing.T) {
	const depth = 8
	seqs, states := 0, map[spec]bool{}
	seq := make([]ev, depth)
	var walk func(i int)
	walk = func(i int) {
		if i == depth {
			seqs++
			checkSeq(t, seq, states)
			return
		}
		for e := evWrong; e <= evLong; e++ {
			seq[i] = e
			walk(i + 1)
			if t.Failed() {
				return
			}
		}
	}
	walk(0)
	t.Logf("%d Folgen, %d verschiedene Zustände", seqs, len(states))
	if seqs != 65536 {
		t.Fatalf("nicht alle Folgen besucht: %d", seqs)
	}
}

func checkSeq(t *testing.T, seq []ev, seen map[spec]bool) {
	c := &clock{t: time.Unix(1_000_000, 0)}
	s := NewSessionWithCode("481207", c.now)
	want := spec{}
	pairs := 0
	for i, e := range seq {
		before := want
		beforeFails := s.Failures()
		switch e {
		case evShort:
			c.add(30 * time.Second)
		case evLong:
			c.add(CodeLifetime)
		case evWrong:
			s.Finish(false)
		case evRight:
			if s.Finish(true) == Paired && before.state == Waiting {
				pairs++
			}
		}
		want = want.step(e)
		seen[spec{want.state, want.failures, 0}] = true
		got, fails := s.State(), s.Failures()
		fail := func(format string, a ...any) {
			t.Fatalf("Folge %v, Schritt %d: "+format, append([]any{seq[:i+1], i}, a...)...)
		}
		if got != want.state || fails != want.failures {
			fail("Zustand %v/%d, erwartet %v/%d", got, fails, want.state, want.failures)
		}
		// Invarianten.
		if fails > MaxFailures {
			fail("%d Fehlversuche", fails)
		}
		if (got == Locked) != (fails == MaxFailures) {
			fail("gesperrt=%v bei %d Fehlversuchen", got == Locked, fails)
		}
		if before.state != Waiting && got != before.state {
			fail("Endzustand %v verlassen nach %v", before.state, got)
		}
		if pairs > 1 {
			fail("Code hat %d-mal gekoppelt", pairs)
		}
		// Nachbedingung für falsch.
		if e == evWrong && before.state == Waiting && before.elapsed < CodeLifetime && fails != beforeFails+1 {
			fail("falscher Versuch zählte %d→%d", beforeFails, fails)
		}
		if e == evWrong && before.state != Waiting && fails != beforeFails {
			fail("Versuch im Endzustand %v zählte", before.state)
		}
		// Vorbedingung: Begin.
		code, err := s.Begin()
		if w := wantBegin(got); !errors.Is(err, w) || (w == nil) != (code == "481207") {
			fail("Begin in %v: %q, %v", got, code, err)
		}
	}
	// Lebendigkeit: der Ablauf beendet jede Sitzung.
	c.add(CodeLifetime)
	if s.State() == Waiting {
		t.Fatalf("Folge %v: nach Ablauf noch wartend", seq)
	}
}
