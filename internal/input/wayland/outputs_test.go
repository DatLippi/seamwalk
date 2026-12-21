package wayland

import (
	"math/rand"
	"testing"

	"github.com/datlippi/seamwalk/internal/input"
)

func twoMonitors() []*Output {
	return []*Output{
		{Name: "left", X: 0, Y: 0, W: 1920, H: 1080},
		{Name: "right", X: 1920, Y: 0, W: 2560, H: 1440},
	}
}

func TestOuterOutputPicksOutermostMonitor(t *testing.T) {
	outs := twoMonitors()
	for side, want := range map[input.Side]string{input.Left: "left", input.Right: "right", input.Top: "right", input.Bottom: "right"} {
		if got := OuterOutput(side, outs); got == nil || got.Name != want {
			t.Errorf("%s: %v, want %s", side, got, want)
		}
	}
	if OuterOutput(input.Left, nil) != nil {
		t.Fatal("without monitors there is no choice")
	}
}

// With one monitor the calculation is the earlier one: the same numbers as without a monitor list.
func TestWarpPointSingleMonitorMatchesPlain(t *testing.T) {
	one := []*Output{{X: 0, Y: 0, W: 1920, H: 1080}}
	for _, side := range []input.Side{input.Left, input.Right, input.Top, input.Bottom} {
		for _, f := range []float64{0, 0.25, 0.9, 1} {
			ax, ay := WarpPoint(side, f, one, 150)
			bx, by := WarpPoint(side, f, nil, 150)
			if abs(int(ax)-int(bx)) > 1 || abs(int(ay)-int(by)) > 1 {
				t.Errorf("%s %.2f: %d,%d instead of %d,%d", side, f, ax, ay, bx, by)
			}
		}
	}
}

// With two monitors the entry lands at the edge of the outermost monitor, not in the middle of the layout.
func TestWarpPointUsesOuterMonitor(t *testing.T) {
	outs := twoMonitors()
	x, _ := WarpPoint(input.Left, 0.5, outs, 150)
	if x > 200 { // 1.5 % of 1920 px in a layout of 4480 px = about 64 of 10000
		t.Fatalf("left: x = %d, want near 0", x)
	}
	x, y := WarpPoint(input.Right, 1.0, outs, 150)
	if x < 9700 || y < 9990 {
		t.Fatalf("right: %d,%d, want near the bottom right", x, y)
	}
}

func abs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

// Property: for every arrangement of monitors the entry lies inside the layout, and it lies at the outermost monitor of
// the side (not beyond it, not further inside than the inset allows).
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
				t.Fatalf("%v %v: %d,%d outside", side, outs, px, py)
			}
			lx := float64(x0) + float64(px)/10000*float64(x1-x0)
			ly := float64(y0) + float64(py)/10000*float64(y1-y0)
			o := OuterOutput(side, outs)
			if lx < float64(o.X)-1 || lx > float64(o.X+o.W)+1 || ly < float64(o.Y)-1 || ly > float64(o.Y+o.H)+1 {
				t.Fatalf("%v: point %.0f,%.0f is not in the outermost monitor %+v", side, lx, ly, *o)
			}
		}
	}
}
