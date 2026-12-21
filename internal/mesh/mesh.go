// Package mesh is the whole network as one machine sees it: every service reports its own links (entries) in the
// ping, along with the ones it heard from others. So every machine also sees machines it is not directly paired with
// (c in a–b–c). From that, Layout makes a map on a grid, and Plan works out the links that belong to a new layout of
// the map.
//
// Entries are for display, not authority: they come only from paired machines, names and sides are checked, sizes
// are limited, and an entry expires after Expiry without a newer stamp (measured by the own clock on receipt). An
// entry that is only passed around in a loop gets no newer stamp and so expires by itself.
package mesh

import (
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/datlippi/seamwalk/internal/trust"
)

// Limits of the mesh view.
const (
	MaxEntries = 32               // a view remembers at most this many machines
	MaxLinks   = 4                // a machine has at most one neighbor per edge
	MaxReport  = 16 << 10         // bytes a report in the ping has at most
	Expiry     = 2 * time.Minute  // without a newer stamp an entry expires after this
	MaxAhead   = 10 * time.Minute // how far an entry's stamp may be ahead of the own clock
	MaxPerVia  = 8                // at most this many machines that are not directly paired one neighbor brings into the view
)

// Link is a machine's link to a paired neighbor.
type Link struct {
	Peer   string     `json:"r"`           // the neighbor
	Side   trust.Side `json:"s"`           // where the neighbor stands as seen from the machine
	There  trust.Side `json:"d,omitempty"` // where the machine stands at the neighbor; empty = opposite side
	Away   bool       `json:"a,omitempty"` // away: not next to each other on the map, link closed
	Online bool       `json:"o,omitempty"` // the neighbor answered the last ping
}

// ThereSide is the edge at which the machine stands at the neighbor.
func (l Link) ThereSide() trust.Side {
	if l.There != "" {
		return l.There
	}
	return l.Side.Opposite()
}

// Entry is what a machine reports about itself.
type Entry struct {
	Origin string `json:"n"`           // the machine
	Stamp  int64  `json:"t"`           // its clock when reporting (Unix milliseconds); newer wins
	Seat   bool   `json:"p,omitempty"` // it is the seat machine (its own claim)
	Links  []Link `json:"l"`
}

// Check checks an entry: valid names, at most MaxLinks links, at most one per edge and per neighbor.
func (e Entry) Check() error {
	if !trust.ValidName(e.Origin) {
		return fmt.Errorf("invalid name %q", e.Origin)
	}
	if len(e.Links) > MaxLinks {
		return fmt.Errorf("%s reports %d links (at most %d)", e.Origin, len(e.Links), MaxLinks)
	}
	sides, peers := map[trust.Side]bool{}, map[string]bool{}
	for _, l := range e.Links {
		if !trust.ValidName(l.Peer) || l.Peer == e.Origin {
			return fmt.Errorf("%s reports an invalid neighbor %q", e.Origin, l.Peer)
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
			return fmt.Errorf("%s reports two links on one edge or to the same neighbor", e.Origin)
		}
		sides[l.Side], peers[l.Peer] = true, true
	}
	return nil
}

// link returns the entry's link to peer.
func (e Entry) link(peer string) (Link, bool) {
	for _, l := range e.Links {
		if l.Peer == peer {
			return l, true
		}
	}
	return Link{}, false
}

type held struct {
	e        Entry
	seen     time.Time // own clock on receipt of the newest stamp
	via      string    // the neighbor that brought the machine into the view ("" = no sender, only in tests)
	fromSelf bool      // the stamp came from the machine itself (directly paired)
}

// View is a machine's mesh view: the entries of the others, the newest stamp per machine.
type View struct {
	mu      sync.Mutex
	self    string
	now     func() time.Time
	entries map[string]held
	dead    map[string]tomb // expired machines: their last stamp, so a copy passed around does not come back
	direct  func(name string) bool
}

type tomb struct {
	stamp int64
	at    time.Time
}

// DeadFor is how long a view remembers the last stamp of an expired machine.
const DeadFor = 5 * Expiry

// NewView returns an empty view for the machine self.
func NewView(self string) *View {
	return &View{self: self, now: time.Now, entries: map[string]held{}, dead: map[string]tomb{}}
}

