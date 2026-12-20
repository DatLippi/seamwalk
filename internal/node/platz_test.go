// Platz-Rechner: Die Angabe eines Nachbarn („platz“ im Ping) öffnet keine Kante und bringt ihm kein Mikrofon. Als
// Platz-Rechner zählt für das Mikrofon nur, wer diesen Rechner gerade steuert; der Rückweg ist nur während eines
// Besuchs von genau diesem Nachbarn offen (Audit 2026-12-20, S01).

package node

import (
	"context"
	"strings"
	"testing"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/dictation"
	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/trust"
)

// receivingFrom sagt, von wem der Dienst gerade einen Besuch empfängt (wie onVisit es festhält). „Aktiv“ allein
// genügt als Zeichen nicht: Das kann der Sender per Ping melden, bevor der Besuch hier angekommen ist.
func receivingFrom(tn *testNode) string {
	tn.n.mu.Lock()
	defer tn.n.mu.Unlock()
	return tn.n.visPrev.ReceivingFrom
}

// Ein Nachbar, der sich nach dem Koppeln per Ping zum Platz-Rechner erklärt, öffnet damit keinen gesperrten Übergang.
func TestSeatClaimByPingKeepsLockedTransitionShut(t *testing.T) {
	a := start(t, "rechner-a", false, nil, nil)
	b := start(t, "rechner-b", true, nil, nil) // meldet platz=true
	link(a, b, trust.Left)
	a.n.store.Update("rechner-b", func(p *trust.Peer) { p.Seat = false }) // beim Koppeln war er es nicht
	if err := a.n.SetPeerEdge("rechner-b", config.EdgeLocked); err != nil {
		t.Fatal(err)
	}
	up(a, b)
	a.n.Reload()
	if p, _ := a.n.store.Get("rechner-b"); !p.Seat {
		t.Fatal("Voraussetzung: die Platz-Angabe aus dem Ping wird angezeigt")
	}
	if k := a.edgeKind(input.Left); k != input.EdgeOff {
		t.Fatalf("gesperrter Übergang zu rechner-b ist %v", k)
	}
	for _, nb := range a.n.Status().Neighbours {
		if nb.Name == "rechner-b" && nb.Open {
			t.Fatal("Status meldet den gesperrten Übergang als offen")
		}
	}
}

// Mit diktat.mikro = platz holt sich ein Nachbar das Mikrofon nicht schon dadurch, dass er sich Platz-Rechner nennt.
func TestSeatClaimByPingDoesNotTakeMicrophone(t *testing.T) {
	a := start(t, "rechner-a", false, dictation.Fake{}, func(c *config.Config) { c.Dictation.Mic = config.MicSeat })
	b := start(t, "rechner-b", true, nil, nil)
	link(a, b, trust.Left)
	up(a, b)
	a.desk.Speech = "eigene Worte"
	b.desk.Speech = "Text von rechner-b"
	ctx := context.Background()
	if r, err := a.n.ToggleDictation(ctx); err != nil || r.Mic != "rechner-a" {
		t.Fatalf("Aufnahme startet bei %q (%v), erwartet hier", r.Mic, err)
	}
	if _, err := a.n.ToggleDictation(ctx); err != nil {
		t.Fatal(err)
	}
	if b.desk.Recorded != 0 || a.desk.Recorded != 1 {
		t.Fatalf("aufgenommen auf A %d, B %d", a.desk.Recorded, b.desk.Recorded)
	}
	if typed := a.desk.TypedText(); len(typed) != 1 || typed[0] != "eigene Worte" {
		t.Fatalf("getippt %q", typed)
	}
}

// Steuert der Platz-Rechner diesen Rechner gerade (laufender Besuch), nimmt mikro = platz dort auf; ist er zurück,
// wieder hier.
func TestMicOnSeatOnlyWhileSeatControlsThisMachine(t *testing.T) {
	a := start(t, "rechner-a", true, dictation.Fake{}, nil)
	b := start(t, "rechner-b", false, nil, func(c *config.Config) {
		c.Dictation.Server = "rechner-a"
		c.Dictation.Mic = config.MicSeat
	})
	link(a, b, trust.Left) // B steht links von A
	up(a, b)
	a.n.Reload()
	b.n.Reload()
	if got := b.n.micNode(); got != "" {
		t.Fatalf("ohne Besuch Mikrofon bei %q, erwartet hier", got)
	}
	waitUntil(t, "Kante zu B offen", func() bool { return a.edgeKind(input.Left) == input.EdgeGrab })
	a.in.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.5})
	waitUntil(t, "B wird von A gesteuert", func() bool { return receivingFrom(b) == "rechner-a" })
	a.desk.Speech = "am Platz gesprochen"
	ctx := context.Background()
	if r, err := b.n.ToggleDictation(ctx); err != nil || r.Mic != "rechner-a" {
		t.Fatalf("%+v %v", r, err)
	}
	if r, err := b.n.ToggleDictation(ctx); err != nil || r.Text != "am Platz gesprochen" {
		t.Fatalf("%+v %v", r, err)
	}
	b.in.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5}) // zurück zu A
	waitUntil(t, "A hat die Maus zurück", func() bool { return b.n.Status().Active == "rechner-a" })
	waitUntil(t, "Besuch auf B beendet", func() bool { return b.n.micNode() == "" })
}

