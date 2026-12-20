package pairing

import (
	"errors"
	"testing"
	"time"
)

// Eigenschaften der Kopplungssitzung, erschöpfend geprüft: alle Folgen aus fünf Ereignissen bis Länge 7
// (5^7 = 78 125 Folgen) laufen gegen die echte Session und gegen eine unabhängige Beschreibung (spec).
//
// Zustand:      wartend | gekoppelt | abgelaufen | gesperrt, Fehlversuche 0..3, Ablehnungen 0..6, Uhr.
// Übergänge:    falsch (Finish(false)), richtig (Finish(true)), abgelehnt (Reject), kurz (Uhr +30 s), lang (Uhr
//               über den Ablauf).
// Vorbedingung: Begin liefert den Code genau im Zustand wartend und vor Ablauf, sonst den passenden Fehler.
// Nachbed.:     falsch im Zustand wartend erhöht die Fehlversuche um genau 1, abgelehnt die Ablehnungen um genau 1
//               (und keinen Fehlversuch); richtig macht gekoppelt.
// Invarianten:  Fehlversuche ≤ 3, Ablehnungen ≤ 6; gesperrt ⇔ 3 Fehlversuche oder 6 Ablehnungen; ein Endzustand
//               bleibt (der Code koppelt höchstens einmal).
// Lebendigkeit: von jedem Zustand aus endet die Sitzung spätestens mit dem Ablauf (lang) in einem Endzustand.
// Annahmen:     eine Sitzung, Ereignisse nacheinander (die Sperre im Code macht sie atomar); Uhr nur vorwärts.

type ev int

const (
	evWrong ev = iota
	evRight
	evReject
	evShort
	evLong
)

type spec struct {
	state      State
	failures   int
	rejections int
	elapsed    time.Duration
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
	case evWrong, evRight, evReject:
		if s.state != Waiting {
			return s
		}
		switch e {
		case evRight:
			s.state = Paired
		case evReject:
			if s.rejections++; s.rejections >= MaxRejections {
				s.state = Locked
			}
		default:
			if s.failures++; s.failures >= MaxFailures {
				s.state = Locked
			}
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
	const depth = 7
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
	if seqs != 78125 {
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
		beforeFails, beforeRejects := s.Failures(), s.Rejections()
		switch e {
		case evShort:
			c.add(30 * time.Second)
		case evLong:
			c.add(CodeLifetime)
		case evWrong:
			s.Finish(false)
		case evReject:
			s.Reject()
		case evRight:
			if s.Finish(true) == Paired && before.state == Waiting {
				pairs++
			}
		}
		want = want.step(e)
		seen[spec{want.state, want.failures, want.rejections, 0}] = true
		got, fails, rejects := s.State(), s.Failures(), s.Rejections()
		fail := func(format string, a ...any) {
			t.Fatalf("Folge %v, Schritt %d: "+format, append([]any{seq[:i+1], i}, a...)...)
		}
		if got != want.state || fails != want.failures || rejects != want.rejections {
			fail("Zustand %v/%d/%d, erwartet %v/%d/%d", got, fails, rejects, want.state, want.failures, want.rejections)
		}
		// Invarianten.
		if fails > MaxFailures || rejects > MaxRejections {
			fail("%d Fehlversuche, %d Ablehnungen", fails, rejects)
		}
		if (got == Locked) != (fails == MaxFailures || rejects == MaxRejections) {
			fail("gesperrt=%v bei %d Fehlversuchen und %d Ablehnungen", got == Locked, fails, rejects)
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
		// Nachbedingung für abgelehnt: zählt als Ablehnung, nie als Fehlversuch.
		if e == evReject && fails != beforeFails {
			fail("Ablehnung zählte als Fehlversuch %d→%d", beforeFails, fails)
		}
		if e == evReject && before.state == Waiting && before.elapsed < CodeLifetime && rejects != beforeRejects+1 {
			fail("Ablehnung zählte %d→%d", beforeRejects, rejects)
		}
		if e == evReject && before.state != Waiting && rejects != beforeRejects {
			fail("Ablehnung im Endzustand %v zählte", before.state)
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
