// Package wire is the frame format for input events between two machines.
//
// A frame: 2 bytes length (not counting these 2), 1 byte kind, then the fields of the kind. Integers are big-endian,
// fractional numbers IEEE-754 (float64). Frames are small (at most 64 bytes); a longer one is an error and ends the
// stream.
package wire

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/datlippi/seamwalk/internal/input"
)

// Kind of a frame. The numbers are part of the format and do not change.
const (
	TMove   = 1 // dx, dy float64
	TKey    = 2 // code, state uint32
	TMods   = 3 // 4 × uint32
	TButton = 4 // code, state uint32
	TAxis   = 5 // axis uint32, value float64
	TEnter  = 6 // edge uint8, share float64: sender → receiver, the pointer enters at this edge of the receiver
	TReturn = 7 // edge uint8, share float64: receiver → sender, the pointer returns over the sender's edge
	TPing   = 8 // no fields: keeps the stream awake and shows that the other end is alive
	// TKeymap is a piece of the sender's packed keymap (bytes up to the end of the frame), TKeymapEnd ends it (total
	// length uint32). Both come right after TEnter and only when the receiver reports "keymap=yes" in its ping: older
	// receivers do not know the kinds and end the stream. See keymap.go.
	TKeymap    = 9
	TKeymapEnd = 10
)

// MaxFrame is the largest frame length.
const MaxFrame = 64

// Limits for values in the stream: anything above them is no mouse event but an error.
const (
	maxDelta = 1e5   // motion and scrolling in pixels per event
	maxCode  = 0x2ff // largest evdev code (KEY_MAX)
)

// Frame is a frame that was read. For input the event is in Event; for Enter/Return, Side and Frac are in Event too
// (Kind Cross).
type Frame struct {
	Type  byte
	Event input.Event
	Data  []byte // TKeymap: a piece of the keymap; TKeymapEnd: empty, the length is in Event.Code
}

// Write writes a frame.
func Write(w io.Writer, f Frame) error {
	b, err := Encode(f)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// Encode serializes a frame together with its length field.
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
			return nil, fmt.Errorf("wire: keymap piece with %d bytes", len(f.Data))
		}
		body = append(body, f.Data...)
	case TKeymapEnd:
		u32(e.Code)
	case TPing:
	default:
		return nil, fmt.Errorf("wire: unknown kind %d", f.Type)
	}
	out := binary.BigEndian.AppendUint16(nil, uint16(len(body)))
	return append(out, body...), nil
}

// Read reads a frame.
func Read(r io.Reader) (Frame, error) {
	var lb [2]byte
	if _, err := io.ReadFull(r, lb[:]); err != nil {
		return Frame{}, err
	}
	n := int(binary.BigEndian.Uint16(lb[:]))
	if n < 1 || n > MaxFrame {
		return Frame{}, fmt.Errorf("wire: frame length %d", n)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return Frame{}, err
	}
	f := Frame{Type: body[0]}
	p := body[1:]
	short := errors.New("wire: frame too short")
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
			return f, errors.New("wire: motion is not a number")
		}
		if math.Abs(f.Event.DX) > maxDelta || math.Abs(f.Event.DY) > maxDelta {
			return f, errors.New("wire: motion too large")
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
			return f, errors.New("wire: key or state invalid")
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
			return f, errors.New("wire: scroll value invalid")
		}
		if f.Event.AxisID > 1 {
			return f, errors.New("wire: scroll axis unknown")
		}
	case TEnter, TReturn:
		f.Event.Kind = input.Cross
		if len(p) < 1 {
			return f, short
		}
		if p[0] > byte(input.Bottom) {
			return f, fmt.Errorf("wire: edge %d unknown", p[0])
		}
		f.Event.Side = input.Side(p[0])
		p = p[1:]
		if f.Event.Frac, ok1 = f64(); !ok1 {
			return f, short
		}
		if !finite(f.Event.Frac) {
			return f, errors.New("wire: share is not a number")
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
			return f, fmt.Errorf("wire: keymap with %d bytes", f.Event.Code)
		}
	case TPing:
	default:
		return f, fmt.Errorf("wire: unknown kind %d", f.Type)
	}
	return f, nil
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// FromEvent turns an input event into the matching frame (Move, Key, Mods, Button, Axis).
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
