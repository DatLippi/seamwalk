// Package netz ist das ganze Netz aus Sicht eines Rechners: Jeder Dienst meldet im Ping seine eigenen Übergänge
// (Einträge) und die, die er von anderen gehört hat. So sieht jeder Rechner auch Rechner, mit denen er nicht direkt
// gekoppelt ist (c in a–b–c). Daraus macht Layout eine Karte auf einem Raster und Plan die Übergänge, die zu einer
// neuen Anordnung der Karte gehören.
//
// Die Einträge sind Anzeige, keine Vollmacht: Sie kommen nur von gekoppelten Rechnern, Namen und Seiten werden geprüft,
// Größen sind begrenzt, und ein Eintrag verfällt nach Expiry ohne neueren Stand (gemessen an der eigenen Uhr beim
// Empfang). Ein Eintrag, der nur im Kreis weitergereicht wird, bekommt keinen neueren Stand und verfällt so von selbst.
package netz

import (
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/datlippi/seamwalk/internal/trust"
)

// Grenzen der Netzsicht.
const (
	MaxEntries = 32              // so viele Rechner merkt sich eine Sicht höchstens
	MaxLinks   = 4               // ein Rechner hat höchstens einen Nachbarn je Kante
	MaxReport  = 16 << 10        // Bytes, die ein Bericht im Ping höchstens hat
	Expiry     = 2 * time.Minute // ohne neueren Stand verfällt ein Eintrag danach
)

// Link ist ein Übergang eines Rechners zu einem gekoppelten Nachbarn.
type Link struct {
	Peer   string     `json:"r"`           // der Nachbar
	Side   trust.Side `json:"s"`           // wo der Nachbar vom Rechner aus steht
	There  trust.Side `json:"d,omitempty"` // wo der Rechner beim Nachbarn steht; leer = Gegenseite
	Away   bool       `json:"a,omitempty"` // abseits: auf der Karte nicht benachbart, Übergang zu
	Online bool       `json:"o,omitempty"` // der Nachbar hat auf den letzten Ping geantwortet
}

// ThereSide ist die Kante, an der der Rechner beim Nachbarn steht.
func (l Link) ThereSide() trust.Side {
	if l.There != "" {
		return l.There
	}
	return l.Side.Opposite()
}

// Entry ist, was ein Rechner über sich selbst meldet.
type Entry struct {
	Origin string `json:"n"`           // der Rechner
	Stand  int64  `json:"t"`           // seine Uhr beim Melden (Unix-Millisekunden); neuer gewinnt
	Seat   bool   `json:"p,omitempty"` // er ist der Platz-Rechner (seine Angabe)
	Links  []Link `json:"l"`
}

// Check prüft einen Eintrag: gültige Namen, höchstens MaxLinks Übergänge, je Kante und je Nachbar höchstens einer.
func (e Entry) Check() error {
	if !trust.ValidName(e.Origin) {
		return fmt.Errorf("ungültiger Name %q", e.Origin)
	}
	if len(e.Links) > MaxLinks {
		return fmt.Errorf("%s meldet %d Übergänge (höchstens %d)", e.Origin, len(e.Links), MaxLinks)
	}
	sides, peers := map[trust.Side]bool{}, map[string]bool{}
	for _, l := range e.Links {
		if !trust.ValidName(l.Peer) || l.Peer == e.Origin {
			return fmt.Errorf("%s meldet einen ungültigen Nachbarn %q", e.Origin, l.Peer)
		}
		if _, err := trust.ParseSide(string(l.Side)); err != nil {
			return err
		}
		if l.There != "" {
			if _, err := trust.ParseSide(string(l.There)); err != nil {
				return err
			}
		}
		if sides[l.Side] || peers[l.Peer] {
			return fmt.Errorf("%s meldet zwei Übergänge an einer Kante oder zum selben Nachbarn", e.Origin)
		}
		sides[l.Side], peers[l.Peer] = true, true
	}
	return nil
}

// link liefert den Übergang des Eintrags zu peer.
func (e Entry) link(peer string) (Link, bool) {
	for _, l := range e.Links {
		if l.Peer == peer {
			return l, true
		}
	}
	return Link{}, false
}

type held struct {
	e    Entry
	seen time.Time // eigene Uhr beim Empfang des neuesten Stands
}

