package wayland

import (
	"math/rand"
	"testing"

	"github.com/lippistudio/seamwalk/internal/input"
)

func twoMonitors() []*Output {
	return []*Output{
		{Name: "links", X: 0, Y: 0, W: 1920, H: 1080},
		{Name: "rechts", X: 1920, Y: 0, W: 2560, H: 1440},
	}
}

func TestOuterOutputPicksOutermostMonitor(t *testing.T) {
	outs := twoMonitors()
	for side, want := range map[input.Side]string{input.Left: "links", input.Right: "rechts", input.Top: "rechts", input.Bottom: "rechts"} {
		if got := OuterOutput(side, outs); got == nil || got.Name != want {
			t.Errorf("%s: %v, erwartet %s", side, got, want)
		}
	}
	if OuterOutput(input.Left, nil) != nil {
		t.Fatal("ohne Monitore keine Wahl")
	}
}

// Mit einem Monitor ist die Rechnung die frühere: gleiche Zahlen wie ohne Monitorliste.
func TestWarpPointSingleMonitorMatchesPlain(t *testing.T) {
	one := []*Output{{X: 0, Y: 0, W: 1920, H: 1080}}
	for _, side := range []input.Side{input.Left, input.Right, input.Top, input.Bottom} {
		for _, f := range []float64{0, 0.25, 0.9, 1} {
			ax, ay := WarpPoint(side, f, one, 150)
			bx, by := WarpPoint(side, f, nil, 150)
			if abs(int(ax)-int(bx)) > 1 || abs(int(ay)-int(by)) > 1 {
				t.Errorf("%s %.2f: %d,%d statt %d,%d", side, f, ax, ay, bx, by)
			}
		}
	}
}

// Bei zwei Monitoren landet der Eintritt am Rand des äußersten Monitors, nicht in der Mitte des Layouts.
func TestWarpPointUsesOuterMonitor(t *testing.T) {
	outs := twoMonitors()
	x, _ := WarpPoint(input.Left, 0.5, outs, 150)
	if x > 200 { // 1,5 % von 1920 px im Layout von 4480 px = ca. 64 von 10000
		t.Fatalf("links: x = %d, erwartet nahe 0", x)
	}
	x, y := WarpPoint(input.Right, 1.0, outs, 150)
	if x < 9700 || y < 9990 {
		t.Fatalf("rechts: %d,%d, erwartet nahe rechts unten", x, y)
	}
}

func abs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

// Eigenschaft: Für jede Anordnung von Monitoren liegt der Eintritt im Layout, und er liegt am äußersten Monitor der Seite
// (nicht darüber hinaus, nicht weiter innen als der Abstand zulässt).
func TestPropWarpStaysInOuterMonitor(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for i := 0; i < 5000; i++ {
		var outs []*Output
		x := int32(0)
		for n := 1 + r.Intn(3); n > 0; n-- {
			w, h := int32(800+r.Intn(3000)), int32(600+r.Intn(2000))
			outs = append(outs, &Output{X: x, Y: int32(r.Intn(400)) - 200, W: w, H: h})
			x += w
		}
		x0, y0, x1, y1 := bounds(outs)
		for _, side := range []input.Side{input.Left, input.Right, input.Top, input.Bottom} {
			f := r.Float64()
			px, py := WarpPoint(side, f, outs, 150)
			if px > 10000 || py > 10000 {
				t.Fatalf("%v %v: %d,%d außerhalb", side, outs, px, py)
			}
			lx := float64(x0) + float64(px)/10000*float64(x1-x0)
			ly := float64(y0) + float64(py)/10000*float64(y1-y0)
			o := OuterOutput(side, outs)
			if lx < float64(o.X)-1 || lx > float64(o.X+o.W)+1 || ly < float64(o.Y)-1 || ly > float64(o.Y+o.H)+1 {
				t.Fatalf("%v: Punkt %.0f,%.0f liegt nicht im äußersten Monitor %+v", side, lx, ly, *o)
			}
		}
	}
}
