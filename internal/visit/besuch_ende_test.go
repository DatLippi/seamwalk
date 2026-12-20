package visit

// Ende eines Besuchs am Empfänger: keine Taste bleibt gedrückt, ein Sender, der nicht liest, hält die Run-Schleife
// nicht auf, und ein abgewiesener Nachbar kommt nicht sofort wieder herein.

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/wire"
)

// gateInject hält das Einspielen des ersten Tastendrucks an, bis release zu ist: So steht der Empfänger genau zwischen
// Prüfung und Einspielen, wenn der Besuch endet.
type gateInject struct {
	*input.Fake
	entered chan struct{}
	release chan struct{}
	first   bool
}

func (g *gateInject) Inject(e input.Event) error {
	if e.Kind == input.Key && e.State == 1 && !g.first {
		g.first = true
		close(g.entered)
		<-g.release
	}
	return g.Fake.Inject(e)
}

// receiverOnly baut einen Empfänger mit „a“ links und „c“ rechts; zu c kommt keine Verbindung zustande.
func receiverOnly(b input.Backend) *Controller {
	return New(Config{
		Backend:   b,
		Neighbors: func() map[input.Side]string { return map[input.Side]string{input.Left: "a", input.Right: "c"} },
		Dial:      func(context.Context, string) (net.Conn, error) { return nil, errors.New("nicht erreichbar") },
	})
}

// drain liest alles weg, was der Empfänger dem Sender schreibt.
func drain(c net.Conn) {
	b := make([]byte, 64)
	for {
		if _, err := c.Read(b); err != nil {
			return
		}
	}
}

func lastKeyState(f *input.Fake, code uint32) int {
	inj, _, _ := f.Snapshot()
	last := -1
	for _, e := range inj {
		if e.Kind == input.Key && e.Code == code {
			last = int(e.State)
		}
	}
	return last
}

// Endet der Besuch, während ein Tastendruck gerade eingespielt wird, lässt das Ende ihn danach los.
func TestNoKeyStuckWhenVisitEndsDuringInject(t *testing.T) {
	f := input.NewFake()
	g := &gateInject{Fake: f, entered: make(chan struct{}), release: make(chan struct{})}
	c := receiverOnly(g)
	c1, c2 := net.Pipe()
	defer c1.Close()
	accepted := make(chan struct{})
	go func() { c.Accept(context.Background(), "a", c2); close(accepted) }()
	go drain(c1)
	wire.Write(c1, wire.Frame{Type: wire.TEnter, Event: input.Event{Side: input.Left, Frac: 0.5}})
	wire.Write(c1, wire.Frame{Type: wire.TKey, Event: input.Event{Kind: input.Key, Code: 30, State: 1}})
	<-g.entered // der Empfänger spielt den Druck gerade ein
	dropped := make(chan struct{})
	go func() { c.Drop("a", "entkoppelt"); close(dropped) }()
	// Wartet das Ende auf das Einspielen, kommt dropped erst nach der Freigabe; sonst sofort. Die Frist entscheidet
	// nichts: Sie lässt nur einen korrekten Empfänger weiterlaufen.
	select {
	case <-dropped:
	case <-time.After(500 * time.Millisecond):
	}
	close(g.release)
	<-dropped
	<-accepted
	if got := lastKeyState(f, 30); got != 0 {
		t.Fatalf("Taste 30 nach Besuchsende: letzter Zustand %d, erwartet 0 (losgelassen)", got)
	}
}

// Ist der Besuch zu Ende (endReceive hat losgelassen), spielt ein Rahmen, der die Prüfung der Leseschleife noch
// passiert hatte, nichts mehr ein.
func TestNoKeyInjectedAfterVisitEnded(t *testing.T) {
	f := input.NewFake()
	c := receiverOnly(f)
	c1, c2 := net.Pipe()
	defer c1.Close()
	r := &receiver{peer: "a", side: input.Left, conn: c2, keys: map[uint32]bool{}, buttons: map[uint32]bool{}}
	c.inject(r, input.Event{Kind: input.Key, Code: 30, State: 1})
	c.endReceive(r, "Verbindung beendet")
	if got := lastKeyState(f, 30); got != 0 {
		t.Fatalf("Taste 30 nach endReceive: %d, erwartet 0", got)
	}
	c.inject(r, input.Event{Kind: input.Key, Code: 31, State: 1}) // kam zwischen Prüfung und Einspielen durch
	if got := lastKeyState(f, 31); got != -1 {
		t.Fatalf("nach dem Besuchsende eingespielt: Taste 31 Zustand %d", got)
	}
}

