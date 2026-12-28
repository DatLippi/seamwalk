package mesh

// Fuzz target for the mesh view: foreign reports from the ping meta "mesh" (MergeFrom) in any order, from directly
// paired and other senders, with time passing in between (Expire). Without -fuzz it runs only with the seed corpus.
// Run it longer:
//
//	go test -run '^$' -fuzz '^FuzzMergeFrom$' -fuzztime 10m ./internal/mesh/

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/trust"
)

var (
	fuzzStart   = time.Unix(1_800_000_000, 0)
	fuzzSenders = []string{"machine-b", "machine-c", "machine-d", "machine-x"} // the first three are directly paired
	fuzzDirect  = map[string]bool{"machine-b": true, "machine-c": true, "machine-d": true}
)

func fuzzReport(es ...Entry) string {
	b, _ := json.Marshal(es)
	return string(b)
}

// FuzzMergeFrom: the view survives every report and keeps its limits: at most MaxEntries machines, never the own one,
// only entries that pass Check, none more than MaxAhead ahead of the clock on receipt, at most MaxPerVia remote
// machines per sender, and about a directly paired machine only what it reported itself. Layout and Report cope with
// every such view.
func FuzzMergeFrom(f *testing.F) {
	ms := fuzzStart.UnixMilli()
	var many []Entry
	for i := 0; i < MaxEntries+4; i++ {
		many = append(many, Entry{Origin: fmt.Sprintf("made-up-%02d", i), Stamp: ms, Links: []Link{{Peer: "machine-b", Side: trust.Left}}})
	}
	square := fuzzReport(
		Entry{Origin: "machine-b", Stamp: ms, Links: []Link{{Peer: "machine-a", Side: trust.Left, Online: true}, {Peer: "machine-c", Side: trust.Bottom}}},
		Entry{Origin: "machine-c", Stamp: ms + 1, Seat: true, Links: []Link{{Peer: "machine-b", Side: trust.Top}, {Peer: "machine-d", Side: trust.Left, There: trust.Top}}},
		Entry{Origin: "machine-e", Stamp: ms + int64(MaxAhead/time.Millisecond), Links: []Link{{Peer: "machine-c", Side: trust.Right, Away: true}}},
	)
	lies := fuzzReport(
		Entry{Origin: "machine-d", Stamp: ms + 5000, Links: []Link{{Peer: "machine-x", Side: trust.Left}}},
		Entry{Origin: "machine-a", Stamp: ms + 5000},
		Entry{Origin: "machine-f", Stamp: ms + int64(2*MaxAhead/time.Millisecond)},
		Entry{Origin: "../evil", Stamp: 1},
		Entry{Origin: "machine-g", Stamp: ms, Links: []Link{{Peer: "machine-h", Side: trust.Left}, {Peer: "machine-i", Side: trust.Left}}},
	)
	f.Add([]byte{0, 1 << 2, 2 << 2, 3 | 5<<2, 0}, square, lies, fuzzReport(many...))
	f.Add([]byte{2, 2 | 1<<2, 2 | 3<<2, 1 | 2<<2, 3 | 63<<2, 0 | 2<<2}, fuzzReport(many[:MaxPerVia+1]...), square, fuzzReport(many...))
	f.Add([]byte{0, 3 | 20<<2, 3 | 20<<2, 0}, square, "{not json", "[null,{},1]")
	f.Fuzz(func(t *testing.T, ops []byte, r0, r1, r2 string) {
		now := fuzzStart
		v := NewView("machine-a")
		v.SetClock(func() time.Time { return now })
		v.SetDirect(func(n string) bool { return fuzzDirect[n] })
		own := map[string]map[string]bool{} // per directly paired machine: what it reported about itself
		reports := []string{r0, r1, r2}
		if len(ops) > 64 {
			ops = ops[:64]
		}
		for _, op := range ops {
			if op&3 == 3 {
				now = now.Add(time.Duration(op>>2) * 10 * time.Second)
				v.Expire()
			} else {
				from := fuzzSenders[int(op>>2)%len(fuzzSenders)]
				rep := reports[op&3]
				var es []Entry
				if json.Unmarshal([]byte(rep), &es) == nil {
					for _, e := range es {
						if e.Origin == from && fuzzDirect[from] {
							if own[from] == nil {
								own[from] = map[string]bool{}
							}
							b, _ := json.Marshal(e)
							own[from][string(b)] = true
						}
					}
				}
				v.MergeFrom(from, rep)
			}
			checkView(t, v, now, own)
		}
		es := v.Entries()
		_ = LayoutHinted("machine-a", es, map[string]Pos{"machine-b": {X: 1}, "machine-x": {X: -40, Y: 7}})
		rep := v.Report(Entry{Origin: "machine-a", Stamp: now.UnixMilli(), Links: []Link{}}, "machine-b")
		if len(rep) > MaxReport {
			t.Fatalf("report with %d bytes", len(rep))
		}
		w := NewView("machine-b")
		w.SetClock(func() time.Time { return now })
		if _, err := w.MergeFrom("machine-a", rep); err != nil {
			t.Fatalf("own report unreadable: %v", err)
		}
	})
}

func checkView(t *testing.T, v *View, now time.Time, own map[string]map[string]bool) {
	t.Helper()
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.entries) > MaxEntries {
		t.Fatalf("view holds %d machines", len(v.entries))
	}
	if len(v.dead) > 4*MaxEntries {
		t.Fatalf("%d tombstones", len(v.dead))
	}
	via := map[string]int{}
	for name, h := range v.entries {
		if name != h.e.Origin || name == v.self {
			t.Fatalf("entry %q under %q", h.e.Origin, name)
		}
		if err := h.e.Check(); err != nil {
			t.Fatalf("unchecked entry: %v", err)
		}
		if h.e.Stamp > h.seen.Add(MaxAhead).UnixMilli() {
			t.Fatalf("%s: stamp %d more than MaxAhead ahead of receipt", name, h.e.Stamp)
		}
		if fuzzDirect[name] {
			b, _ := json.Marshal(h.e)
			if !h.fromSelf || !own[name][string(b)] {
				t.Fatalf("entry of the directly paired %s did not come from it: %s", name, b)
			}
		} else if !h.fromSelf {
			via[h.via]++
		}
	}
	for from, n := range via {
		if n > MaxPerVia {
			t.Fatalf("%s brought %d remote machines (limit %d)", from, n, MaxPerVia)
		}
	}
}
