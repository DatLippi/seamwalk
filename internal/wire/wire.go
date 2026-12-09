// Package wire ist das Rahmenformat für Eingabeereignisse zwischen zwei Rechnern.
//
// Ein Rahmen: 2 Bytes Länge (ohne diese 2), 1 Byte Art, dann die Felder der Art. Zahlen sind big-endian, Kommazahlen
// IEEE-754 (float64). Rahmen sind klein (höchstens 64 Bytes); ein längerer gilt als Fehler und beendet den Strom.
package wire

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/lippistudio/seamwalk/internal/input"
)

// Art eines Rahmens. Die Zahlen sind Teil des Formats und ändern sich nicht.
const (
	TMove   = 1 // dx, dy float64
	TKey    = 2 // code, state uint32
	TMods   = 3 // 4 × uint32
	TButton = 4 // code, state uint32
	TAxis   = 5 // achse uint32, wert float64
	TEnter  = 6 // Kante uint8, Anteil float64: Sender → Empfänger, der Zeiger tritt an dieser Kante des Empfängers ein
	TReturn = 7 // Kante uint8, Anteil float64: Empfänger → Sender, der Zeiger kehrt über die Kante des Senders zurück
	TPing   = 8 // keine Felder: hält den Strom wach und zeigt, dass die Gegenstelle lebt
	// TKeymap ist ein Stück der gepackten Tastaturbelegung des Senders (Bytes bis zum Rahmenende), TKeymapEnd schließt
	// sie ab (Gesamtlänge uint32). Beides kommt direkt nach TEnter und nur, wenn der Empfänger im Ping „belegung=ja“
	// meldet: Ältere Empfänger kennen die Arten nicht und beenden den Strom. Siehe keymap.go.
	TKeymap    = 9
	TKeymapEnd = 10
)

// MaxFrame ist die größte Rahmenlänge.
const MaxFrame = 64

// Grenzen für Werte im Strom: Alles darüber ist kein Mausereignis, sondern ein Fehler.
const (
	maxDelta = 1e5   // Bewegung und Scrollen in Pixeln je Ereignis
	maxCode  = 0x2ff // größter evdev-Code (KEY_MAX)
)

// Frame ist ein gelesener Rahmen. Bei Eingaben steht das Ereignis in Event; bei Enter/Return stehen Side und Frac
// ebenfalls in Event (Kind Cross).
type Frame struct {
	Type  byte
	Event input.Event
	Data  []byte // TKeymap: ein Stück der Belegung; TKeymapEnd: leer, die Länge steht in Event.Code
}

