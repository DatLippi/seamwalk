// Package trust hält die Liste der gekoppelten Rechner (peers.json).
//
// Nur wer hier steht, bekommt eine Verbindung über den eigenen Kanal. Ein Eintrag entsteht ausschließlich
// durch eine erfolgreiche Kopplung (package pairing) und verschwindet mit `seamwalk entkoppeln`.
package trust

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/lippistudio/seamwalk/internal/identity"
)

// Side ist die Lage eines Nachbarn aus Sicht dieses Rechners.
type Side string

const (
	Left   Side = "links"
	Right  Side = "rechts"
	Top    Side = "oben"
	Bottom Side = "unten"
)

// ParseSide akzeptiert links/rechts/oben/unten.
func ParseSide(s string) (Side, error) {
	switch Side(s) {
	case Left, Right, Top, Bottom:
		return Side(s), nil
	}
	return "", fmt.Errorf("unbekannte Seite %q (erlaubt: links, rechts, oben, unten)", s)
}

// Opposite liefert die Gegenseite: links bei A ist rechts bei B.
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

// Peer ist ein gekoppelter Rechner.
type Peer struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerabdruck"` // seamwalk-Zertifikat
	Addr        string `json:"adresse"`       // Host oder IP ohne Port
	Port        int    `json:"port"`          // eigener Kanal
	Side        Side   `json:"seite"`
	Seat        bool   `json:"platz,omitempty"`         // dieser Nachbar ist der Platz-Rechner
	SideSet     int64  `json:"seite_gesetzt,omitempty"` // wann die Seite zuletzt gesetzt wurde (Unix-Millisekunden); bei Abweichung gilt die neuere
}

// Store ist die Vertrauensliste. Alle Methoden sind nebenläufig sicher.
type Store struct {
	mu    sync.RWMutex
	path  string
	peers map[string]Peer
}

// Open lädt peers.json aus dir (leer, wenn es die Datei noch nicht gibt).
func Open(dir string) (*Store, error) {
	s := &Store{path: filepath.Join(dir, "peers.json"), peers: map[string]Peer{}}
	return s, s.Reload()
}

// Memory liefert einen Store ohne Datei (Tests, Vorführung).
func Memory() *Store { return &Store{peers: map[string]Peer{}} }

// Reload liest die Datei neu ein, etwa nachdem `seamwalk koppeln` einen Rechner ergänzt hat.
func (s *Store) Reload() error {
	if s.path == "" {
		return nil
	}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var list []Peer
	if err := json.Unmarshal(data, &list); err != nil {
		return fmt.Errorf("%s ist beschädigt: %w", s.path, err)
	}
	m := map[string]Peer{}
	for _, p := range list {
		if !identity.ValidFingerprint(p.Fingerprint) {
			return fmt.Errorf("%s: Fingerabdruck von %q ist ungültig", s.path, p.Name)
		}
		m[p.Name] = p
	}
	s.mu.Lock()
	s.peers = m
	s.mu.Unlock()
	return nil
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
	tmp := s.path + ".neu"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Add trägt einen Rechner ein oder ersetzt ihn. Ein Fingerabdruck darf nur zu einem Namen gehören.
// ErrNameTaken heißt: unter diesem Namen ist schon ein anderer Rechner gekoppelt.
var ErrNameTaken = errors.New("Name schon vergeben")

// ValidName: a–z, 0–9 und Bindestrich, 1 bis 63 Zeichen, nicht mit Bindestrich am Rand.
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

// Add nimmt einen Rechner auf. Derselbe Rechner (gleicher Fingerabdruck) darf seinen Namen wechseln; ein
// anderer Rechner unter einem vergebenen Namen wird abgelehnt (ErrNameTaken), statt den ersten zu verdrängen.
func (s *Store) Add(p Peer) error {
	if !ValidName(p.Name) {
		return fmt.Errorf("ungültiger Rechnername %q (erlaubt: a–z, 0–9, Bindestrich)", p.Name)
	}
	if !identity.ValidFingerprint(p.Fingerprint) {
		return fmt.Errorf("ungültiger Fingerabdruck für %q", p.Name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if q, ok := s.peers[p.Name]; ok && q.Fingerprint != p.Fingerprint {
		return fmt.Errorf("%w: %q ist schon ein anderer gekoppelter Rechner", ErrNameTaken, p.Name)
	}
	for n, q := range s.peers {
		if q.Fingerprint == p.Fingerprint && n != p.Name {
			delete(s.peers, n) // derselbe Rechner unter neuem Namen
		}
	}
	s.peers[p.Name] = p
	return s.save()
}

// Update ändert einen vorhandenen Eintrag.
func (s *Store) Update(name string, f func(*Peer)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.peers[name]
	if !ok {
		return fmt.Errorf("%q ist nicht gekoppelt", name)
	}
	f(&p)
	p.Name = name
	s.peers[name] = p
	return s.save()
}

// Remove entfernt einen Rechner.
func (s *Store) Remove(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.peers[name]; !ok {
		return fmt.Errorf("%q ist nicht gekoppelt", name)
	}
	delete(s.peers, name)
	return s.save()
}

// Get liefert einen Rechner nach Namen.
func (s *Store) Get(name string) (Peer, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.peers[name]
	return p, ok
}

// ByFingerprint sucht den Rechner zu einem Zertifikat. Das ist die einzige Stelle, an der der eigene Kanal
// entscheidet, ob eine Gegenstelle bekannt ist.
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

// List liefert alle Rechner, nach Namen sortiert.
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
