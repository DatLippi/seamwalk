package wayland

import (
	"os"
	"testing"
	"time"

	"github.com/lippistudio/seamwalk/internal/input"
)

// TestLive läuft nur mit SEAMWALK_LIVE=1 in einer Wayland-Sitzung mit wlroots-Protokollen. Es bewegt den echten Zeiger!
// Ein Backend (A) fängt an der rechten Kante ab, ein zweites (B) im selben Compositor spielt Bewegung und Tasten ein.
func TestLive(t *testing.T) {
	if os.Getenv("SEAMWALK_LIVE") != "1" || !Available() {
		t.Skip("SEAMWALK_LIVE=1 und eine Wayland-Sitzung nötig")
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
	if err := b.Warp(input.Left, 0.5); err != nil { // Zeiger in die Nähe der linken Seite, dann nach rechts
		t.Fatal(err)
	}
	next := func(want input.Kind, within time.Duration) input.Event {
		t.Helper()
		deadline := time.After(within)
		for {
			select {
			case e, ok := <-a.Events():
				if !ok {
					t.Fatal("Ereigniskanal geschlossen")
				}
				if e.Kind == want {
					return e
				}
			case <-deadline:
				t.Fatalf("kein Ereignis der Art %d binnen %v", want, within)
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
		t.Fatalf("Kante %v, erwartet rechts", cr.Side)
	}
	mv := next(input.Move, 2*time.Second)
	if mv.DX != 8 {
		t.Fatalf("Bewegung dx=%v, erwartet 8", mv.DX)
	}
	b.Inject(input.Event{Kind: input.Key, Code: 30, State: 1})
	b.Inject(input.Event{Kind: input.Key, Code: 30, State: 0})
	if k := next(input.Key, 2*time.Second); k.Code != 30 {
		t.Fatalf("Taste %d, erwartet 30", k.Code)
	}
	if err := a.Ungrab(input.Right, cr.Frac); err != nil {
		t.Fatal(err)
	}
}