// View ist die Netzsicht eines Rechners: die Einträge der anderen, je Rechner der neueste Stand.
type View struct {
	mu      sync.Mutex
	self    string
	now     func() time.Time
	entries map[string]held
	dead    map[string]tomb // verfallene Rechner: ihr letzter Stand, damit eine weitergereichte Kopie nicht zurückkommt
}

type tomb struct {
	stand int64
	at    time.Time
}

// DeadFor ist, wie lange sich eine Sicht den letzten Stand eines verfallenen Rechners merkt.
const DeadFor = 5 * Expiry

// NewView liefert eine leere Sicht für den Rechner self.
func NewView(self string) *View {
	return &View{self: self, now: time.Now, entries: map[string]held{}, dead: map[string]tomb{}}
}

// SetClock ersetzt die Uhr (für Tests).
func (v *View) SetClock(now func() time.Time) { v.mu.Lock(); v.now = now; v.mu.Unlock() }

// Merge übernimmt einen Bericht (JSON-Liste von Einträgen). Ungültige Einträge und Einträge über sich selbst fallen
// weg; je Rechner gilt der neuere Stand. Liefert, ob sich etwas Sichtbares geändert hat (Übergänge, Platz, neuer Rechner).
func (v *View) Merge(report string) (changed bool, err error) {
	if report == "" {
		return false, nil
	}
	if len(report) > MaxReport {
		return false, fmt.Errorf("Netzbericht zu groß: %d Bytes (Grenze %d)", len(report), MaxReport)
	}
	var es []Entry
	if err := json.Unmarshal([]byte(report), &es); err != nil {
		return false, fmt.Errorf("Netzbericht unlesbar: %w", err)
	}
	if len(es) > MaxEntries {
		es = es[:MaxEntries]
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	for _, e := range es {
		if e.Origin == v.self || e.Check() != nil {
			continue
		}
		old, ok := v.entries[e.Origin]
		if ok && e.Stand <= old.e.Stand {
			continue
		}
		if d, dead := v.dead[e.Origin]; dead {
			if e.Stand <= d.stand {
				continue // eine Kopie von vor dem Verfall, nur im Kreis weitergereicht
			}
			delete(v.dead, e.Origin)
		}
		if !ok && len(v.entries) >= MaxEntries {
			continue
		}
		v.entries[e.Origin] = held{e: e, seen: now}
		if !ok || !sameLinks(old.e, e) {
			changed = true
		}
	}
	return changed, nil
}

func sameLinks(a, b Entry) bool {
	if a.Seat != b.Seat || len(a.Links) != len(b.Links) {
		return false
	}
	for _, l := range a.Links {
		m, ok := b.link(l.Peer)
		if !ok || m != l {
			return false
		}
	}
	return true
}

// Expire wirft Einträge weg, die länger als Expiry keinen neueren Stand bekommen haben. Liefert, ob einer wegfiel.
func (v *View) Expire() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	gone := false
	for k, h := range v.entries {
		if now.Sub(h.seen) > Expiry {
			delete(v.entries, k)
			if len(v.dead) < 4*MaxEntries {
				v.dead[k] = tomb{stand: h.e.Stand, at: now}
			}
			gone = true
		}
	}
	for k, d := range v.dead {
		if now.Sub(d.at) > DeadFor {
			delete(v.dead, k)
		}
	}
	return gone
}

// Forget wirft den Eintrag von name weg (etwa nach dem Entkoppeln).
func (v *View) Forget(name string) { v.mu.Lock(); delete(v.entries, name); v.mu.Unlock() }

// Entries liefert die Einträge der anderen, nach Namen sortiert.
func (v *View) Entries() []Entry {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make([]Entry, 0, len(v.entries))
	for _, h := range v.entries {
		out = append(out, h.e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Origin < out[j].Origin })
	return out
}

// Report baut den Bericht für einen Ping: den eigenen Eintrag zuerst, dann die gehörten (ohne den des Empfängers, der
// kennt sich selbst), alles zusammen höchstens MaxReport Bytes.
func (v *View) Report(own Entry, to string) string {
	es := []Entry{own}
	for _, e := range v.Entries() {
		if e.Origin != to && len(es) < MaxEntries {
			es = append(es, e)
		}
	}
	for len(es) > 0 {
		b, _ := json.Marshal(es)
		if len(b) <= MaxReport {
			return string(b)
		}
		es = es[:len(es)-1]
	}
	return ""
}
