// Eine Kante, ein Nachbar: Ziel eines Besuchs und Freigabe kommen aus demselben Eintrag, auch wenn eine alte peers.json
// zwei Nachbarn an einer Kante hat. Dazu das Abweisen eines Nachbarn am Empfänger (Audit 2026-12-20, S10 und S16).

package node

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/trust"
)

// Zwei Nachbarn links (peers.json einer älteren Version), der Übergang zum zweiten gesperrt: Der Besuch geht zu dem
// Nachbarn, dessen Freigabe geprüft wurde, nie zum gesperrten.
func TestDoubleSideVisitGoesToTheCheckedNeighbour(t *testing.T) {
	b := start(t, "rechner-b", false, nil, nil)
	c := start(t, "rechner-c", false, nil, nil)
	dir := t.TempDir()
	old := []trust.Peer{
		{Name: "rechner-b", Fingerprint: b.id.Fingerprint, Addr: "127.0.0.1", Port: b.port, Side: trust.Left},
		{Name: "rechner-c", Fingerprint: c.id.Fingerprint, Addr: "127.0.0.1", Port: c.port, Side: trust.Left, Edge: config.EdgeLocked},
	}
	data, _ := json.Marshal(old)
	if err := os.WriteFile(filepath.Join(dir, "peers.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := trust.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := startWith(t, "rechner-a", true, nil, nil, store)
	for _, x := range []*testNode{b, c} {
		x.n.store.Add(trust.Peer{Name: "rechner-a", Fingerprint: a.id.Fingerprint, Addr: "127.0.0.1", Port: a.port, Side: trust.Right})
	}
	up(a, b)
	up(a, c)
	a.n.Reload()
	if msg := SideConflict(a.n.store.List()); !strings.Contains(msg, "rechner-c") || !strings.Contains(msg, "nur zu rechner-b") {
		t.Fatalf("SideConflict: %q", msg)
	}
	waitUntil(t, "Kante links offen (zu rechner-b)", func() bool { return a.edgeKind(input.Left) == input.EdgeGrab })
	a.in.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.5})
	waitUntil(t, "Besuch kommt an", func() bool { return receivingFrom(b) != "" || receivingFrom(c) != "" })
	if got := receivingFrom(c); got != "" {
		t.Fatalf("Besuch ging zum gesperrten rechner-c (von %q)", got)
	}
	if got := receivingFrom(b); got != "rechner-a" {
		t.Fatalf("rechner-b empfängt von %q", got)
	}
}

// Weist der Empfänger einen Nachbarn ab, schließt der Nachbar seine Kante hierher, sobald er es im Ping erfährt; nach
// dem Aufheben öffnet er sie wieder.
func TestRefusedNeighbourClosesItsEdge(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left) // bei b steht a rechts
	up(a, b)
	b.n.Reload()
	waitUntil(t, "b öffnet die Kante zu a", func() bool { return b.edgeKind(input.Right) == input.EdgeGrab })
	name, until, err := a.n.RefuseVisits("rechner-b", time.Minute)
	if err != nil || name != "rechner-b" || until.IsZero() {
		t.Fatalf("RefuseVisits: %q %v %v", name, until, err)
	}
	waitUntil(t, "b schließt die Kante zu a", func() bool { return b.edgeKind(input.Right) == input.EdgeOff })
	b.n.PingAll(t.Context()) // auch der regelmäßige Ping von b öffnet sie nicht wieder
	if k := b.edgeKind(input.Right); k != input.EdgeOff {
		t.Fatalf("Kante von b zu a nach Ping %v", k)
	}
	if _, _, err := a.n.RefuseVisits("rechner-b", 0); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "b öffnet die Kante wieder", func() bool { return b.edgeKind(input.Right) == input.EdgeGrab })
	if _, _, err := a.n.RefuseVisits("", time.Minute); err == nil {
		t.Fatal("Abweisen ohne Namen und ohne Besuch angenommen")
	}
}
