package wire

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"

	"github.com/lippistudio/seamwalk/internal/input"
)

// Die Tastaturbelegung (XKB-Text, etwa 60 KB) reist gepackt in Stücken: So tippt die Tastatur drüben genau wie hier,
// auch wenn die Rechner verschiedene Belegungen haben (AltGr, Layout-Wechsel, ctrl:nocaps).
const (
	MaxKeymapPacked = 256 << 10 // gepackt höchstens so groß
	MaxKeymap       = 1 << 20   // entpackt höchstens so groß
)

// KeymapFrames packt eine Belegung und teilt sie in Rahmen: TKeymap-Stücke, zum Schluss TKeymapEnd.
func KeymapFrames(km []byte) ([]Frame, error) {
	if err := checkKeymap(km); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
	zw.Write(km)
	if err := zw.Close(); err != nil {
		return nil, err
	}
	packed := b.Bytes()
	if len(packed) > MaxKeymapPacked {
		return nil, fmt.Errorf("wire: Belegung gepackt %d Bytes, erlaubt %d", len(packed), MaxKeymapPacked)
	}
	var fs []Frame
	for len(packed) > 0 {
		n := min(len(packed), MaxFrame-1)
		fs = append(fs, Frame{Type: TKeymap, Data: packed[:n]})
		packed = packed[n:]
	}
	fs = append(fs, Frame{Type: TKeymapEnd, Event: input.Event{Code: uint32(b.Len())}})
	return fs, nil
}

// KeymapAssembler setzt die Stücke wieder zusammen. Der Nullwert ist bereit.
type KeymapAssembler struct {
	buf bytes.Buffer
}

// Add nimmt einen TKeymap- oder TKeymapEnd-Rahmen. Bei TKeymapEnd liefert es die entpackte, geprüfte Belegung
// (done = true) und ist danach wieder leer.
func (a *KeymapAssembler) Add(f Frame) (km []byte, done bool, err error) {
	switch f.Type {
	case TKeymap:
		if a.buf.Len()+len(f.Data) > MaxKeymapPacked {
			a.buf.Reset()
			return nil, false, errors.New("wire: Belegung zu groß")
		}
		a.buf.Write(f.Data)
		return nil, false, nil
	case TKeymapEnd:
		defer a.buf.Reset()
		if uint32(a.buf.Len()) != f.Event.Code {
			return nil, true, fmt.Errorf("wire: Belegung unvollständig (%d von %d Bytes)", a.buf.Len(), f.Event.Code)
		}
		zr, err := gzip.NewReader(bytes.NewReader(a.buf.Bytes()))
		if err != nil {
			return nil, true, fmt.Errorf("wire: Belegung nicht lesbar: %w", err)
		}
		km, err := io.ReadAll(io.LimitReader(zr, MaxKeymap+1))
		if err != nil {
			return nil, true, fmt.Errorf("wire: Belegung nicht lesbar: %w", err)
		}
		if err := checkKeymap(km); err != nil {
			return nil, true, err
		}
		return km, true, nil
	}
	return nil, false, fmt.Errorf("wire: Art %d ist kein Belegungsrahmen", f.Type)
}

// checkKeymap lässt nur etwas durch, das wie eine XKB-Belegung aussieht: Anfang „xkb_keymap“, kein Nullbyte, nicht zu groß.
func checkKeymap(km []byte) error {
	switch {
	case len(km) == 0 || len(km) > MaxKeymap:
		return fmt.Errorf("wire: Belegung mit %d Bytes", len(km))
	case !bytes.HasPrefix(bytes.TrimLeft(km, " \t\r\n"), []byte("xkb_keymap")):
		return errors.New("wire: das ist keine XKB-Belegung")
	case bytes.IndexByte(km, 0) >= 0:
		return errors.New("wire: Belegung enthält ein Nullbyte")
	}
	return nil
}
