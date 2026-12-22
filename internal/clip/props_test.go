package clip

import (
	"fmt"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/desktop"
)

// Properties of the clipboard across three machines, exhaustive: every sequence of up to 5 copies (content a, b,
// empty or too large, on one of three machines; 12^5 = 248 832 sequences). Every machine has a real clip.Sync.
// A copy triggers Local; what is sent arrives at the others via Remote, is written into the clipboard there, and
// their watcher calls Local again – just like in the service.
//
// Invariants:   received content is never passed on (no echo, no loop); empty and too large content is never
//               sent; messages ≤ 2 per copy.
// Liveness:     after every copy of valid content all machines have exactly that content – except one on which
//               unshared content (empty, too large) has been placed since.
// Postcond.:    a copy is sent exactly when it is valid and differs from the content last shared here (sent or
//               received).
// Assumptions:  delivery and watcher at once; ≥ 5 s pass between two copies by a person.

type clipNode struct {
	sync *Sync
	have string
	// shared: the content last sent or received here.
	shared string
	// own: content that is not shared lies here (empty or too large).
	own bool
}

func TestPropClipNoEcho(t *testing.T) {
	const depth, nodes = 5, 3
	items := map[string]desktop.Item{
		"a":   {Mime: "text/plain", Data: []byte("a")},
		"b":   {Mime: "text/plain", Data: []byte("b")},
		"":    {Mime: "text/plain"},
		"big": {Mime: "text/plain", Data: make([]byte, 33)},
	}
	names := []string{"a", "b", "", "big"}
	now := time.Unix(1_000_000, 0)
	seqs := 0
	idx := make([]int, depth)
	for {
		ns := make([]*clipNode, nodes)
		for i := range ns {
			ns[i] = &clipNode{sync: New(32, func() time.Time { return now })}
		}
		msgs := 0
		var copyAt func(i int, name string, user bool) error
		copyAt = func(i int, name string, user bool) error {
			ns[i].have = name
			ns[i].own = name == "" || name == "big"
			send, _, err := ns[i].sync.Local(items[name])
			valid := name != "" && name != "big"
			if user && send != (valid && name != ns[i].shared) {
				return fmt.Errorf("machine %d: copy %q sent=%v, last shared %q", i, name, send, ns[i].shared)
			}
			if send {
				ns[i].shared = name
			}
			if (name == "big") != (err != nil) {
				return fmt.Errorf("limit: %q gives error %v", name, err)
			}
			if (name == "" || name == "big") && send {
				return fmt.Errorf("%q sent", name)
			}
			if !user && send {
				return fmt.Errorf("machine %d passes on received %q", i, name)
			}
			if !send {
				return nil
			}
			for j := range ns {
				if j == i {
					continue
				}
				msgs++
				apply, err := ns[j].sync.Remote(items[name])
				ns[j].shared = name
				if err != nil || !apply {
					return fmt.Errorf("machine %d does not accept %q: %v", j, name, err)
				}
				if err := copyAt(j, name, false); err != nil { // watcher there
					return err
				}
			}
			return nil
		}
		copies := 0
		for _, x := range idx {
			node, name := x/len(names), names[x%len(names)]
			now = now.Add(5 * time.Second) // assumption: ≥ 5 s pass between two copies by a person
			copies++
			if err := copyAt(node, name, true); err != nil {
				t.Fatalf("sequence %v: %v", idx, err)
			}
			if name != "" && name != "big" {
				for j, n := range ns {
					if !n.own && n.have != name {
						t.Fatalf("sequence %v: after copy %q on machine %d, machine %d has %q", idx, name, node, j, n.have)
					}
				}
			}
			if msgs > 2*copies {
				t.Fatalf("sequence %v: %d messages for %d copies", idx, msgs, copies)
			}
		}
		seqs++
		k := depth - 1
		for k >= 0 && idx[k] == nodes*len(names)-1 {
			idx[k] = 0
			k--
		}
		if k < 0 {
			break
		}
		idx[k]++
	}
	t.Logf("%d sequences, exhaustive", seqs)
}

// A watcher that reports received content late – even after newer content – causes no echo.
func TestPropLateWatcherNoEcho(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	s := New(1<<20, func() time.Time { return now })
	a := desktop.Item{Mime: "text/plain", Data: []byte("a")}
	b := desktop.Item{Mime: "text/plain", Data: []byte("b")}
	s.Remote(a)
	s.Remote(b)
	now = now.Add(time.Second) // the watcher reports after 1 s
	for _, it := range []desktop.Item{a, b} {
		if send, _, _ := s.Local(it); send {
			t.Fatalf("late report of %q sent as a new copy", it.Data)
		}
	}
	now = now.Add(5 * time.Second) // deliberate copy 6 s later
	if send, _, _ := s.Local(a); !send {
		t.Fatal("deliberate new copy of a after the echo window not sent")
	}
}
