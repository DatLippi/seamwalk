// Package clip is the loop guard of the shared clipboard.
//
// Every machine sends only its own changes to all neighbors; what it received is never passed on. When seamwalk
// writes received content into the local clipboard, the desktop reports that as a change – Sync recognizes it by its
// hash and does not send it back. Content above the size limit is neither sent nor accepted.
package clip

import (
	"crypto/sha256"
	"fmt"
	"sync"
	"time"

	"github.com/datlippi/seamwalk/internal/desktop"
)

// Hash is the fingerprint of a piece of content (type and data).
type Hash [32]byte

// HashOf computes it.
func HashOf(it desktop.Item) Hash {
	// Only the content counts: wl-copy reports the same text sometimes as text/plain, sometimes with a charset – that is no new content.
	h := sha256.New()
	h.Write(it.Data)
	var out Hash
	copy(out[:], h.Sum(nil))
	return out
}

// Reasons for not sending a piece of content.
const (
	ReasonEcho  = "just received"
	ReasonSame  = "unchanged"
	ReasonEmpty = "empty"
)

// Sync remembers what was received and what was sent.
type Sync struct {
	mu       sync.Mutex
	max      int64
	applied  map[Hash]time.Time
	lastSent Hash
	now      func() time.Time
}

// EchoWindow is how long received content counts as an echo. It catches the clipboard watcher that reports content
// just written with a delay (even after newer content). It must not be longer: when someone deliberately copies the
// same content again later, it has to go over again.
const EchoWindow = 3 * time.Second

// New builds a Sync with size limit max (bytes).
func New(max int64, now func() time.Time) *Sync {
	if now == nil {
		now = time.Now
	}
	return &Sync{max: max, applied: map[Hash]time.Time{}, now: now}
}

// TooBig returns an error when it exceeds the limit.
func (s *Sync) TooBig(it desktop.Item) error {
	if int64(len(it.Data)) > s.max {
		return fmt.Errorf("clipboard too large: %.1f MB (limit %.0f MB)", float64(len(it.Data))/(1<<20), float64(s.max)/(1<<20))
	}
	return nil
}

// Local decides on a local change: send=true means send it to all neighbors.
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

// Baseline notes the content that is already in the clipboard at start, without sending it: a password copied before
// logging in does not go to all machines.
func (s *Sync) Baseline(it desktop.Item) {
	if len(it.Data) == 0 || s.TooBig(it) != nil {
		return
	}
	s.mu.Lock()
	s.lastSent = HashOf(it)
	s.mu.Unlock()
}

// Remote accepts received content (apply=true means write it into the local clipboard) and notes its hash, so the
// change event that follows is not sent back.
func (s *Sync) Remote(it desktop.Item) (apply bool, err error) {
	if err := s.TooBig(it); err != nil {
		return false, err
	}
	h := HashOf(it)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
	s.applied[h] = s.now()
	// What just came from outside also counts as "last sent": copying it here again sends nothing.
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
