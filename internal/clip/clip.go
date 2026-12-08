// Package clip ist der Schleifenschutz der gemeinsamen Zwischenablage.
//
// Jeder Rechner schickt nur eigene Änderungen an alle Nachbarn; Empfangenes wird nie weitergereicht. Schreibt
// seamwalk einen empfangenen Inhalt in die lokale Zwischenablage, meldet der Desktop das als Änderung – Sync
// erkennt sie am Hash und schickt sie nicht zurück. Inhalte über der Größengrenze werden weder geschickt noch
// angenommen.
package clip

import (
	"crypto/sha256"
	"fmt"
	"sync"
	"time"

	"github.com/lippistudio/seamwalk/internal/desktop"
)

// Hash ist der Fingerabdruck eines Inhalts (Typ und Daten).
type Hash [32]byte

// HashOf berechnet ihn.
func HashOf(it desktop.Item) Hash {
	// Nur der Inhalt zählt: wl-copy meldet denselben Text mal als text/plain, mal mit charset – das ist kein neuer Inhalt.
	h := sha256.New()
	h.Write(it.Data)
	var out Hash
	copy(out[:], h.Sum(nil))
	return out
}

// Gründe, aus denen ein Inhalt nicht geschickt wird.
const (
	ReasonEcho  = "eben empfangen"
	ReasonSame  = "unverändert"
	ReasonEmpty = "leer"
)

// Sync merkt sich, was empfangen und was geschickt wurde.
type Sync struct {
	mu       sync.Mutex
	max      int64
	applied  map[Hash]time.Time
	lastSent Hash
	now      func() time.Time
}

// EchoWindow ist, wie lange ein empfangener Inhalt als Echo gilt. Es fängt den Beobachter der Zwischenablage
// ab, der einen eben geschriebenen Inhalt verspätet meldet (auch nach einem neueren). Länger darf es nicht
// sein: Kopiert man denselben Inhalt später bewusst noch einmal, muss er wieder hinübergehen.
const EchoWindow = 3 * time.Second

// New baut einen Sync mit Größengrenze max (Bytes).
func New(max int64, now func() time.Time) *Sync {
	if now == nil {
		now = time.Now
	}
	return &Sync{max: max, applied: map[Hash]time.Time{}, now: now}
}

// TooBig liefert einen Fehler, wenn it die Grenze überschreitet.
func (s *Sync) TooBig(it desktop.Item) error {
	if int64(len(it.Data)) > s.max {
		return fmt.Errorf("Zwischenablage zu groß: %.1f MB (Grenze %.0f MB)", float64(len(it.Data))/(1<<20), float64(s.max)/(1<<20))
	}
	return nil
}

// Local entscheidet über eine lokale Änderung: send=true heißt an alle Nachbarn schicken.
func (s *Sync) Local(it desktop.Item) (send bool, reason string, err error) {
	if len(it.Data) == 0 {
		return false, ReasonEmpty, nil
	}
	if err := s.TooBig(it); err != nil {
		return false, "", err
	}
	h := HashOf(it)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
	if _, ok := s.applied[h]; ok {
		return false, ReasonEcho, nil
	}
	if h == s.lastSent {
		return false, ReasonSame, nil
	}
	s.lastSent = h
	return true, "", nil
}

// Baseline merkt sich den Inhalt, der schon beim Start in der Zwischenablage liegt, ohne ihn zu schicken: Ein
// Passwort, das vor dem Anmelden kopiert wurde, geht nicht an alle Rechner.
func (s *Sync) Baseline(it desktop.Item) {
	if len(it.Data) == 0 || s.TooBig(it) != nil {
		return
	}
	s.mu.Lock()
	s.lastSent = HashOf(it)
	s.mu.Unlock()
}

// Remote nimmt einen empfangenen Inhalt an (apply=true heißt in die lokale Zwischenablage schreiben) und merkt
// sich seinen Hash, damit das folgende Änderungs-Ereignis nicht zurückgeschickt wird.
func (s *Sync) Remote(it desktop.Item) (apply bool, err error) {
	if err := s.TooBig(it); err != nil {
		return false, err
	}
	h := HashOf(it)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
	s.applied[h] = s.now()
	// Was gerade von außen kam, gilt auch als „zuletzt geschickt“: kopiert man es hier erneut, geht nichts raus.
	s.lastSent = h
	return true, nil
}

func (s *Sync) pruneLocked() {
	cut := s.now().Add(-EchoWindow)
	for h, t := range s.applied {
		if !t.After(cut) {
			delete(s.applied, h)
		}
	}
}
