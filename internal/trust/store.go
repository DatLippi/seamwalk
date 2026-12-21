// Package trust hält die Liste der gekoppelten Rechner (peers.json).
//
// Nur wer hier steht, bekommt eine Verbindung über den eigenen Kanal. Ein Eintrag entsteht ausschließlich
// durch eine erfolgreiche Kopplung (package pairing) und verschwindet mit `seamwalk entkoppeln`.
//
// Dienst, Befehle und Oberfläche sind eigene Prozesse mit je einem Store auf derselben Datei. Jede Änderung liest
// darum die Datei unter einer Dateisperre (flock auf peers.json.sperre) neu, ändert genau einen Eintrag und schreibt
// zurück. Ein Prozess mit altem Stand kann so keinen Rechner zurückbringen, den ein anderer entfernt hat.
//
// Beim Lesen werden Fingerabdruck, Seite, Seite drüben und Kantenmodus jedes Eintrags geprüft; ein ungültiger Wert
// (etwa von Hand eingetragen) bricht das Laden mit einer Meldung ab, die Datei und Rechner nennt.
//
// An einer Kante steht höchstens ein Nachbar: Add, Update und SetSide prüfen die Belegung unter derselben Dateisperre,
// unter der sie schreiben.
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
	// SideByMap heißt: Die Seite stammt von der Netzkarte (ApplyLayout, Auftrag), nicht von einem Befehl. Der Ping
	// meldet es als „seite_karte“; ein Nachbar mit „anordnung_sperren“ übernimmt eine solche Änderung nicht.
	SideByMap bool `json:"seite_von_karte,omitempty"`
	// Edge ist der Modus des Übergangs von hier zu diesem Nachbarn: leer = wie alle (config.kante), sonst nahtlos,
	// halten, umschalten oder gesperrt. Gilt nur auf diesem Rechner.
	Edge string `json:"kante,omitempty"`
	// SideThere ist die Kante, an der dieser Rechner drüben beim Nachbarn steht, wenn sie nicht die Gegenseite von Side
	// ist (Übergang über Eck: hier links hinaus, drüben unten hinein). Leer = Gegenseite, wie bei jeder Kopplung.
	SideThere Side `json:"seite_drueben,omitempty"`
	// Away heißt abseits: Auf der Karte liegen die beiden Rechner nicht nebeneinander, der Übergang ist zu, die Kopplung
	// bleibt. Side und SideThere halten nur die Kante frei, die der Übergang belegt.
	Away bool `json:"abseits,omitempty"`
}

// There ist die Kante, an der dieser Rechner beim Nachbarn steht: SideThere, sonst die Gegenseite von Side.
func (p Peer) There() Side {
	if p.SideThere != "" {
		return p.SideThere
	}
	return p.Side.Opposite()
}

// Diagonal sagt, ob der Übergang über Eck läuft (drüben nicht die Gegenseite).
func (p Peer) Diagonal() bool { return p.There() != p.Side.Opposite() }

// ThereFor normalisiert die Kante drüben: die Gegenseite von side wird leer gespeichert.
func ThereFor(side, there Side) Side {
	if there == side.Opposite() {
		return ""
	}
	return there
}

// Store ist die Vertrauensliste. Alle Methoden sind nebenläufig sicher.
type Store struct {
	mu    sync.RWMutex
	path  string
	peers map[string]Peer
	gone  []Peer // beim Neulesen verschwundene Einträge, bis TakeGone sie abholt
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
	m, err := s.readFile()
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.replaceLocked(m)
	s.mu.Unlock()
	return nil
}

// readFile liest peers.json (leer, wenn es sie nicht gibt).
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
		return nil, fmt.Errorf("%s ist beschädigt: %w", s.path, err)
	}
	for _, p := range list {
		if !identity.ValidFingerprint(p.Fingerprint) {
			return nil, fmt.Errorf("%s: Fingerabdruck von %q ist ungültig", s.path, p.Name)
		}
		// Wie config.json: ein ungültiger Wert bricht das Laden ab, statt still eine offene Kante zu ergeben.
		if err := checkLayout(p); err != nil {
			return nil, fmt.Errorf("%s: %w", s.path, err)
		}
		m[p.Name] = p
	}
	return m, nil
}

// checkLayout prüft Seite, Seite drüben und Kantenmodus eines Eintrags.
func checkLayout(p Peer) error {
	if _, err := ParseSide(string(p.Side)); err != nil {
		return fmt.Errorf("Seite von %q: %w", p.Name, err)
	}
	if p.SideThere != "" {
		if _, err := ParseSide(string(p.SideThere)); err != nil {
			return fmt.Errorf("Seite drüben von %q: %w", p.Name, err)
		}
	}
	if !config.ValidPeerEdge(p.Edge) {
		return fmt.Errorf("Kantenmodus von %q: unbekannt %q (erlaubt: nahtlos, halten, umschalten, gesperrt oder leer)", p.Name, p.Edge)
	}
	return nil
}