// Ein Sender, der nicht mehr liest, hält den Rückweg nicht auf: Der Besuch endet sofort, und die Run-Schleife bedient
// weiter Ereignisse des Backends.
func TestReturnDoesNotWaitForSenderThatStopsReading(t *testing.T) {
	f := input.NewFake()
	c := receiverOnly(f)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	c1, c2 := net.Pipe() // ohne Puffer: wie ein voller TCP-Puffer, solange niemand liest
	defer c1.Close()
	go c.Accept(ctx, "a", c2)
	wire.Write(c1, wire.Frame{Type: wire.TEnter, Event: input.Event{Side: input.Left, Frac: 0.5}})
	go func() { // nur Lebenszeichen schreiben, nie lesen
		for wire.Write(c1, wire.Frame{Type: wire.TPing}) == nil {
			time.Sleep(100 * time.Millisecond)
		}
	}()
	waitFor(t, "empfängt von a", func() bool { return c.State().ReceivingFrom == "a" })
	t0 := time.Now()
	f.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.3}) // Zeiger am Rückweg
	waitFor(t, "Besuch nach dem Rückweg beendet", func() bool { return c.State().ReceivingFrom == "" })
	if d := time.Since(t0); d >= writeWait { // die Schreibfrist allein hielte die Schleife so lange auf
		t.Fatalf("Rückweg wartete %v auf die Leitung", d)
	}
	f.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.6}) // danach die Kante zu c
	waitFor(t, "Run-Schleife bedient die Kante zu c", func() bool {
		_, _, u := f.Snapshot()
		for _, e := range u {
			if e.Side == input.Right {
				return true
			}
		}
		return false
	})
}

// Weist der Empfänger einen Nachbarn ab, endet dessen Besuch, und ein neuer Eintritt wird abgewiesen, bis die
// Abweisung aufgehoben ist.
func TestRefusedNeighbourCannotEnterAgain(t *testing.T) {
	r := newRig(t)
	waitFor(t, "A setzt Streifen rechts", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5})
	waitFor(t, "B empfängt", func() bool { return r.cb.State().ReceivingFrom == "a" })
	if !r.cb.Refuse("a", time.Now().Add(time.Minute)) {
		t.Fatal("Refuse meldet keinen beendeten Besuch")
	}
	waitFor(t, "B empfängt nicht mehr", func() bool { return r.cb.State().ReceivingFrom == "" })
	waitFor(t, "A hat die Maus zurück", func() bool { return r.ca.State().SendingTo == "" })
	if r.cb.RefusedUntil("a").IsZero() {
		t.Fatal("RefusedUntil nennt keine Abweisung")
	}
	_, _, before := r.a.Snapshot()
	injected, _, _ := r.b.Snapshot()
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5}) // A versucht es gleich wieder
	waitFor(t, "B weist ab, A gibt den Zeiger frei", func() bool {
		_, _, u := r.a.Snapshot()
		return len(u) > len(before)
	})
	if got := r.cb.State().ReceivingFrom; got != "" {
		t.Fatalf("B empfängt trotz Abweisung von %q", got)
	}
	if after, _, _ := r.b.Snapshot(); len(after) != len(injected) {
		t.Fatalf("B hat trotz Abweisung %d Ereignisse eingespielt", len(after)-len(injected))
	}
	r.cb.Refuse("a", time.Time{}) // aufgehoben
	if !r.cb.RefusedUntil("a").IsZero() {
		t.Fatal("Abweisung nach dem Aufheben noch gemeldet")
	}
	waitFor(t, "A setzt Streifen rechts", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5})
	waitFor(t, "B empfängt wieder", func() bool { return r.cb.State().ReceivingFrom == "a" })
}
