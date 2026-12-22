package wire

import (
	"bytes"
	"compress/gzip"
	"strings"
	"testing"

	"github.com/datlippi/seamwalk/internal/input"
)

// fakeKeymap looks like an XKB keymap and is large enough for many pieces.
func fakeKeymap() []byte {
	var b strings.Builder
	b.WriteString("xkb_keymap {\n")
	for i := 0; i < 3000; i++ {
		b.WriteString("\tkey <AE01> { [ 1, exclam, onesuperior, exclamdown ] };\n")
	}
	b.WriteString("};\n")
	return []byte(b.String())
}

// sendAll writes the frames over the line and puts them together on the other side.
func sendAll(t *testing.T, fs []Frame) ([]byte, error) {
	t.Helper()
	var buf bytes.Buffer
	for _, f := range fs {
		if err := Write(&buf, f); err != nil {
			t.Fatal(err)
		}
	}
	var a KeymapAssembler
	for buf.Len() > 0 {
		f, err := Read(&buf)
		if err != nil {
			return nil, err
		}
		km, done, err := a.Add(f)
		if done {
			return km, err
		}
	}
	t.Fatal("no end")
	return nil, nil
}

func TestKeymapTravelsWhole(t *testing.T) {
	km := fakeKeymap()
	fs, err := KeymapFrames(km)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) < 2 || fs[len(fs)-1].Type != TKeymapEnd {
		t.Fatalf("%d frames, last %d", len(fs), fs[len(fs)-1].Type)
	}
	got, err := sendAll(t, fs)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, km) {
		t.Fatalf("keymap changed: %d instead of %d bytes", len(got), len(km))
	}
}