// SetDirect tells the view which machines are directly paired. About them only what they report themselves counts:
// a neighbor can neither replace nor evict the entry of another directly paired machine.
func (v *View) SetDirect(direct func(name string) bool) {
	v.mu.Lock()
	v.direct = direct
	v.mu.Unlock()
}

// SetClock replaces the clock (for tests).
func (v *View) SetClock(now func() time.Time) { v.mu.Lock(); v.now = now; v.mu.Unlock() }

// Merge takes a report without a known sender (tests). See MergeFrom.
func (v *View) Merge(report string) (changed bool, err error) { return v.MergeFrom("", report) }

// MergeFrom takes the report of the paired neighbor from (a JSON list of entries). Invalid entries and entries about
// itself are dropped; per machine the newer stamp counts. A report is unsigned, so:
//   - About a directly paired machine only its own entry counts, and that always counts (even against a higher stamp
//     someone else brought earlier).
//   - A stamp more than MaxAhead ahead of the own clock does not count (otherwise it would block real reports until
//     it expires).
//   - A neighbor brings at most MaxPerVia machines into the view; if it is full, a directly paired machine evicts the
//     remote one that was renewed least recently.
//
// Returns whether something visible changed (links, seat, new machine).
func (v *View) MergeFrom(from, report string) (changed bool, err error) {
	if report == "" {
		return false, nil
	}
	if len(report) > MaxReport {
		return false, fmt.Errorf("mesh report too large: %d bytes (limit %d)", len(report), MaxReport)
	}
	var es []Entry
	if err := json.Unmarshal([]byte(report), &es); err != nil {
		return false, fmt.Errorf("mesh report unreadable: %w", err)
	}
	if len(es) > MaxEntries {
		es = es[:MaxEntries]
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	limit := now.Add(MaxAhead).UnixMilli()
	for _, e := range es {
		if e.Origin == v.self || e.Check() != nil || e.Stamp > limit {
			continue
		}
		direct := from != "" && v.direct != nil && v.direct(e.Origin)
		self := from != "" && e.Origin == from
		if direct && !self {
			continue // about a directly paired machine only it speaks itself
		}
		old, ok := v.entries[e.Origin]
		if ok && e.Stamp <= old.e.Stamp && !(direct && !old.fromSelf) {
			continue
		}
		if d, dead := v.dead[e.Origin]; dead {
			if e.Stamp <= d.stamp && !direct {
				continue // a copy from before it expired, only passed around in a loop
			}
			delete(v.dead, e.Origin)
		}
		if !ok {
			if !direct && from != "" && v.countVia(from) >= MaxPerVia {
				continue
			}
			if len(v.entries) >= MaxEntries && !(direct && v.evictRemote()) {
				continue
			}
		}
		h := held{e: e, seen: now, via: from, fromSelf: direct}
		if ok && old.via != "" && !direct {
			h.via = old.via
		}
		v.entries[e.Origin] = h
		if !ok || !sameLinks(old.e, e) {
			changed = true
		}
	}
	return changed, nil
}

// countVia counts the remote machines that via brought into the view (v.mu held).
func (v *View) countVia(via string) int {
	c := 0
	for _, h := range v.entries {
		if h.via == via && !h.fromSelf {
			c++
		}
	}
	return c
}

// evictRemote drops the entry of a machine that is not directly paired and was renewed least recently (v.mu held).
// Returns whether one was dropped.
func (v *View) evictRemote() bool {
	victim, at := "", time.Time{}
	for k, h := range v.entries {
		if h.fromSelf || (v.direct != nil && v.direct(k)) {
			continue
		}
		if victim == "" || h.seen.Before(at) {
			victim, at = k, h.seen
		}
	}
	if victim == "" {
		return false
	}
	delete(v.entries, victim)
	return true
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

// Expire drops entries that got no newer stamp for longer than Expiry. Returns whether one was dropped.
func (v *View) Expire() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	gone := false
	for k, h := range v.entries {
		if now.Sub(h.seen) > Expiry {
			delete(v.entries, k)
			if len(v.dead) < 4*MaxEntries {
				v.dead[k] = tomb{stamp: h.e.Stamp, at: now}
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

// Forget drops the entry of name (for example after unpairing).
func (v *View) Forget(name string) { v.mu.Lock(); delete(v.entries, name); v.mu.Unlock() }

// Entries returns the entries of the others, sorted by name.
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

// Report builds the report for a ping: the own entry first, then the ones heard (without the receiver's, it knows
// itself), all together at most MaxReport bytes.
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
