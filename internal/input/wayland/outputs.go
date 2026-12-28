package wayland

import (
	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/input/wayland/proto/xdgout"

	"github.com/rajveermalviya/go-wayland/wayland/client"
)

// Output is a monitor with its position in the shared layout (logical pixels, that is after scaling).
type Output struct {
	out   *client.Output
	xo    *xdgout.OutputV1
	gname uint32 // name of the global in the registry, for unplugging
	X, Y  int32
	W, H  int32
	Name  string
}

// trackOutputs reads position and size of all monitors through xdg-output and then follows when monitors are plugged
// in or unplugged or their position changes (outputsChanged, under Mu). Without the protocol the list stays empty;
// then the compositor picks the monitor for the strips itself (right only with one monitor). Call before Loop.
func (b *Backend) trackOutputs() {
	s := b.s
	if !s.Has("zxdg_output_manager_v1") {
		return
	}
	mp, err := s.Bind("zxdg_output_manager_v1", 2, func(c *client.Context) client.Proxy { return xdgout.NewOutputManagerV1(c) })
	if err != nil {
		return
	}
	b.xmgr = mp.(*xdgout.OutputManagerV1)
	for _, g := range s.Globals("wl_output") {
		b.addOutput(g.Name, g.Version)
	}
	if err := s.Roundtrip(); err != nil {
		return
	}
	s.OnGlobal = func(name uint32, iface string, version uint32, added bool) {
		if iface != "wl_output" {
			return
		}
		if added {
			b.addOutput(name, version) // the position comes later, then done reports
			return
		}
		for i, o := range b.outs {
			if o.gname == name {
				b.outs = append(b.outs[:i:i], b.outs[i+1:]...)
				o.xo.Destroy()
				o.out.Release()
				b.outputsChanged()
				return
			}
		}
	}
}

// addOutput binds a monitor and reads its position; done (wl_output) reports every change. Mu held or before Loop.
func (b *Backend) addOutput(name, version uint32) {
	p, err := b.s.BindName(name, "wl_output", version, 3, func(c *client.Context) client.Proxy { return client.NewOutput(c) })
	if err != nil {
		return
	}
	o := &Output{out: p.(*client.Output), gname: name}
	xo, err := b.xmgr.GetXdgOutput(o.out)
	if err != nil {
		return
	}
	o.xo = xo
	xo.SetLogicalPositionHandler(func(e xdgout.OutputV1LogicalPositionEvent) { o.X, o.Y = e.X, e.Y })
	xo.SetLogicalSizeHandler(func(e xdgout.OutputV1LogicalSizeEvent) { o.W, o.H = e.Width, e.Height })
	xo.SetNameHandler(func(e xdgout.OutputV1NameEvent) { o.Name = e.Name })
	// Depending on the version, wl_output (xdg-output from v3) or xdg_output (v2, which we bind) reports done: listen
	// to both. The first wl_output.done comes before the position; outputsChanged leaves out monitors without one anyway.
	done := func() {
		if b.started {
			b.outputsChanged()
		}
	}
	o.out.SetDoneHandler(func(client.OutputDoneEvent) { done() })
	xo.SetDoneHandler(func(xdgout.OutputV1DoneEvent) { done() })
	b.outs = append(b.outs, o)
}

// usable leaves out monitors whose position is not known yet.
func usable(outs []*Output) []*Output {
	var r []*Output
	for _, o := range outs {
		if o.W > 0 && o.H > 0 {
			r = append(r, o)
		}
	}
	return r
}

// OuterOutput picks the monitor that is outermost on the side: for left the one with the smallest X, for right the
// one whose right edge lies furthest right, and so on. On a tie the longer edge wins. nil for an empty list.
func OuterOutput(side input.Side, outs []*Output) *Output {
	outs = usable(outs)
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

// bounds is the rectangle enclosing all monitors (that is how the compositor reads absolute pointer motion).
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

// WarpPoint converts "side and share along the edge" into ten-thousandths of the whole layout. With one monitor it is
// exactly the earlier calculation; with several the pointer lands at the edge of the outermost monitor of that side.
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
	x0, y0, x1, y1 := bounds(usable(outs))
	bw, bh := float64(x1-x0), float64(y1-y0)
	in := float64(inset) / 10000
	var px, py float64 // layout pixels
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
