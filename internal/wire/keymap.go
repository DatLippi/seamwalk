package wire

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"

	"github.com/datlippi/seamwalk/internal/input"
)

// Die Tastaturbelegung (XKB-Text, etwa 60 KB) reist gepackt in Stücken: So tippt die Tastatur drüben genau wie hier,
// auch wenn die Rechner verschiedene Belegungen haben (AltGr, Layout-Wechsel, ctrl:nocaps).
const (
	MaxKeymapPacked = 256 << 10 // gepackt höchstens so groß
	MaxKeymap       = 1 << 20   // entpackt höchstens so groß
)

// KeymapFrames packt eine Belegung und teilt sie in Rahmen: TKeymap-Stücke, zum Schluss TKeymapEnd.
func KeymapFrames(km []byte) ([]Frame, error) {
	if err := CheckKeymap(km); err != nil {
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
		if err := CheckKeymap(km); err != nil {
			return nil, true, err
		}
		return km, true, nil
	}
	return nil, false, fmt.Errorf("wire: Art %d ist kein Belegungsrahmen", f.Type)
}

// CheckKeymap lässt nur etwas durch, das wie eine fertig übersetzte XKB-Belegung aussieht: Anfang „xkb_keymap“, kein
// Nullbyte, nicht zu groß und keine Anweisung, die Dateien nachlädt (siehe fileKeywords).
func CheckKeymap(km []byte) error {
	switch {
	case len(km) == 0 || len(km) > MaxKeymap:
		return fmt.Errorf("wire: Belegung mit %d Bytes", len(km))
	case !bytes.HasPrefix(bytes.TrimLeft(km, " \t\r\n"), []byte("xkb_keymap")):
		return errors.New("wire: das ist keine XKB-Belegung")
	case bytes.IndexByte(km, 0) >= 0:
		return errors.New("wire: Belegung enthält ein Nullbyte")
	case hasFileKeyword(km):
		return errors.New("wire: Belegung lädt Dateien nach (include)")
	}
	return nil
}

// fileKeywords leiten in XKB eine Include-Anweisung ein (etwa „include "pc+us"“, „override "/pfad"“): libxkbcommon
// öffnet dann Dateien, auch über absolute Pfade, und der Compositor übersetzt in seiner Hauptschleife. Eine Belegung,
// wie sie ein Compositor ausgibt (xkb_keymap_get_as_string), ist fertig übersetzt und enthält keines dieser Wörter.
// Gesucht wird im ganzen Text, auch in Zeichenketten und Kommentaren, ohne Groß- und Kleinschreibung (wie libxkbcommon).
var fileKeywords = [][]byte{[]byte("include"), []byte("augment"), []byte("override"), []byte("replace"), []byte("alternate")}

// hasFileKeyword sagt, ob eines der fileKeywords als eigenes Wort vorkommt. Davor darf kein Buchstabe und kein „_“
// stehen, dahinter kein Buchstabe, keine Ziffer und kein „_“: So bleiben Tastennamen wie „includes“ erlaubt.
func hasFileKeyword(km []byte) bool {
	low := make([]byte, len(km))
	for i, c := range km {
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		low[i] = c
	}
	for _, kw := range fileKeywords {
		for i := 0; i < len(low); {
			j := bytes.Index(low[i:], kw)
			if j < 0 {
				break
			}
			j += i
			end := j + len(kw)
			before := j == 0 || !(isLetter(low[j-1]) || low[j-1] == '_')
			after := end == len(low) || !(isLetter(low[end]) || isDigit(low[end]) || low[end] == '_')
			if before && after {
				return true
			}
			i = j + 1
		}
	}
	return false
}

func isLetter(c byte) bool { return 'a' <= c && c <= 'z' }
func isDigit(c byte) bool  { return '0' <= c && c <= '9' }