// checkStored lehnt einen Eintrag ab, den readFile beim nächsten Lesen nicht annähme; sonst sperrte ein einziger
// Eintrag die ganze Datei. Der Store ohne Datei (Memory) nimmt auch unvollständige Einträge.
func (s *Store) checkStored(p Peer) error {
	if s.path == "" {
		return nil
	}
	return checkLayout(p)
}

// replaceLocked übernimmt m und merkt sich, wer dabei verschwunden oder durch einen anderen Rechner ersetzt ist.
func (s *Store) replaceLocked(m map[string]Peer) {
	for n, p := range s.peers {
		if q, ok := m[n]; !ok || q.Fingerprint != p.Fingerprint {
			s.gone = append(s.gone, p)
		}
	}
	s.peers = m
}

// TakeGone liefert die Rechner, die seit dem letzten Aufruf beim Neulesen der Datei verschwunden sind (von einem
// anderen Prozess entkoppelt), und vergisst die Liste. Der Dienst beendet damit, was diese Rechner noch offen haben.
func (s *Store) TakeGone() []Peer {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.gone
	s.gone = nil
	return g
}

// mutate liest die Datei unter der Dateisperre neu, wendet f auf den aktuellen Stand an und schreibt zurück.
func (s *Store) mutate(f func(m map[string]Peer) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return f(s.peers)
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	lk, err := os.OpenFile(s.path+".sperre", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lk.Close() // gibt die Sperre frei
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
	return s.mutate(func(m map[string]Peer) error {
		if q, ok := m[p.Name]; ok && q.Fingerprint != p.Fingerprint {
			return fmt.Errorf("%w: %q ist schon ein anderer gekoppelter Rechner", ErrNameTaken, p.Name)
		}
		others := map[string]Peer{} // derselbe Rechner (gleicher Fingerabdruck, auch unter altem Namen) zählt nicht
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
				delete(m, n) // derselbe Rechner unter neuem Namen
				if p.Edge == "" {
					p.Edge = q.Edge
				}
			}
		}
		if q, ok := m[p.Name]; ok && p.Edge == "" {
			p.Edge = q.Edge // neu gekoppelt: der eigene Modus des Übergangs bleibt
		}
		if err := s.checkStored(p); err != nil {
			return err
		}
		m[p.Name] = p
		return nil
	})
}

// Update ändert einen vorhandenen Eintrag. Ist er inzwischen aus der Datei verschwunden, bleibt er weg. Stellt f ihn
// an eine Kante, an der schon ein anderer steht, bleibt alles, wie es ist (*SideTakenError).
func (s *Store) Update(name string, f func(*Peer)) error {
	return s.mutate(func(m map[string]Peer) error {
		p, ok := m[name]
		if !ok {
			return fmt.Errorf("%q ist nicht gekoppelt", name)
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

// sideFree prüft, ob an side außer name niemand steht (leer heißt: keine Kante).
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

// SideTakenError heißt: An dieser Kante steht schon ein anderer Nachbar.
type SideTakenError struct {
	Side   Side
	Holder string
}

func (e *SideTakenError) Error() string {
	return fmt.Sprintf("%s steht schon %s – an einer Kante steht nur ein Rechner", e.Holder, e.Side)
}

// SetSide stellt name an side (there: Kante drüben, leer = Gegenseite; at: Zeitpunkt der Einstellung). Steht dort schon
// ein anderer Nachbar, bleibt alles, wie es ist (*SideTakenError). Prüfen und Schreiben laufen in Update unter einer
// Sperre, so landen zwei gleichzeitige Anordnungen nie an derselben Kante.
func (s *Store) SetSide(name string, side, there Side, at int64) error {
	return s.SetLink(name, side, there, at, false, false)
}

// SetLink ist SetSide mit dem Schalter abseits: away schließt den Übergang, ohne die Kopplung zu lösen. Seite und
// Schalter stehen in einem Schreibvorgang unter derselben Sperre. byMap merkt, dass die Änderung von der Karte kam.
func (s *Store) SetLink(name string, side, there Side, at int64, away, byMap bool) error {
	if _, err := ParseSide(string(side)); err != nil {
		return err
	}
	return s.Update(name, func(p *Peer) {
		p.Side, p.SideThere, p.SideSet, p.Away, p.SideByMap = side, ThereFor(side, there), at, away, byMap
	})
}

// Remove entfernt einen Rechner.
func (s *Store) Remove(name string) error {
	return s.mutate(func(m map[string]Peer) error {
		if _, ok := m[name]; !ok {
			return fmt.Errorf("%q ist nicht gekoppelt", name)
		}
		delete(m, name)
		return nil
	})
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
