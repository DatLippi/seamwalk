package input

// Screen is a monitor in the shared layout of the desktop (logical pixels, that is after scaling).
type Screen struct{ X, Y, W, H int32 }

// OuterScreen picks the monitor that is outermost on the side: for left the one with the smallest X, for right the
// one whose right edge lies furthest right, and so on. On a tie the longer edge wins. Monitors without a size do not
// count; -1 = there is none.
func OuterScreen(side Side, screens []Screen) int {
	edge := func(s Screen) int64 {
		switch side {
		case Left:
			return -int64(s.X)
		case Right:
			return int64(s.X) + int64(s.W)
		case Top:
			return -int64(s.Y)
		default:
			return int64(s.Y) + int64(s.H)
		}
	}
	best := -1
	for i, s := range screens {
		if s.W <= 0 || s.H <= 0 {
			continue
		}
		if best < 0 || edge(s) > edge(screens[best]) || edge(s) == edge(screens[best]) && s.along(side) > screens[best].along(side) {
			best = i
		}
	}
	return best
}

// along is the length of the edge.
func (s Screen) along(side Side) int32 {
	if side == Left || side == Right {
		return s.H
	}
	return s.W
}

// Point is the place at share frac along the edge, inset (a share of the width or height) inside it.
func (s Screen) Point(side Side, frac, inset float64) (x, y float64) {
	f := min(max(frac, 0), 1)
	x, y = float64(s.X), float64(s.Y)
	w, h := float64(s.W), float64(s.H)
	switch side {
	case Left:
		return x + inset*w, y + f*h
	case Right:
		return x + w - inset*w, y + f*h
	case Top:
		return x + f*w, y + inset*h
	default:
		return x + f*w, y + h - inset*h
	}
}

// Share is the share along the edge at which a point lies, 0 to 1.
func (s Screen) Share(side Side, x, y float64) float64 {
	at, from := x, s.X
	if side == Left || side == Right {
		at, from = y, s.Y
	}
	n := s.along(side)
	if n <= 0 || at != at {
		return 0
	}
	return min(max((at-float64(from))/float64(n), 0), 1)
}
