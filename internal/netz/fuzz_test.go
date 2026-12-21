package netz

// Fuzz-Ziel für die Netzsicht: fremde Berichte aus der Ping-Meta „netz“ (MergeFrom) in beliebiger Folge, von direkt
// gekoppelten und anderen Absendern, dazwischen vergeht Zeit (Expire). Ohne -fuzz läuft es nur mit dem Saat-Korpus.
// Länger laufen lassen:
//
//	go test -run '^$' -fuzz '^FuzzMergeFrom$' -fuzztime 10m ./internal/netz/

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/trust"
)

var (
	fuzzStart   = time.Unix(1_800_000_000, 0)
	fuzzSenders = []string{"rechner-b", "rechner-c", "rechner-d", "rechner-x"} // die ersten drei sind direkt gekoppelt
	fuzzDirect  = map[string]bool{"rechner-b": true, "rechner-c": true, "rechner-d": true}
)

func fuzzReport(es ...Entry) string {
	b, _ := json.Marshal(es)
	return string(b)
}

// FuzzMergeFrom: Die Sicht übersteht jeden Bericht und hält ihre Grenzen: höchstens MaxEntries Rechner, nie der eigene,
// nur Einträge, die Check bestehen, keiner mehr als MaxAhead vor der Uhr beim Empfang, je Absender höchstens MaxPerVia
// entfernte Rechner, und über einen direkt gekoppelten Rechner nur, was er selbst gemeldet hat. Layout und Report
// kommen mit jeder solchen Sicht zurecht.
func FuzzMergeFrom(f *testing.F) {
	ms := fuzzStart.UnixMilli()
	var many []Entry
	for i := 0; i < MaxEntries+4; i++ {
		many = append(many, Entry{Origin: fmt.Sprintf("erfunden-%02d", i), Stand: ms, Links: []Link{{Peer: "rechner-b", Side: trust.Left}}})
	}
	square := fuzzReport(
		Entry{Origin: "rechner-b", Stand: ms, Links: []Link{{Peer: "rechner-a", Side: trust.Left, Online: true}, {Peer: "rechner-c", Side: trust.Bottom}}},
		Entry{Origin: "rechner-c", Stand: ms + 1, Seat: true, Links: []Link{{Peer: "rechner-b", Side: trust.Top}, {Peer: "rechner-d", Side: trust.Left, There: trust.Top}}},
		Entry{Origin: "rechner-e", Stand: ms + int64(MaxAhead/time.Millisecond), Links: []Link{{Peer: "rechner-c", Side: trust.Right, Away: true}}},
	)
	lies := fuzzReport(
		Entry{Origin: "rechner-d", Stand: ms + 5000, Links: []Link{{Peer: "rechner-x", Side: trust.Left}}},
		Entry{Origin: "rechner-a", Stand: ms + 5000},
		Entry{Origin: "rechner-f", Stand: ms + int64(2*MaxAhead/time.Millisecond)},
		Entry{Origin: "../böse", Stand: 1},
		Entry{Origin: "rechner-g", Stand: ms, Links: []Link{{Peer: "rechner-h", Side: trust.Left}, {Peer: "rechner-i", Side: trust.Left}}},
	)
	f.Add([]byte{0, 1 << 2, 2 << 2, 3 | 5<<2, 0}, square, lies, fuzzReport(many...))
	f.Add([]byte{2, 2 | 1<<2, 2 | 3<<2, 1 | 2<<2, 3 | 63<<2, 0 | 2<<2}, fuzzReport(many[:MaxPerVia+1]...), square, fuzzReport(many...))
	f.Add([]byte{0, 3 | 20<<2, 3 | 20<<2, 0}, square, "{nicht json", "[null,{},1]")
	f.Fuzz(func(t *testing.T, ops []byte, r0, r1, r2 string) {
		now := fuzzStart
		v := NewView("rechner-a")
		v.SetClock(func() time.Time { return now })
		v.SetDirect(func(n string) bool { return fuzzDirect[n] })
		own := map[string]map[string]bool{} // je direkt gekoppeltem Rechner: was er selbst über sich gemeldet hat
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
		_ = LayoutHinted("rechner-a", es, map[string]Pos{"rechner-b": {X: 1}, "rechner-x": {X: -40, Y: 7}})
		rep := v.Report(Entry{Origin: "rechner-a", Stand: now.UnixMilli(), Links: []Link{}}, "rechner-b")
		if len(rep) > MaxReport {
			t.Fatalf("Bericht mit %d Bytes", len(rep))
		}
		w := NewView("rechner-b")
		w.SetClock(func() time.Time { return now })
		if _, err := w.MergeFrom("rechner-a", rep); err != nil {
			t.Fatalf("eigener Bericht unlesbar: %v", err)
		}
	})
}

func checkView(t *testing.T, v *View, now time.Time, own map[string]map[string]bool) {
	t.Helper()
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.entries) > MaxEntries {
		t.Fatalf("Sicht hält %d Rechner", len(v.entries))
	}
	if len(v.dead) > 4*MaxEntries {
		t.Fatalf("%d Grabsteine", len(v.dead))
	}
	via := map[string]int{}
	for name, h := range v.entries {
		if name != h.e.Origin || name == v.self {
			t.Fatalf("Eintrag %q unter %q", h.e.Origin, name)
		}
		if err := h.e.Check(); err != nil {
			t.Fatalf("ungeprüfter Eintrag: %v", err)
		}
		if h.e.Stand > h.seen.Add(MaxAhead).UnixMilli() {
			t.Fatalf("%s: Stand %d mehr als MaxAhead vor dem Empfang", name, h.e.Stand)
		}
		if fuzzDirect[name] {
			b, _ := json.Marshal(h.e)
			if !h.fromSelf || !own[name][string(b)] {
				t.Fatalf("Eintrag des direkt gekoppelten %s stammt nicht von ihm: %s", name, b)
			}
		} else if !h.fromSelf {
			via[h.via]++
		}
	}
	for from, n := range via {
		if n > MaxPerVia {
			t.Fatalf("%s brachte %d entfernte Rechner (Grenze %d)", from, n, MaxPerVia)
		}
	}
}
