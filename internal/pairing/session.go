// Package pairing pairs two machines with a 6-digit code.
//
// Machine A (`seamwalk pair`) shows a code and waits; machine B (`seamwalk pair ADDRESS`) asks for the code. Both
// derive a shared key from it with CPace (a PAKE: password-authenticated key exchange). Whoever does not know the
// code gets a different key and can neither read nor forge the following messages; an eavesdropper cannot guess the
// code offline. B proves the key first, then A answers – so A gives away nothing about itself to a wrong code.
//
// Session is the state machine of the waiting machine (the waiter): the code is valid for 120 seconds, leads to a
// pairing at most once and locks after three failed guesses or six refusals (a refusal follows a proven code: name,
// side or proof of key do not fit).
//
// Both sides prove possession of their TLS key in the hello: they sign a value from the CPace key with the key of
// their certificate, and the other side checks that the fingerprint belongs to that certificate. So whoever knows the
// code cannot have a foreign fingerprint registered.
//
// Both sides put the protocol version "seamwalk/3" into CPace's associated data and check it in the other side's
// message before anything else. A machine on seamwalk 0.6 or older sends none, and the message names that instead
// of "wrong code".
package pairing

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"
)

// State is the state of a pairing session.
type State int

const (
	Waiting State = iota // waits for the code
	Paired               // paired, code used up
	Expired              // time ran out
	Locked               // too many failed guesses or refusals
)

func (s State) String() string {
	switch s {
	case Waiting:
		return "waiting"
	case Paired:
		return "paired"
	case Expired:
		return "expired"
	case Locked:
		return "locked"
	}
	return "?"
}

// Limits of a session.
const (
	CodeLifetime = 120 * time.Second
	MaxFailures  = 3
	// MaxRejections limits the refusals after a proven code: whoever knows the code should not query the names and
	// sides of the neighbors any number of times. The joiner tries taken sides by itself (at most three refusals),
	// and there is room left for a second attempt.
	MaxRejections = 6
	CodeDigits    = 6
)

// Errors both sides see.
var (
	ErrWrongCode = errors.New("wrong code")
	ErrExpired   = errors.New("the code has expired – start `seamwalk pair` again (on the machine that shows the code)")
	ErrLocked    = errors.New("too many failed guesses or refusals – start `seamwalk pair` again (on the machine that shows the code) and join with the new code")
	ErrUsed      = errors.New("this code has already been used")
)

// Session holds code, expiry and failed guesses.
type Session struct {
	mu         sync.Mutex
	code       string
	expires    time.Time
	failures   int
	rejections int
	state      State
	now        func() time.Time
}

// NewSession creates a random code. now may be nil (then time.Now).
func NewSession(now func() time.Time) (*Session, error) {
	code, err := RandomCode()
	if err != nil {
		return nil, err
	}
	return NewSessionWithCode(code, now), nil
}

// NewSessionWithCode is for tests and the demo.
func NewSessionWithCode(code string, now func() time.Time) *Session {
	if now == nil {
		now = time.Now
	}
	return &Session{code: code, expires: now().Add(CodeLifetime), now: now}
}

// RandomCode returns CodeDigits uniformly distributed digits.
func RandomCode() (string, error) {
	max := big.NewInt(1)
	for i := 0; i < CodeDigits; i++ {
		max.Mul(max, big.NewInt(10))
	}
	n, err := rand.Int(rand.Reader, max)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%0*d", CodeDigits, n), nil
}

// Code returns the code to show.
func (s *Session) Code() string { return s.code }

// Expires returns the time of expiry.
func (s *Session) Expires() time.Time { return s.expires }

// State returns the current state (and checks the expiry on the way).
func (s *Session) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tickLocked()
	return s.state
}

func (s *Session) tickLocked() {
	if s.state == Waiting && !s.now().Before(s.expires) {
		s.state = Expired
	}
}

// Begin checks whether an attempt is allowed and returns the matching error otherwise. The code itself is checked
// only through the key exchange; Finish reports the result.
func (s *Session) Begin() (code string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tickLocked()
	switch s.state {
	case Waiting:
		return s.code, nil
	case Paired:
		return "", ErrUsed
	case Expired:
		return "", ErrExpired
	default:
		return "", ErrLocked
	}
}

// Finish reports the result of an attempt. A success uses up the code; the third failure locks.
// A success after expiry or after the lock does not count.
func (s *Session) Finish(ok bool) State {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tickLocked()
	if s.state != Waiting {
		return s.state
	}
	if ok {
		s.state = Paired
		return s.state
	}
	s.failures++
	if s.failures >= MaxFailures {
		s.state = Locked
	}
	return s.state
}

// Failures returns the number of failed guesses.
func (s *Session) Failures() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failures
}

// Reject reports a refusal after a proven code. It costs no failed guess; the MaxRejections-th one locks.
// In a final state it does not count.
func (s *Session) Reject() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tickLocked()
	if s.state != Waiting {
		return s.state
	}
	s.rejections++
	if s.rejections >= MaxRejections {
		s.state = Locked
	}
	return s.state
}

// Rejections returns the number of refusals.
func (s *Session) Rejections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rejections
}