// Write schreibt einen Rahmen.
func Write(w io.Writer, f Frame) error {
	b, err := Encode(f)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// Encode serialisiert einen Rahmen samt Längenfeld.
func Encode(f Frame) ([]byte, error) {
	body := []byte{f.Type}
	u32 := func(v uint32) { body = binary.BigEndian.AppendUint32(body, v) }
	f64 := func(v float64) { body = binary.BigEndian.AppendUint64(body, math.Float64bits(v)) }
	e := f.Event
	switch f.Type {
	case TMove:
		f64(e.DX)
		f64(e.DY)
	case TKey, TButton:
		u32(e.Code)
		u32(e.State)
	case TMods:
		for _, m := range e.Mods {
			u32(m)
		}
	case TAxis:
		u32(e.AxisID)
		f64(e.Value)
	case TEnter, TReturn:
		body = append(body, byte(e.Side))
		f64(e.Frac)
	case TKeymap:
		if len(f.Data) == 0 || len(f.Data) > MaxFrame-1 {
			return nil, fmt.Errorf("wire: Belegungsstück mit %d Bytes", len(f.Data))
		}
		body = append(body, f.Data...)
	case TKeymapEnd:
		u32(e.Code)
	case TPing:
	default:
		return nil, fmt.Errorf("wire: unbekannte Art %d", f.Type)
	}
	out := binary.BigEndian.AppendUint16(nil, uint16(len(body)))
	return append(out, body...), nil
}

// Read liest einen Rahmen.
func Read(r io.Reader) (Frame, error) {
	var lb [2]byte
	if _, err := io.ReadFull(r, lb[:]); err != nil {
		return Frame{}, err
	}
	n := int(binary.BigEndian.Uint16(lb[:]))
	if n < 1 || n > MaxFrame {
		return Frame{}, fmt.Errorf("wire: Rahmenlänge %d", n)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return Frame{}, err
	}
	f := Frame{Type: body[0]}
	p := body[1:]
	short := errors.New("wire: Rahmen zu kurz")
	u32 := func() (uint32, bool) {
		if len(p) < 4 {
			return 0, false
		}
		v := binary.BigEndian.Uint32(p)
		p = p[4:]
		return v, true
	}
	f64 := func() (float64, bool) {
		if len(p) < 8 {
			return 0, false
		}
		v := math.Float64frombits(binary.BigEndian.Uint64(p))
		p = p[8:]
		return v, true
	}
	var ok1, ok2 bool
	switch f.Type {
	case TMove:
		f.Event.Kind = input.Move
		f.Event.DX, ok1 = f64()
		f.Event.DY, ok2 = f64()
		if !ok1 || !ok2 {
			return f, short
		}
		if !finite(f.Event.DX) || !finite(f.Event.DY) {
			return f, errors.New("wire: Bewegung ist keine Zahl")
		}
		if math.Abs(f.Event.DX) > maxDelta || math.Abs(f.Event.DY) > maxDelta {
			return f, errors.New("wire: Bewegung zu groß")
		}
	case TKey, TButton:
		f.Event.Kind = input.Key
		if f.Type == TButton {
			f.Event.Kind = input.Button
		}
		f.Event.Code, ok1 = u32()
		f.Event.State, ok2 = u32()
		if !ok1 || !ok2 {
			return f, short
		}
		if f.Event.State > 1 || f.Event.Code > maxCode {
			return f, errors.New("wire: Taste oder Zustand ungültig")
		}
	case TMods:
		f.Event.Kind = input.Mods
		for i := range f.Event.Mods {
			var ok bool
			if f.Event.Mods[i], ok = u32(); !ok {
				return f, short
			}
		}
	case TAxis:
		f.Event.Kind = input.Axis
		f.Event.AxisID, ok1 = u32()
		f.Event.Value, ok2 = f64()
		if !ok1 || !ok2 {
			return f, short
		}
		if !finite(f.Event.Value) || math.Abs(f.Event.Value) > maxDelta {
			return f, errors.New("wire: Scrollwert ungültig")
		}
		if f.Event.AxisID > 1 {
			return f, errors.New("wire: Scrollachse unbekannt")
		}
	case TEnter, TReturn:
		f.Event.Kind = input.Cross
		if len(p) < 1 {
			return f, short
		}
		if p[0] > byte(input.Bottom) {
			return f, fmt.Errorf("wire: Kante %d unbekannt", p[0])
		}
		f.Event.Side = input.Side(p[0])
		p = p[1:]
		if f.Event.Frac, ok1 = f64(); !ok1 {
			return f, short
		}
		if !finite(f.Event.Frac) {
			return f, errors.New("wire: Anteil ist keine Zahl")
		}
		f.Event.Frac = math.Min(1, math.Max(0, f.Event.Frac))
	case TKeymap:
		if len(p) == 0 {
			return f, short
		}
		f.Data = append([]byte(nil), p...)
	case TKeymapEnd:
		if f.Event.Code, ok1 = u32(); !ok1 {
			return f, short
		}
		if f.Event.Code == 0 || f.Event.Code > MaxKeymapPacked {
			return f, fmt.Errorf("wire: Belegung mit %d Bytes", f.Event.Code)
		}
	case TPing:
	default:
		return f, fmt.Errorf("wire: unbekannte Art %d", f.Type)
	}
	return f, nil
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// FromEvent macht aus einem Eingabeereignis den passenden Rahmen (Move, Key, Mods, Button, Axis).
func FromEvent(e input.Event) (Frame, bool) {
	switch e.Kind {
	case input.Move:
		return Frame{Type: TMove, Event: e}, true
	case input.Key:
		return Frame{Type: TKey, Event: e}, true
	case input.Mods:
		return Frame{Type: TMods, Event: e}, true
	case input.Button:
		return Frame{Type: TButton, Event: e}, true
	case input.Axis:
		return Frame{Type: TAxis, Event: e}, true
	}
	return Frame{}, false
}
