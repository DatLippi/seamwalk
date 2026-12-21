// Package trust holds the list of paired machines (peers.json).
//
// Only who is listed here gets a connection over the own channel. An entry comes only from a successful pairing
// (package pairing) and goes away with `seamwalk unpair`.
//
// Service, commands and interface are separate processes, each with its own Store on the same file. So every change
// rereads the file under a file lock (flock on peers.json.lock), changes exactly one entry and writes it back. A
// process with a stale copy can thus never bring back a machine that another one removed.
//
// On reading, fingerprint, side, side there and edge mode of every entry are checked; an invalid value (entered by
// hand, say) stops loading with a message that names the file and the machine.
//
// At most one neighbor stands at an edge: Add, Update and SetSide check who holds it under the same file lock under
// which they write.
package trust

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"syscall"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/identity"
)

// Side is where a neighbor stands as seen from this machine.
type Side string

const (
	Left   Side = "left"
	Right  Side = "right"
	Top    Side = "top"
	Bottom Side = "bottom"
)

// ParseSide accepts left/right/top/bottom.
func ParseSide(s string) (Side, error) {
	switch Side(s) {
	case Left, Right, Top, Bottom:
		return Side(s), nil
	}
	return "", fmt.Errorf("unknown side %q (allowed: left, right, top, bottom)", s)
}

// Opposite returns the opposite side: left on A is right on B.
func (s Side) Opposite() Side {
	switch s {
	case Left:
		return Right
	case Right:
		return Left
	case Top:
		return Bottom
	case Bottom:
		return Top
	}
	return s
}

// Peer is a paired machine.
type Peer struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"` // seamwalk certificate
	Addr        string `json:"address"`     // host or IP without port
	Port        int    `json:"port"`        // own channel
	Side        Side   `json:"side"`
	Seat        bool   `json:"seat,omitempty"`     // this neighbor is the seat machine
	SideSet     int64  `json:"side_set,omitempty"` // when the side was last set (Unix milliseconds); on a mismatch the newer one wins
	// SideByMap means: the side comes from the network map (ApplyLayout, order), not from a command. The ping reports
	// it as "side_by_map"; a neighbor with "arrange_locked" does not adopt such a change.
	SideByMap bool `json:"side_by_map,omitempty"`
	// Edge is the mode of the transition from here to this neighbor: empty = like all (config edge), otherwise
	// seamless, hold, toggle or locked. Applies only on this machine.
	Edge string `json:"edge,omitempty"`
	// SideThere is the edge at which this machine stands over there on the neighbor, when it is not the opposite of
	// Side (transition across a corner: out on the left here, in at the bottom there). Empty = opposite side, as with
	// every pairing.
	SideThere Side `json:"side_there,omitempty"`
	// Away means: on the map the two machines are not next to each other, the transition is closed, the pairing stays.
	// Side and SideThere only keep free the edge that the transition holds.
	Away bool `json:"away,omitempty"`
}

// There is the edge at which this machine stands on the neighbor: SideThere, otherwise the opposite of Side.
func (p Peer) There() Side {
	if p.SideThere != "" {
		return p.SideThere
	}
	return p.Side.Opposite()
}

// Diagonal says whether the transition runs across a corner (not the opposite side there).
func (p Peer) Diagonal() bool { return p.There() != p.Side.Opposite() }

// ThereFor normalizes the edge there: the opposite of side is stored as empty.
func ThereFor(side, there Side) Side {
	if there == side.Opposite() {
		return ""
	}
	return there
}

// Store is the trust list. All methods are safe for concurrent use.
type Store struct {
	mu    sync.RWMutex
	path  string
	peers map[string]Peer
	gone  []Peer // entries gone on a reread, until TakeGone collects them
}

// Open loads peers.json from dir (empty if the file does not exist yet).
func Open(dir string) (*Store, error) {
	s := &Store{path: filepath.Join(dir, "peers.json"), peers: map[string]Peer{}}
	return s, s.Reload()
}

// Memory returns a Store without a file (tests, demo).
func Memory() *Store { return &Store{peers: map[string]Peer{}} }

