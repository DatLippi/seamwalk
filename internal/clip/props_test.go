package clip

import (
	"fmt"
	"testing"
	"time"

	"github.com/lippistudio/seamwalk/internal/desktop"
)

// Eigenschaften der Zwischenablage über drei Rechner, erschöpfend: jede Folge von bis zu 5 Kopien (Inhalt a, b,
// leer oder zu groß, auf einem von drei Rechnern; 12^5 = 248 832 Folgen). Jeder Rechner hat ein echtes clip.Sync.
// Eine Kopie löst Local aus; was gesendet wird, kommt bei den anderen per Remote an, wird dort in die
// Zwischenablage geschrieben, und deren Beobachter ruft wieder Local auf – genau wie im Dienst.
//
// Invarianten:  ein empfangener Inhalt wird nie weitergeschickt (kein Echo, keine Schleife); leere und zu große
//               Inhalte werden nie gesendet; Nachrichten ≤ 2 je Kopie.
// Lebendigkeit: nach jeder Kopie eines gültigen Inhalts haben alle Rechner genau diesen Inhalt – außer einem, auf
//               dem seither ein nicht geteilter Inhalt (leer, zu groß) liegt.
// Nachbed.:     eine Kopie wird genau dann gesendet, wenn sie gültig ist und sich vom zuletzt hier geteilten
//               (gesendeten oder empfangenen) Inhalt unterscheidet.
// Annahmen:     Zustellung und Beobachter sofort; zwischen zwei Kopien eines Menschen liegen ≥ 5 s.

type clipNode struct {
	sync *Sync
	have string
	// shared: der zuletzt hier gesendete oder empfangene Inhalt.
	shared string
	// own: hier liegt ein Inhalt, der nicht geteilt wird (leer oder zu groß).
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
				return fmt.Errorf("Rechner %d: Kopie %q gesendet=%v, zuletzt geteilt %q", i, name, send, ns[i].shared)
			}
			if send {
				ns[i].shared = name
			}
			if (name == "big") != (err != nil) {
				return fmt.Errorf("Grenze: %q gibt Fehler %v", name, err)
			}
			if (name == "" || name == "big") && send {
				return fmt.Errorf("%q gesendet", name)
			}
			if !user && send {
				return fmt.Errorf("Rechner %d schickt empfangenes %q weiter", i, name)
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
					return fmt.Errorf("Rechner %d nimmt %q nicht an: %v", j, name, err)
				}
				if err := copyAt(j, name, false); err != nil { // Beobachter dort
					return err
				}
			}
			return nil
		}
		copies := 0
		for _, x := range idx {
			node, name := x/len(names), names[x%len(names)]
			now = now.Add(5 * time.Second) // Annahme: zwischen zwei Kopien eines Menschen liegen ≥ 5 s
			copies++
			if err := copyAt(node, name, true); err != nil {
				t.Fatalf("Folge %v: %v", idx, err)
			}
			if name != "" && name != "big" {
				for j, n := range ns {
					if !n.own && n.have != name {
						t.Fatalf("Folge %v: nach Kopie %q auf Rechner %d hat Rechner %d %q", idx, name, node, j, n.have)
					}
				}
			}
			if msgs > 2*copies {
				t.Fatalf("Folge %v: %d Nachrichten bei %d Kopien", idx, msgs, copies)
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
	t.Logf("%d Folgen erschöpfend", seqs)
}

// Ein Beobachter, der einen empfangenen Inhalt verspätet meldet – auch nach einem neueren –, löst kein Echo aus.
func TestPropLateWatcherNoEcho(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	s := New(1<<20, func() time.Time { return now })
	a := desktop.Item{Mime: "text/plain", Data: []byte("a")}
	b := desktop.Item{Mime: "text/plain", Data: []byte("b")}
	s.Remote(a)
	s.Remote(b)
	now = now.Add(time.Second) // Beobachter meldet nach 1 s
	for _, it := range []desktop.Item{a, b} {
		if send, _, _ := s.Local(it); send {
			t.Fatalf("verspätete Meldung von %q als neue Kopie gesendet", it.Data)
		}
	}
	now = now.Add(5 * time.Second) // bewusste Kopie 6 s später
	if send, _, _ := s.Local(a); !send {
		t.Fatal("bewusste neue Kopie von a nach dem Echo-Fenster nicht gesendet")
	}
}
