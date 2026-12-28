package wire

import (
	"bytes"
	"math"
	"testing"

	"github.com/datlippi/seamwalk/internal/input"
)

func roundtrip(t *testing.T, f Frame) Frame {
	t.Helper()
	var buf bytes.Buffer
	if err := Write(&buf, f); err != nil {
		t.Fatal(err)
	}
	g, err := Read(&buf)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("%d bytes left", buf.Len())
	}
	return g
}

func TestRoundtripAllKinds(t *testing.T) {
	for _, e := range []input.Event{
		{Kind: input.Move, DX: -3.5, DY: 8},
		{Kind: input.Key, Code: 30, State: 1},
		{Kind: input.Mods, Mods: [4]uint32{1, 2, 16, 0}},
		{Kind: input.Button, Code: 272, State: 0},
		{Kind: input.Axis, AxisID: 1, Value: -15},
	} {
		f, ok := FromEvent(e)
		if !ok {
			t.Fatalf("no frame for %v", e.Kind)
		}
		if g := roundtrip(t, f); g.Event != e {
			t.Errorf("round trip: %+v → %+v", e, g.Event)
		}
	}
	for _, typ := range []byte{TEnter, TReturn} {
		g := roundtrip(t, Frame{Type: typ, Event: input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.278}})
		if g.Type != typ || g.Event.Side != input.Left || g.Event.Frac != 0.278 {
			t.Errorf("frame %d: %+v", typ, g)
		}
	}
	if g := roundtrip(t, Frame{Type: TPing}); g.Type != TPing {
		t.Error("Ping")
	}
}

func TestReadRejectsBadFrames(t *testing.T) {
	for name, b := range map[string][]byte{
		"empty":        {},
		"length 0":     {0, 0},
		"too long":     {0, 200, 1},
		"cut off":      {0, 17, TMove, 1, 2},
		"unknown kind": {0, 1, 99},
		"unknown edge": {0, 10, TEnter, 9, 0, 0, 0, 0, 0, 0, 0, 0},
	} {
		if _, err := Read(bytes.NewReader(b)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	nan, _ := Encode(Frame{Type: TMove, Event: input.Event{DX: math.NaN()}})
	if _, err := Read(bytes.NewReader(nan)); err == nil {
		t.Error("NaN accepted")
	}
	axis, _ := Encode(Frame{Type: TAxis, Event: input.Event{Value: math.NaN()}})
	if _, err := Read(bytes.NewReader(axis)); err == nil {
		t.Error("NaN accepted as scroll value")
	}
	long := append([]byte{0, 200, TPing}, make([]byte, 199)...) // complete, but above MaxFrame
	if _, err := Read(bytes.NewReader(long)); err == nil {
		t.Error("too long frame accepted")
	}
	inf, _ := Encode(Frame{Type: TEnter, Event: input.Event{Frac: math.Inf(1)}})
	if _, err := Read(bytes.NewReader(inf)); err == nil {
		t.Error("infinity accepted")
	}
}

func TestFracIsClamped(t *testing.T) {
	g := roundtrip(t, Frame{Type: TEnter, Event: input.Event{Side: input.Right, Frac: 7}})
	if g.Event.Frac != 1 {
		t.Errorf("share %v, want 1", g.Event.Frac)
	}
}

// Values outside what a mouse event can be are refused before they reach the compositor.
func TestReadRejectsOutOfRangeValues(t *testing.T) {
	for name, f := range map[string]Frame{
		"axis 9":             {Type: TAxis, Event: input.Event{AxisID: 9, Value: 1}},
		"scroll value huge":  {Type: TAxis, Event: input.Event{AxisID: 0, Value: 1e300}},
		"mouse button state": {Type: TButton, Event: input.Event{Code: 0x110, State: 7}},
		"key state":          {Type: TKey, Event: input.Event{Code: 30, State: 3}},
		"key code":           {Type: TKey, Event: input.Event{Code: 0xFFFFFFFF, State: 1}},
		"motion huge":        {Type: TMove, Event: input.Event{DX: 1e300}},
	} {
		b, err := Encode(f)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := Read(bytes.NewReader(b)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