// Ein Besucher, der sich nicht Platz-Rechner nennt, bekommt mit mikro = platz kein Mikrofon: aufgenommen wird hier.
func TestMicOnSeatIgnoresVisitorWithoutSeatClaim(t *testing.T) {
	a := start(t, "rechner-a", false, nil, nil)
	b := start(t, "rechner-b", false, nil, func(c *config.Config) { c.Dictation.Mic = config.MicSeat })
	link(a, b, trust.Left)
	up(a, b)
	a.n.Reload()
	b.n.Reload()
	waitUntil(t, "Kante zu B offen", func() bool { return a.edgeKind(input.Left) == input.EdgeGrab })
	a.in.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.5})
	waitUntil(t, "B wird von A gesteuert", func() bool { return receivingFrom(b) == "rechner-a" })
	if got := b.n.micNode(); got != "" {
		t.Fatalf("Mikrofon bei %q, obwohl der Besucher kein Platz-Rechner ist", got)
	}
}

// Der Rückweg zum steuernden Nachbarn ist offen, auch wenn der Übergang dorthin gesperrt ist – aber nur, solange der
// Besuch läuft. Danach gilt der gesperrte Übergang, auch zum Platz-Rechner.
func TestLockedReturnPathOpenOnlyDuringVisitFromThatPeer(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	if err := b.n.SetPeerEdge("rechner-a", config.EdgeLocked); err != nil {
		t.Fatal(err)
	}
	up(a, b)
	a.n.Reload()
	b.n.Reload()
	openTo := func(n *testNode, name string) bool {
		for _, nb := range n.n.Status().Neighbours {
			if nb.Name == name {
				return nb.Open
			}
		}
		return false
	}
	if openTo(b, "rechner-a") {
		t.Fatal("ohne Besuch ist der gesperrte Übergang zum Platz-Rechner offen")
	}
	waitUntil(t, "Kante zu B offen", func() bool { return a.edgeKind(input.Left) == input.EdgeGrab })
	a.in.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.5})
	waitUntil(t, "Rückweg offen während des Besuchs", func() bool { return openTo(b, "rechner-a") })
	if k := b.edgeKind(input.Right); k != input.EdgeWatch {
		t.Fatalf("Rückweg-Streifen auf B ist %v", k)
	}
	b.in.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5})
	waitUntil(t, "Übergang nach dem Besuch wieder zu", func() bool { return !openTo(b, "rechner-a") })
	waitUntil(t, "Streifen auf B wieder zu", func() bool { return b.edgeKind(input.Right) == input.EdgeOff })
}

// Platz-Rechner gibt es einen: melden sich zwei (oder dieser Rechner und ein Nachbar), sagt es die Prüfung.
func TestSeatConflictNamesEveryClaimant(t *testing.T) {
	one := []trust.Peer{{Name: "rechner-b", Seat: true}, {Name: "rechner-c"}}
	if msg := SeatConflict("rechner-a", false, one); msg != "" {
		t.Fatalf("ein Platz-Rechner gilt als Widerspruch: %q", msg)
	}
	if msg := SeatConflict("rechner-a", true, []trust.Peer{{Name: "rechner-c"}}); msg != "" {
		t.Fatalf("nur dieser Rechner gilt als Widerspruch: %q", msg)
	}
	two := []trust.Peer{{Name: "rechner-b", Seat: true}, {Name: "rechner-c", Seat: true}}
	if msg := SeatConflict("rechner-a", false, two); !strings.Contains(msg, "rechner-b") || !strings.Contains(msg, "rechner-c") {
		t.Fatalf("zwei Nachbarn mit platz: %q", msg)
	}
	if msg := SeatConflict("rechner-a", true, one); !strings.Contains(msg, "rechner-a") || !strings.Contains(msg, "rechner-b") {
		t.Fatalf("dieser Rechner und ein Nachbar mit platz: %q", msg)
	}
}
