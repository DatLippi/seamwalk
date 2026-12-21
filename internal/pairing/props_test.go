package pairing

import (
	"errors"
	"testing"
	"time"
)

// Properties of the pairing session, checked exhaustively: all sequences of five events up to length 7
// (5^7 = 78 125 sequences) run against the real Session and against an independent description (spec).
//
// State:        waiting | paired | expired | locked, failed guesses 0..3, refusals 0..6, clock.
// Transitions:  wrong (Finish(false)), right (Finish(true)), refused (Reject), short (clock +30 s), long (clock
//               past the expiry).
// Precondition: Begin returns the code exactly in the state waiting and before expiry, otherwise the matching error.
// Postcond.:    wrong in the state waiting raises the failed guesses by exactly 1, refused the refusals by exactly 1
//               (and no failed guess); right makes paired.
// Invariants:   failed guesses ≤ 3, refusals ≤ 6; locked ⇔ 3 failed guesses or 6 refusals; a final state stays (the
//               code pairs at most once).
// Liveness:     from every state the session ends in a final state at the latest with the expiry (long).
// Assumptions:  one session, events one after the other (the lock in the code makes them atomic); clock only forward.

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
	t.Logf("%d sequences, %d different states", seqs, len(states))
	if seqs != 78125 {
		t.Fatalf("not all sequences visited: %d", seqs)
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
			t.Fatalf("sequence %v, step %d: "+format, append([]any{seq[:i+1], i}, a...)...)
		}
		if got != want.state || fails != want.failures || rejects != want.rejections {
			fail("state %v/%d/%d, want %v/%d/%d", got, fails, rejects, want.state, want.failures, want.rejections)
		}
		// Invariants.
		if fails > MaxFailures || rejects > MaxRejections {
			fail("%d failed guesses, %d refusals", fails, rejects)
		}
		if (got == Locked) != (fails == MaxFailures || rejects == MaxRejections) {
			fail("locked=%v at %d failed guesses and %d refusals", got == Locked, fails, rejects)
		}
		if before.state != Waiting && got != before.state {
			fail("final state %v left for %v", before.state, got)
		}
		if pairs > 1 {
			fail("code paired %d times", pairs)
		}
		// Postcondition for wrong.
		if e == evWrong && before.state == Waiting && before.elapsed < CodeLifetime && fails != beforeFails+1 {
			fail("wrong guess counted %d→%d", beforeFails, fails)
		}
		if e == evWrong && before.state != Waiting && fails != beforeFails {
			fail("guess in final state %v counted", before.state)
		}
		// Postcondition for refused: counts as a refusal, never as a failed guess.
		if e == evReject && fails != beforeFails {
			fail("refusal counted as a failed guess %d→%d", beforeFails, fails)
		}
		if e == evReject && before.state == Waiting && before.elapsed < CodeLifetime && rejects != beforeRejects+1 {
			fail("refusal counted %d→%d", beforeRejects, rejects)
		}
		if e == evReject && before.state != Waiting && rejects != beforeRejects {
			fail("refusal in final state %v counted", before.state)
		}
		// Precondition: Begin.
		code, err := s.Begin()
		if w := wantBegin(got); !errors.Is(err, w) || (w == nil) != (code == "481207") {
			fail("Begin in %v: %q, %v", got, code, err)
		}
	}
	// Liveness: the expiry ends every session.
	c.add(CodeLifetime)
	if s.State() == Waiting {
		t.Fatalf("sequence %v: still waiting after expiry", seq)
	}
}