func TestKeymapRejectsBadInput(t *testing.T) {
	for name, km := range map[string][]byte{
		"empty":     nil,
		"not XKB":   []byte("#!/bin/sh\nrm -rf ~\n"),
		"null byte": []byte("xkb_keymap {\x00};"),
		"huge":      append([]byte("xkb_keymap {"), make([]byte, MaxKeymap)...),
	} {
		if _, err := KeymapFrames(km); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestKeymapAssemblerRejectsTampering(t *testing.T) {
	fs, err := KeymapFrames(fakeKeymap())
	if err != nil {
		t.Fatal(err)
	}
	// A piece is missing: the length does not match.
	short := append(append([]Frame(nil), fs[:1]...), fs[2:]...)
	if _, err := sendAll(t, short); err == nil {
		t.Error("missing piece accepted")
	}
	// Content complete, but the announced length does not match: refuse, do not guess.
	wrong := append([]Frame(nil), fs...)
	wrong[len(wrong)-1].Event.Code++
	if _, err := sendAll(t, wrong); err == nil {
		t.Error("wrong length accepted")
	}
	// Valid when packed, but no XKB keymap when unpacked.
	bad, _ := KeymapFrames([]byte("xkb_keymap {};"))
	var a KeymapAssembler
	a.buf.WriteString("not gzip")
	if _, _, err := a.Add(Frame{Type: TKeymapEnd, Event: input.Event{Code: 9}}); err == nil {
		t.Error("not gzip accepted")
	}
	if _, err := sendAll(t, bad); err != nil {
		t.Errorf("small valid keymap refused: %v", err)
	}
	// Too many pieces: the assembler stops at MaxKeymapPacked.
	var b KeymapAssembler
	chunk := Frame{Type: TKeymap, Data: make([]byte, MaxFrame-1)}
	var gotErr error
	for i := 0; i < MaxKeymapPacked/(MaxFrame-1)+2 && gotErr == nil; i++ {
		_, _, gotErr = b.Add(chunk)
	}
	if gotErr == nil {
		t.Error("oversized keymap accepted")
	}
}

func TestKeymapFramesOnTheWire(t *testing.T) {
	for name, b := range map[string][]byte{
		"empty piece":        {0, 1, TKeymap},
		"end without length": {0, 1, TKeymapEnd},
		"end with length 0":  {0, 5, TKeymapEnd, 0, 0, 0, 0},
		"end too large":      {0, 5, TKeymapEnd, 0, 0x10, 0, 1},
	} {
		if _, err := Read(bytes.NewReader(b)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := Encode(Frame{Type: TKeymap, Data: make([]byte, MaxFrame)}); err == nil {
		t.Error("too large piece written")
	}
}

// A keymap that loads further files (include, augment, override, replace, alternate with a string) does not get
// through: libxkbcommon follows absolute paths too, and the compositor compiles in its main loop.
func TestKeymapWithFileReferenceIsRejected(t *testing.T) {
	head := "xkb_keymap {\n\txkb_keycodes { <AC01> = 38; };\n\txkb_symbols {\n"
	for name, body := range map[string]string{
		"include":          `include "pc+us"`,
		"path":             `include "/run/user/1000/f"`,
		"UPPER":            `INCLUDE "/tmp/f"`,
		"mixed":            `InClUdE "/tmp/f"`,
		"augment":          `augment "/tmp/f"`,
		"override":         `override "/tmp/f"`,
		"replace":          `replace "/tmp/f"`,
		"alternate":        `alternate "/tmp/f"`,
		"without space":    `key <AC01> {[a]};include"/tmp/f"`,
		"after digit":      `x = 1include "/tmp/f"`,
		"at the end":       `key <AC01> {[a]}; include`,
		"line break":       "include\n\"%H/f\"",
		"tab before":       "\tinclude \"/tmp/f\"",
		"in string":        `key <AC01> { [ a ] }; name = "include";`,
		"after comment":    "// x\ninclude \"/tmp/f\"",
		"merge mode key":   `replace key <AC01> { [ b ] };`,
		"after brace":      `{include "/tmp/f"}`,
		"after quote":      `"x"include "/tmp/f"`,
		"after non-ASCII":  "\xc3\xa9include \"/tmp/f\"",
		"after hash":       "#\ninclude \"/tmp/f\"",
		"at start of line": "include \"/tmp/f\"\n",
		"after key name":   "key <AC01> { [ includes ] }; include \"/tmp/f\"",
	} {
		km := []byte(head + body + "\n\t};\n};\n")
		if _, err := KeymapFrames(km); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// The same check applies on the receiving side: frames built by hand, bypassing KeymapFrames.
	if _, err := sendAll(t, handFrames(t, []byte(head+`include "/tmp/f"`+"\n\t};\n};\n"))); err == nil {
		t.Error("receiver accepts a keymap with include")
	}
}

// Key names that merely contain one of the words stay allowed (such as the symbols includedin and includes).
func TestKeymapWithKeywordInsideNameIsAccepted(t *testing.T) {
	km := []byte("xkb_keymap {\n\txkb_symbols \"x\" { key <AC01> { [ includedin, includes, Replaced, override_x, _include ] }; };\n};\n")
	got, err := sendAll(t, mustFrames(t, km))
	if err != nil || !bytes.Equal(got, km) {
		t.Fatalf("keymap with key names refused: %v", err)
	}
}

func mustFrames(t *testing.T, km []byte) []Frame {
	t.Helper()
	fs, err := KeymapFrames(km)
	if err != nil {
		t.Fatal(err)
	}
	return fs
}

// handFrames packs km without the check of KeymapFrames, as a foreign sender could.
func handFrames(t *testing.T, km []byte) []Frame {
	t.Helper()
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	zw.Write(km)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	packed := b.Bytes()
	var fs []Frame
	for len(packed) > 0 {
		n := min(len(packed), MaxFrame-1)
		fs = append(fs, Frame{Type: TKeymap, Data: packed[:n]})
		packed = packed[n:]
	}
	return append(fs, Frame{Type: TKeymapEnd, Event: input.Event{Code: uint32(b.Len())}})
}
