package wire

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"

	"github.com/datlippi/seamwalk/internal/input"
)

// The keymap (XKB text, about 60 KB) travels packed in pieces: so the keyboard types over there exactly as it does here,
// even when the machines have different keymaps (AltGr, layout switching, ctrl:nocaps).
const (
	MaxKeymapPacked = 256 << 10 // at most this large packed
	MaxKeymap       = 1 << 20   // at most this large unpacked
)

// KeymapFrames packs a keymap and splits it into frames: TKeymap pieces, TKeymapEnd at the end.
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
		return nil, fmt.Errorf("wire: keymap packed %d bytes, allowed %d", len(packed), MaxKeymapPacked)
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

// KeymapAssembler puts the pieces back together. The zero value is ready.
type KeymapAssembler struct {
	buf bytes.Buffer
}

// Add takes a TKeymap or TKeymapEnd frame. On TKeymapEnd it returns the unpacked, checked keymap (done = true) and is
// empty again afterwards.
func (a *KeymapAssembler) Add(f Frame) (km []byte, done bool, err error) {
	switch f.Type {
	case TKeymap:
		if a.buf.Len()+len(f.Data) > MaxKeymapPacked {
			a.buf.Reset()
			return nil, false, errors.New("wire: keymap too large")
		}
		a.buf.Write(f.Data)
		return nil, false, nil
	case TKeymapEnd:
		defer a.buf.Reset()
		if uint32(a.buf.Len()) != f.Event.Code {
			return nil, true, fmt.Errorf("wire: keymap incomplete (%d of %d bytes)", a.buf.Len(), f.Event.Code)
		}
		zr, err := gzip.NewReader(bytes.NewReader(a.buf.Bytes()))
		if err != nil {
			return nil, true, fmt.Errorf("wire: keymap unreadable: %w", err)
		}
		km, err := io.ReadAll(io.LimitReader(zr, MaxKeymap+1))
		if err != nil {
			return nil, true, fmt.Errorf("wire: keymap unreadable: %w", err)
		}
		if err := CheckKeymap(km); err != nil {
			return nil, true, err
		}
		return km, true, nil
	}
	return nil, false, fmt.Errorf("wire: kind %d is not a keymap frame", f.Type)
}

// CheckKeymap lets through only what looks like a fully compiled XKB keymap: starts with "xkb_keymap", no null byte,
// not too large and no statement that loads further files (see fileKeywords).
func CheckKeymap(km []byte) error {
	switch {
	case len(km) == 0 || len(km) > MaxKeymap:
		return fmt.Errorf("wire: keymap with %d bytes", len(km))
	case !bytes.HasPrefix(bytes.TrimLeft(km, " \t\r\n"), []byte("xkb_keymap")):
		return errors.New("wire: this is not an XKB keymap")
	case bytes.IndexByte(km, 0) >= 0:
		return errors.New("wire: keymap contains a null byte")
	case hasFileKeyword(km):
		return errors.New("wire: keymap loads further files (include)")
	}
	return nil
}

// fileKeywords start an include statement in XKB (such as `include "pc+us"`, `override "/path"`): libxkbcommon then
// opens files, also via absolute paths, and the compositor compiles in its main loop. A keymap as a compositor prints
// it (xkb_keymap_get_as_string) is fully compiled and contains none of these words. The search covers the whole text,
// strings and comments included, ignoring case (like libxkbcommon).
var fileKeywords = [][]byte{[]byte("include"), []byte("augment"), []byte("override"), []byte("replace"), []byte("alternate")}

// hasFileKeyword says whether one of the fileKeywords occurs as a word of its own. No letter and no "_" may come
// before it, no letter, digit or "_" after it: so key names like "includes" stay allowed.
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