// Reload rereads the file, for example after `seamwalk pair` added a machine.
func (s *Store) Reload() error {
	if s.path == "" {
		return nil
	}
	m, err := s.readFile()
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.replaceLocked(m)
	s.mu.Unlock()
	return nil
}

// readFile reads peers.json (empty if it does not exist).
func (s *Store) readFile() (map[string]Peer, error) {
	m := map[string]Peer{}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Peer
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("%s is damaged: %w", s.path, err)
	}
	for _, p := range list {
		if !identity.ValidFingerprint(p.Fingerprint) {
			return nil, fmt.Errorf("%s: fingerprint of %q is invalid", s.path, p.Name)
		}
		// Like config.json: an invalid value stops loading instead of quietly giving an open edge.
		if err := checkLayout(p); err != nil {
			return nil, fmt.Errorf("%s: %w", s.path, err)
		}
		m[p.Name] = p
	}
	return m, nil
}

// checkLayout checks side, side there and edge mode of an entry.
func checkLayout(p Peer) error {
	if _, err := ParseSide(string(p.Side)); err != nil {
		return fmt.Errorf("side of %q: %w", p.Name, err)
	}
	if p.SideThere != "" {
		if _, err := ParseSide(string(p.SideThere)); err != nil {
			return fmt.Errorf("side there of %q: %w", p.Name, err)
		}
	}
	if !config.ValidPeerEdge(p.Edge) {
		return fmt.Errorf("edge mode of %q: unknown %q (allowed: seamless, hold, toggle, locked or empty)", p.Name, p.Edge)
	}
	return nil
}

// checkStored refuses an entry that readFile would not accept on the next read; otherwise a single entry would lock
// up the whole file. The Store without a file (Memory) takes incomplete entries too.
func (s *Store) checkStored(p Peer) error {
	if s.path == "" {
		return nil
	}
	return checkLayout(p)
}

// replaceLocked takes over m and notes who is gone or was replaced by another machine in the process.
func (s *Store) replaceLocked(m map[string]Peer) {
	for n, p := range s.peers {
		if q, ok := m[n]; !ok || q.Fingerprint != p.Fingerprint {
			s.gone = append(s.gone, p)
		}
	}
	s.peers = m
}

// TakeGone returns the machines that vanished when the file was reread since the last call (unpaired by another
// process), and forgets the list. The service uses it to end what these machines still hold open.
func (s *Store) TakeGone() []Peer {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.gone
	s.gone = nil
	return g
}

