package wayland

import (
	"os"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/input"
)

// TestLive runs only with SEAMWALK_LIVE=1 in a Wayland session with wlroots protocols. It moves the real pointer!
// One backend (A) captures at the right edge, a second one (B) in the same compositor injects motion and keys.
func TestLive(t *testing.T) {
	if os.Getenv("SEAMWALK_LIVE") != "1" || !Available() {
		t.Skip("needs SEAMWALK_LIVE=1 and a Wayland session")
	}
	a, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := a.SetEdges(map[input.Side]input.EdgeKind{input.Right: input.EdgeGrab}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if err := b.Warp(input.Left, 0.5); err != nil { // pointer near the left side, then to the right
		t.Fatal(err)
	}
	next := func(want input.Kind, within time.Duration) input.Event {
		t.Helper()
		deadline := time.After(within)
		for {
			select {
			case e, ok := <-a.Events():
				if !ok {
					t.Fatal("event channel closed")
				}
				if e.Kind == want {
					return e
				}
			case <-deadline:
				t.Fatalf("no event of kind %d within %v", want, within)
			}
		}
	}
	go func() {
		for i := 0; i < 600; i++ {
			b.Inject(input.Event{Kind: input.Move, DX: 8})
			time.Sleep(4 * time.Millisecond)
		}
	}()
	cr := next(input.Cross, 5*time.Second)
	if cr.Side != input.Right {
		t.Fatalf("edge %v, want right", cr.Side)
	}
	mv := next(input.Move, 2*time.Second)
	if mv.DX != 8 {
		t.Fatalf("motion dx=%v, want 8", mv.DX)
	}
	b.Inject(input.Event{Kind: input.Key, Code: 30, State: 1})
	b.Inject(input.Event{Kind: input.Key, Code: 30, State: 0})
	if k := next(input.Key, 2*time.Second); k.Code != 30 {
		t.Fatalf("key %d, want 30", k.Code)
	}
	if err := a.Ungrab(input.Right, cr.Frac); err != nil {
		t.Fatal(err)
	}
}
