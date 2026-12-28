package input

import (
	"math"
	"math/rand"
	"testing"
)

func TestOuterScreen(t *testing.T) {
	s := []Screen{{0, 0, 0, 900}, {0, 0, 1920, 1080}, {1920, 0, 2560, 1440}, {9000, 9000, 0, 0}}
	for side, want := range map[Side]int{Left: 1, Right: 2, Top: 2, Bottom: 2} {
		if got := OuterScreen(side, s); got != want {
			t.Errorf("%s: %d, want %d", side, got, want)
		}
	}
	if OuterScreen(Left, nil) != -1 {
		t.Error("without monitors there is no choice")
	}
}

// Property: Share undoes Point, for every monitor, side and inset.
func TestPropShareUndoesPoint(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	for range 5000 {
		s := Screen{int32(r.Intn(6000)) - 3000, int32(r.Intn(6000)) - 3000, int32(1 + r.Intn(4000)), int32(1 + r.Intn(4000))}
		side, f := Side(r.Intn(4)), r.Float64()
		x, y := s.Point(side, f, r.Float64()/10)
		if got := s.Share(side, x, y); math.Abs(got-f) > 1e-9 {
			t.Fatalf("%v %s: %v, want %v", s, side, got, f)
		}
	}
	s := Screen{0, 0, 100, 100}
	if _, y := s.Point(Left, 1.5, 0); y != 100 {
		t.Errorf("a share beyond the edge gives %v", y)
	}
	if x, _ := s.Point(Top, -1, 0); x != 0 {
		t.Errorf("a share before the edge gives %v", x)
	}
	if s.Share(Left, -80, -5) != 0 || s.Share(Left, 0, 500) != 1 || s.Share(Left, 0, math.NaN()) != 0 || (Screen{}).Share(Top, 1, 1) != 0 {
		t.Error("a share lies between 0 and 1")
	}
}
