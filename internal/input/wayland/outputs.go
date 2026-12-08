package wayland

import (
	"github.com/lippistudio/seamwalk/internal/input"
	"github.com/lippistudio/seamwalk/internal/input/wayland/proto/xdgout"
	"github.com/lippistudio/seamwalk/internal/input/wayland/wl"

	"github.com/rajveermalviya/go-wayland/wayland/client"
)

// Output ist ein Monitor mit seiner Lage im gemeinsamen Layout (logische Pixel, also nach Skalierung).
type Output struct {
	out  *client.Output
	X, Y int32
	W, H int32
	Name string
}

// discoverOutputs liest Lage und Größe aller Monitore über xdg-output. Fehlt das Protokoll oder liefert es nichts,
// bleibt die Liste leer; dann sucht der Compositor den Monitor für die Streifen selbst aus (nur mit einem Monitor
// richtig).
func discoverOutputs(s *wl.Session) []*Output {
	if !s.Has("zxdg_output_manager_v1") || !s.Has("wl_output") {
		return nil
	}
	mp, err := s.Bind("zxdg_output_manager_v1", 2, func(c *client.Context) client.Proxy { return xdgout.NewOutputManagerV1(c) })
	if err != nil {
		return nil
	}
	mgr := mp.(*xdgout.OutputManagerV1)
	ps, err := s.BindAll("wl_output", 3, func(c *client.Context) client.Proxy { return client.NewOutput(c) })
	if err != nil {
		return nil
	}
	var outs []*Output
	for _, p := range ps {
		o := &Output{out: p.(*client.Output)}
		xo, err := mgr.GetXdgOutput(o.out)
		if err != nil {
			return nil
		}
		xo.SetLogicalPositionHandler(func(e xdgout.OutputV1LogicalPositionEvent) { o.X, o.Y = e.X, e.Y })
		xo.SetLogicalSizeHandler(func(e xdgout.OutputV1LogicalSizeEvent) { o.W, o.H = e.Width, e.Height })
		xo.SetNameHandler(func(e xdgout.OutputV1NameEvent) { o.Name = e.Name })
		outs = append(outs, o)
	}
	if err := s.Roundtrip(); err != nil {
		return nil
	}
	var ok []*Output
	for _, o := range outs {
		if o.W > 0 && o.H > 0 {
			ok = append(ok, o)
		}
	}
	return ok
}

// OuterOutput wählt den Monitor, der an der Seite ganz außen liegt: bei links den mit dem kleinsten X, bei rechts den,
// dessen rechter Rand am weitesten rechts liegt, und so weiter. Bei Gleichstand gewinnt der längere Rand. nil bei
// leerer Liste.
func OuterOutput(side input.Side, outs []*Output) *Output {
	var best *Output
	edge := func(o *Output) int32 {
		switch side {
		case input.Left:
			return -o.X
		case input.Right:
			return o.X + o.W
		case input.Top:
			return -o.Y
		default:
			return o.Y + o.H
		}
	}
	length := func(o *Output) int32 {
		if side == input.Left || side == input.Right {
			return o.H
		}
		return o.W
	}
	for _, o := range outs {
		if best == nil || edge(o) > edge(best) || (edge(o) == edge(best) && length(o) > length(best)) {
			best = o
		}
	}
	return best
}

// bounds ist das umschließende Rechteck aller Monitore (so deutet der Compositor die absolute Zeigerbewegung).
func bounds(outs []*Output) (x0, y0, x1, y1 int32) {
	for i, o := range outs {
		if i == 0 || o.X < x0 {
			x0 = o.X
		}
		if i == 0 || o.Y < y0 {
			y0 = o.Y
		}
		if i == 0 || o.X+o.W > x1 {
			x1 = o.X + o.W
		}
		if i == 0 || o.Y+o.H > y1 {
			y1 = o.Y + o.H
		}
	}
	return
}

// WarpPoint rechnet „Seite und Anteil entlang der Kante“ in Zehntausendstel des gesamten Layouts um. Mit einem
// Monitor ist es genau die frühere Rechnung; bei mehreren landet der Zeiger am Rand des äußersten Monitors dieser Seite.
func WarpPoint(side input.Side, frac float64, outs []*Output, inset uint32) (x, y uint32) {
	f := clamp01(frac)
	o := OuterOutput(side, outs)
	if o == nil {
		switch side {
		case input.Left:
			return inset, uint32(f * 10000)
		case input.Right:
			return 10000 - inset, uint32(f * 10000)
		case input.Top:
			return uint32(f * 10000), inset
		default:
			return uint32(f * 10000), 10000 - inset
		}
	}
	x0, y0, x1, y1 := bounds(outs)
	bw, bh := float64(x1-x0), float64(y1-y0)
	in := float64(inset) / 10000
	var px, py float64 // Layout-Pixel
	switch side {
	case input.Left:
		px, py = float64(o.X)+in*float64(o.W), float64(o.Y)+f*float64(o.H)
	case input.Right:
		px, py = float64(o.X+o.W)-in*float64(o.W), float64(o.Y)+f*float64(o.H)
	case input.Top:
		px, py = float64(o.X)+f*float64(o.W), float64(o.Y)+in*float64(o.H)
	default:
		px, py = float64(o.X)+f*float64(o.W), float64(o.Y+o.H)-in*float64(o.H)
	}
	return uint32((px-float64(x0))/bw*10000 + 0.5), uint32((py-float64(y0))/bh*10000 + 0.5)
}
