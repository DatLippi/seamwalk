package wire

import (
	"bytes"
	"math"
	"testing"

	"github.com/lippistudio/seamwalk/internal/input"
)

func roundtrip(t *testing.T, f Frame) Frame {
	t.Helper()
	var buf bytes.Buffer
	if err := Write(&buf, f); err != nil {
		t.Fatal(err)
	}
	g, err := Read(&buf)
	if err != nil {
		t.Fatalf("lesen: %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("%d Bytes übrig", buf.Len())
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
			t.Fatalf("kein Rahmen für %v", e.Kind)
		}
		if g := roundtrip(t, f); g.Event != e {
			t.Errorf("hin und zurück: %+v → %+v", e, g.Event)
		}
	}
	for _, typ := range []byte{TEnter, TReturn} {
		g := roundtrip(t, Frame{Type: typ, Event: input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.278}})
		if g.Type != typ || g.Event.Side != input.Left || g.Event.Frac != 0.278 {
			t.Errorf("Rahmen %d: %+v", typ, g)
		}
	}
	if g := roundtrip(t, Frame{Type: TPing}); g.Type != TPing {
		t.Error("Ping")
	}
}

func TestReadRejectsBadFrames(t *testing.T) {
	for name, b := range map[string][]byte{
		"leer":             {},
		"Länge 0":          {0, 0},
		"zu lang":          {0, 200, 1},
		"abgeschnitten":    {0, 17, TMove, 1, 2},
		"unbekannte Art":   {0, 1, 99},
		"unbekannte Kante": {0, 10, TEnter, 9, 0, 0, 0, 0, 0, 0, 0, 0},
	} {
		if _, err := Read(bytes.NewReader(b)); err == nil {
			t.Errorf("%s: kein Fehler", name)
		}
	}
	nan, _ := Encode(Frame{Type: TMove, Event: input.Event{DX: math.NaN()}})
	if _, err := Read(bytes.NewReader(nan)); err == nil {
		t.Error("NaN angenommen")
	}
	axis, _ := Encode(Frame{Type: TAxis, Event: input.Event{Value: math.NaN()}})
	if _, err := Read(bytes.NewReader(axis)); err == nil {
		t.Error("NaN als Scrollwert angenommen")
	}
	long := append([]byte{0, 200, TPing}, make([]byte, 199)...) // vollständig, aber über MaxFrame
	if _, err := Read(bytes.NewReader(long)); err == nil {
		t.Error("zu langer Rahmen angenommen")
	}
	inf, _ := Encode(Frame{Type: TEnter, Event: input.Event{Frac: math.Inf(1)}})
	if _, err := Read(bytes.NewReader(inf)); err == nil {
		t.Error("Unendlich angenommen")
	}
}

func TestFracIsClamped(t *testing.T) {
	g := roundtrip(t, Frame{Type: TEnter, Event: input.Event{Side: input.Right, Frac: 7}})
	if g.Event.Frac != 1 {
		t.Errorf("Anteil %v, erwartet 1", g.Event.Frac)
	}
}

// Werte außerhalb dessen, was ein Mausereignis sein kann, werden abgewiesen, bevor sie den Compositor erreichen.
func TestReadRejectsOutOfRangeValues(t *testing.T) {
	for name, f := range map[string]Frame{
		"Achse 9":           {Type: TAxis, Event: input.Event{AxisID: 9, Value: 1}},
		"Scrollwert riesig": {Type: TAxis, Event: input.Event{AxisID: 0, Value: 1e300}},
		"Maustaste Zustand": {Type: TButton, Event: input.Event{Code: 0x110, State: 7}},
		"Taste Zustand":     {Type: TKey, Event: input.Event{Code: 30, State: 3}},
		"Taste Code":        {Type: TKey, Event: input.Event{Code: 0xFFFFFFFF, State: 1}},
		"Bewegung riesig":   {Type: TMove, Event: input.Event{DX: 1e300}},
	} {
		b, err := Encode(f)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := Read(bytes.NewReader(b)); err == nil {
			t.Errorf("%s: angenommen", name)
		}
	}
}