// mutate rereads the file under the file lock, applies f to the current state and writes it back.
func (s *Store) mutate(f func(m map[string]Peer) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return f(s.peers)
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	lk, err := os.OpenFile(s.path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lk.Close() // releases the lock
	if err := syscall.Flock(int(lk.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	m, err := s.readFile()
	if err != nil {
		return err
	}
	s.replaceLocked(m)
	if err := f(s.peers); err != nil {
		return err
	}
	return s.save()
}

func (s *Store) save() error {
	if s.path == "" {
		return nil
	}
	list := s.listLocked()
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".new"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Add enters a machine or replaces it. A fingerprint may belong to one name only.
// ErrNameTaken means: another machine is already paired under this name.
var ErrNameTaken = errors.New("name already taken")

// ValidName: a–z, 0–9 and hyphen, 1 to 63 characters, no hyphen at either end.
func ValidName(n string) bool {
	if n == "" || len(n) > 63 || n[0] == '-' || n[len(n)-1] == '-' {
		return false
	}
	for _, r := range n {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// Add takes in a machine. The same machine (same fingerprint) may change its name; another machine under a taken
// name is refused (ErrNameTaken) instead of pushing out the first one.
func (s *Store) Add(p Peer) error {
	if !ValidName(p.Name) {
		return fmt.Errorf("invalid machine name %q (allowed: a–z, 0–9, hyphen)", p.Name)
	}
	if !identity.ValidFingerprint(p.Fingerprint) {
		return fmt.Errorf("invalid fingerprint for %q", p.Name)
	}
	return s.mutate(func(m map[string]Peer) error {
		if q, ok := m[p.Name]; ok && q.Fingerprint != p.Fingerprint {
			return fmt.Errorf("%w: %q is already another paired machine", ErrNameTaken, p.Name)
		}
		others := map[string]Peer{} // the same machine (same fingerprint, also under an old name) does not count
		for n, q := range m {
			if q.Fingerprint != p.Fingerprint {
				others[n] = q
			}
		}
		if err := sideFree(others, p.Name, p.Side); err != nil {
			return err
		}
		for n, q := range m {
			if q.Fingerprint == p.Fingerprint && n != p.Name {
				delete(m, n) // the same machine under a new name
				if p.Edge == "" {
					p.Edge = q.Edge
				}
			}
		}
		if q, ok := m[p.Name]; ok && p.Edge == "" {
			p.Edge = q.Edge // paired again: the transition's own mode stays
		}
		if err := s.checkStored(p); err != nil {
			return err
		}
		m[p.Name] = p
		return nil
	})
}

// Update changes an existing entry. If it has vanished from the file in the meantime, it stays gone. If f puts it at
// an edge where another one already stands, everything stays as it is (*SideTakenError).
func (s *Store) Update(name string, f func(*Peer)) error {
	return s.mutate(func(m map[string]Peer) error {
		p, ok := m[name]
		if !ok {
			return fmt.Errorf("%q is not paired", name)
		}
		before := p.Side
		f(&p)
		p.Name = name
		if err := s.checkStored(p); err != nil {
			return err
		}
		if p.Side != before {
			if err := sideFree(m, name, p.Side); err != nil {
				return err
			}
		}
		m[name] = p
		return nil
	})
}

// sideFree checks that nobody but name stands at side (empty means: no edge).
func sideFree(m map[string]Peer, name string, side Side) error {
	if side == "" {
		return nil
	}
	if _, err := ParseSide(string(side)); err != nil {
		return err
	}
	for n, q := range m {
		if n != name && q.Side == side {
			return &SideTakenError{Side: side, Holder: n}
		}
	}
	return nil
}

// SideTakenError means: another neighbor already stands at this edge.
type SideTakenError struct {
	Side   Side
	Holder string
}

func (e *SideTakenError) Error() string {
	return fmt.Sprintf("%s is already on side %s – only one machine fits on an edge", e.Holder, e.Side)
}

// SetSide puts name at side (there: the edge there, empty = opposite side; at: time of the setting). If another
// neighbor already stands there, everything stays as it is (*SideTakenError). Checking and writing run in Update under
// one lock, so two simultaneous layouts never end up on the same edge.
func (s *Store) SetSide(name string, side, there Side, at int64) error {
	return s.SetLink(name, side, there, at, false, false)
}

// SetLink is SetSide with the away switch: away closes the transition without undoing the pairing. Side and switch
// are written in one write under the same lock. byMap notes that the change came from the map.
func (s *Store) SetLink(name string, side, there Side, at int64, away, byMap bool) error {
	if _, err := ParseSide(string(side)); err != nil {
		return err
	}
	return s.Update(name, func(p *Peer) {
		p.Side, p.SideThere, p.SideSet, p.Away, p.SideByMap = side, ThereFor(side, there), at, away, byMap
	})
}

// Remove removes a machine.
func (s *Store) Remove(name string) error {
	return s.mutate(func(m map[string]Peer) error {
		if _, ok := m[name]; !ok {
			return fmt.Errorf("%q is not paired", name)
		}
		delete(m, name)
		return nil
	})
}

// Get returns a machine by name.
func (s *Store) Get(name string) (Peer, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.peers[name]
	return p, ok
}

// ByFingerprint finds the machine for a certificate. This is the only place where the own channel decides whether
// a peer is known.
func (s *Store) ByFingerprint(fp string) (Peer, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.peers {
		if p.Fingerprint == fp {
			return p, true
		}
	}
	return Peer{}, false
}

// List returns all machines, sorted by name.
func (s *Store) List() []Peer {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.listLocked()
}

func (s *Store) listLocked() []Peer {
	out := make([]Peer, 0, len(s.peers))
	for _, p := range s.peers {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
