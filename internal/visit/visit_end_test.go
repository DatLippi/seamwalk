package visit

// End of a visit on the receiver: no key stays pressed, a sender that does not read does not hold up the Run loop,
// and a refused neighbor does not get straight back in.

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/wire"
)

// gateInject holds the injection of the first key press until release is closed: so the receiver stands exactly
// between the check and the injection when the visit ends.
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

// receiverOnly builds a receiver with "a" on the left and "c" on the right; no connection to c comes about.
func receiverOnly(b input.Backend) *Controller {
	return New(Config{
		Backend:   b,
		Neighbors: func() map[input.Side]string { return map[input.Side]string{input.Left: "a", input.Right: "c"} },
		Dial:      func(context.Context, string) (net.Conn, error) { return nil, errors.New("unreachable") },
	})
}

// drain reads away everything the receiver writes to the sender.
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

// If the visit ends while a key press is being injected, the end releases it afterwards.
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
	<-g.entered // the receiver is injecting the press right now
	dropped := make(chan struct{})
	go func() { c.Drop("a", "unpaired"); close(dropped) }()
	// If the end waits for the injection, dropped comes only after the release; otherwise at once. The deadline decides
	// nothing: it only lets a correct receiver carry on.
	select {
	case <-dropped:
	case <-time.After(500 * time.Millisecond):
	}
	close(g.release)
	<-dropped
	<-accepted
	if got := lastKeyState(f, 30); got != 0 {
		t.Fatalf("key 30 after the visit ended: last state %d, expected 0 (released)", got)
	}
}

// Once the visit is over (endReceive released), a frame that had still passed the read loop's check injects
// nothing.
func TestNoKeyInjectedAfterVisitEnded(t *testing.T) {
	f := input.NewFake()
	c := receiverOnly(f)
	c1, c2 := net.Pipe()
	defer c1.Close()
	r := &receiver{peer: "a", side: input.Left, conn: c2, keys: map[uint32]bool{}, buttons: map[uint32]bool{}}
	c.inject(r, input.Event{Kind: input.Key, Code: 30, State: 1})
	c.endReceive(r, "connection ended")
	if got := lastKeyState(f, 30); got != 0 {
		t.Fatalf("key 30 after endReceive: %d, expected 0", got)
	}
	c.inject(r, input.Event{Kind: input.Key, Code: 31, State: 1}) // got through between the check and the injection
	if got := lastKeyState(f, 31); got != -1 {
		t.Fatalf("injected after the visit ended: key 31 state %d", got)
	}
}

// A sender that stops reading does not hold up the way back: the visit ends at once, and the Run loop keeps serving
// the backend's events.
func TestReturnDoesNotWaitForSenderThatStopsReading(t *testing.T) {
	f := input.NewFake()
	c := receiverOnly(f)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	c1, c2 := net.Pipe() // without a buffer: like a full TCP buffer as long as nobody reads
	defer c1.Close()
	go c.Accept(ctx, "a", c2)
	wire.Write(c1, wire.Frame{Type: wire.TEnter, Event: input.Event{Side: input.Left, Frac: 0.5}})
	go func() { // only write signs of life, never read
		for wire.Write(c1, wire.Frame{Type: wire.TPing}) == nil {
			time.Sleep(100 * time.Millisecond)
		}
	}()
	waitFor(t, "receiving from a", func() bool { return c.State().ReceivingFrom == "a" })
	t0 := time.Now()
	f.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.3}) // pointer at the way back
	waitFor(t, "visit ended after the way back", func() bool { return c.State().ReceivingFrom == "" })
	if d := time.Since(t0); d >= writeWait { // the write deadline alone would hold up the loop this long
		t.Fatalf("the way back waited %v for the line", d)
	}
	f.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.6}) // then the edge toward c
	waitFor(t, "Run loop serves the edge toward c", func() bool {
		_, _, u := f.Snapshot()
		for _, e := range u {
			if e.Side == input.Right {
				return true
			}
		}
		return false
	})
}

// If the receiver refuses a neighbor, its visit ends, and a new entry is refused until the refusal is lifted.
func TestRefusedNeighbourCannotEnterAgain(t *testing.T) {
	r := newRig(t)
	waitFor(t, "A sets the strip on the right", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5})
	waitFor(t, "B receives", func() bool { return r.cb.State().ReceivingFrom == "a" })
	if !r.cb.Refuse("a", time.Now().Add(time.Minute)) {
		t.Fatal("Refuse reports no ended visit")
	}
	waitFor(t, "B no longer receives", func() bool { return r.cb.State().ReceivingFrom == "" })
	waitFor(t, "A has the mouse back", func() bool { return r.ca.State().SendingTo == "" })
	if r.cb.RefusedUntil("a").IsZero() {
		t.Fatal("RefusedUntil names no refusal")
	}
	_, _, before := r.a.Snapshot()
	injected, _, _ := r.b.Snapshot()
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5}) // A tries again at once
	waitFor(t, "B refuses, A releases the pointer", func() bool {
		_, _, u := r.a.Snapshot()
		return len(u) > len(before)
	})
	if got := r.cb.State().ReceivingFrom; got != "" {
		t.Fatalf("B receives from %q despite the refusal", got)
	}
	if after, _, _ := r.b.Snapshot(); len(after) != len(injected) {
		t.Fatalf("B injected %d events despite the refusal", len(after)-len(injected))
	}
	r.cb.Refuse("a", time.Time{}) // lifted
	if !r.cb.RefusedUntil("a").IsZero() {
		t.Fatal("refusal still reported after lifting it")
	}
	waitFor(t, "A sets the strip on the right", func() bool { return edges(r.a)[input.Right] == input.EdgeGrab })
	r.a.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.5})
	waitFor(t, "B receives again", func() bool { return r.cb.State().ReceivingFrom == "a" })
}
