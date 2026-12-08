// Package pairing koppelt zwei Rechner mit einem 6-stelligen Code.
//
// Rechner A (`seamwalk koppeln`) zeigt einen Code und wartet; Rechner B (`seamwalk koppeln ADRESSE`) fragt den Code
// ab. Beide leiten daraus mit CPace (einem PAKE: passwortgestützter Schlüsseltausch) einen gemeinsamen Schlüssel ab.
// Wer den Code nicht kennt, bekommt einen anderen Schlüssel und kann die folgenden Nachrichten weder lesen noch
// fälschen; ein Mithörer kann den Code nicht offline raten. Erst B beweist den Schlüssel, dann antwortet A – so gibt
// A gegenüber einem falschen Code nichts von sich preis.
//
// Session ist die Zustandsmaschine des wartenden Rechners: Der Code gilt 120 Sekunden, führt höchstens einmal zu
// einer Kopplung und sperrt nach drei Fehlversuchen.
package pairing

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"
)

// State ist der Zustand einer Kopplungssitzung.
type State int

const (
	Waiting State = iota // wartet auf den Code
	Paired               // gekoppelt, Code verbraucht
	Expired              // Zeit abgelaufen
	Locked               // zu viele Fehlversuche
)

func (s State) String() string {
	switch s {
	case Waiting:
		return "wartend"
	case Paired:
		return "gekoppelt"
	case Expired:
		return "abgelaufen"
	case Locked:
		return "gesperrt"
	}
	return "?"
}

// Grenzen einer Sitzung.
const (
	CodeLifetime = 120 * time.Second
	MaxFailures  = 3
	CodeDigits   = 6
)

// Fehler, die beide Seiten sehen.
var (
	ErrWrongCode = errors.New("falscher Code")
	ErrExpired   = errors.New("der Code ist abgelaufen – `seamwalk koppeln` neu starten (auf dem Rechner, der den Code zeigt)")
	ErrLocked    = errors.New("zu viele Fehlversuche – `seamwalk koppeln` neu starten (auf dem Rechner, der den Code zeigt) und mit dem neuen Code beitreten")
	ErrUsed      = errors.New("dieser Code wurde schon benutzt")
)

// Session hält Code, Ablauf und Fehlversuche.
type Session struct {
	mu       sync.Mutex
	code     string
	expires  time.Time
	failures int
	state    State
	now      func() time.Time
}

// NewSession erzeugt einen zufälligen Code. now darf nil sein (dann time.Now).
func NewSession(now func() time.Time) (*Session, error) {
	code, err := RandomCode()
	if err != nil {
		return nil, err
	}
	return NewSessionWithCode(code, now), nil
}

// NewSessionWithCode ist für Tests und die Vorführung.
func NewSessionWithCode(code string, now func() time.Time) *Session {
	if now == nil {
		now = time.Now
	}
	return &Session{code: code, expires: now().Add(CodeLifetime), now: now}
}

// RandomCode liefert CodeDigits gleichverteilte Ziffern.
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

// Code liefert den Code zum Anzeigen.
func (s *Session) Code() string { return s.code }

// Expires liefert den Ablaufzeitpunkt.
func (s *Session) Expires() time.Time { return s.expires }

// State liefert den aktuellen Zustand (prüft dabei den Ablauf).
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

// Begin prüft, ob ein Versuch erlaubt ist, und liefert sonst den passenden Fehler. Der Code selbst wird erst
// über den Schlüsseltausch geprüft; das Ergebnis meldet Finish.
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

// Finish meldet das Ergebnis eines Versuchs. Ein Erfolg verbraucht den Code; der dritte Fehlschlag sperrt.
// Ein Erfolg nach Ablauf oder nach Sperre zählt nicht.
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

// Failures liefert die Zahl der Fehlversuche.
func (s *Session) Failures() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failures
}
