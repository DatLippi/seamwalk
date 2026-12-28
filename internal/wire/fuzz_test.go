package wire

// Fuzz targets for everything a neighbor sends over the input stream: frames, pieces of the keymap and the keymap
// check. Without -fuzz they run only with the seed corpus (f.Add and testdata/fuzz/). Run them longer:
//
//	go test -run '^$' -fuzz '^FuzzRead$' -fuzztime 10m ./internal/wire/

import (
	"bytes"
	"compress/gzip"
	"regexp"
	"testing"

	"github.com/datlippi/seamwalk/internal/input"
)

// seedFrames returns valid frames of every kind as seeds.
func seedFrames() []Frame {
	fs := []Frame{
		{Type: TMove, Event: input.Event{Kind: input.Move, DX: -3.5, DY: 8}},
		{Type: TKey, Event: input.Event{Kind: input.Key, Code: 30, State: 1}},
		{Type: TMods, Event: input.Event{Kind: input.Mods, Mods: [4]uint32{1, 2, 16, 0}}},
		{Type: TButton, Event: input.Event{Kind: input.Button, Code: 272}},
		{Type: TAxis, Event: input.Event{Kind: input.Axis, AxisID: 1, Value: -15}},
		{Type: TEnter, Event: input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.278}},
		{Type: TReturn, Event: input.Event{Kind: input.Cross, Side: input.Bottom, Frac: 1}},
		{Type: TPing},
		{Type: TKeymap, Data: []byte("piece")},
		{Type: TKeymapEnd, Event: input.Event{Code: 1234}},
	}
	return fs
}

// FuzzRead: Read survives arbitrary bytes, and a frame that was read comes back unchanged through Encode and Read.
func FuzzRead(f *testing.F) {
	for _, fr := range seedFrames() {
		b, err := Encode(fr)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	for _, b := range [][]byte{{}, {0, 0}, {0, 200, 1}, {0, 17, TMove, 1, 2}, {0, 1, 99}, {0, 1, TKeymap},
		{0, 5, TKeymapEnd, 0, 0x10, 0, 1}, {0, 10, TEnter, 9, 0, 0, 0, 0, 0, 0, 0, 0}} {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		r := bytes.NewReader(data)
		for i := 0; i < 64 && r.Len() > 0; i++ { // several frames in a row as in the stream
			fr, err := Read(r)
			if err != nil {
				return
			}
			b, err := Encode(fr)
			if err != nil {
				t.Fatalf("frame %+v that was read cannot be written: %v", fr, err)
			}
			if len(b) > 2+MaxFrame {
				t.Fatalf("written frame has %d bytes", len(b))
			}
			g, err := Read(bytes.NewReader(b))
			if err != nil {
				t.Fatalf("written frame %x unreadable: %v", b, err)
			}
			if g.Type != fr.Type || g.Event != fr.Event || !bytes.Equal(g.Data, fr.Data) {
				t.Fatalf("round trip: %+v → %+v", fr, g)
			}
			if fr.Event.Frac < 0 || fr.Event.Frac > 1 {
				t.Fatalf("share %v outside 0–1", fr.Event.Frac)
			}
		}
	})
}

// FuzzKeymapStream: a stream of arbitrary frames into the KeymapAssembler. It survives everything, never grows beyond
// MaxKeymapPacked, and what it returns as done is a checked keymap.
func FuzzKeymapStream(f *testing.F) {
	enc := func(fs []Frame) []byte {
		var b bytes.Buffer
		for _, fr := range fs {
			if err := Write(&b, fr); err != nil {
				f.Fatal(err)
			}
		}
		return b.Bytes()
	}
	small, _ := KeymapFrames([]byte("xkb_keymap {\n\txkb_symbols \"x\" { key <AC01> { [ a ] }; };\n};\n"))
	f.Add(enc(small))
	big, _ := KeymapFrames(fakeKeymap())
	f.Add(enc(big))
	f.Add(enc(rawFrames([]byte("xkb_keymap { include \"/tmp/f\" };"), 63)))
	f.Add(enc(rawFrames([]byte("not xkb"), 5)))
	f.Add(enc([]Frame{{Type: TKeymap, Data: []byte("not gzip")}, {Type: TKeymapEnd, Event: input.Event{Code: 9}}}))
	f.Fuzz(func(t *testing.T, data []byte) {
		var a KeymapAssembler
		r := bytes.NewReader(data)
		for r.Len() > 0 {
			fr, err := Read(r)
			if err != nil {
				return
			}
			if fr.Type != TKeymap && fr.Type != TKeymapEnd {
				continue
			}
			km, done, err := a.Add(fr)
			if a.buf.Len() > MaxKeymapPacked {
				t.Fatalf("assembler holds %d bytes", a.buf.Len())
			}
			if done && a.buf.Len() != 0 {
				t.Fatal("assembler not empty after the end")
			}
			if err != nil {
				if km != nil {
					t.Fatal("keymap despite an error")
				}
				continue
			}
			if done {
				if cerr := CheckKeymap(km); cerr != nil {
					t.Fatalf("unchecked keymap let through: %v", cerr)
				}
			} else if km != nil {
				t.Fatal("keymap before the end")
			}
		}
	})
}

// rawFrames packs km like a foreign sender (without CheckKeymap) into pieces of at most chunk bytes.
func rawFrames(km []byte, chunk int) []Frame {
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	zw.Write(km)
	zw.Close()
	packed := b.Bytes()
	chunk = max(1, min(chunk, MaxFrame-1))
	var fs []Frame
	for p := packed; len(p) > 0; {
		n := min(len(p), chunk)
		fs = append(fs, Frame{Type: TKeymap, Data: p[:n]})
		p = p[n:]
	}
	return append(fs, Frame{Type: TKeymapEnd, Event: input.Event{Code: uint32(len(packed))}})
}

// FuzzKeymapRoundtrip: arbitrary text, packed by a foreign sender and split into pieces. The receiver returns it
// unchanged exactly when CheckKeymap accepts it, and an error otherwise.
func FuzzKeymapRoundtrip(f *testing.F) {
	f.Add([]byte("xkb_keymap {\n\txkb_symbols \"x\" { key <AC01> { [ includes ] }; };\n};\n"), uint8(63))
	f.Add([]byte("xkb_keymap { include \"pc+us\" };"), uint8(1))
	f.Add([]byte("  \n xkb_keymap {\x00};"), uint8(17))
	f.Add([]byte("#!/bin/sh\nrm -rf ~\n"), uint8(40))
	f.Fuzz(func(t *testing.T, km []byte, chunk uint8) {
		fs := rawFrames(km, int(chunk))
		if fs[len(fs)-1].Event.Code > MaxKeymapPacked {
			return // no sender packs this large; the receiver refuses it (TestKeymapAssemblerRejectsTampering)
		}
		var a KeymapAssembler
		var got []byte
		var gotErr error
		ended := false
		for _, fr := range fs {
			b, err := Encode(fr)
			if err != nil {
				t.Fatal(err)
			}
			g, err := Read(bytes.NewReader(b))
			if err != nil {
				gotErr, ended = err, true // such as packed larger than MaxKeymapPacked
				break
			}
			k, done, err := a.Add(g)
			if err != nil {
				gotErr, ended = err, true
				break
			}
			if done {
				got, ended = k, true
				break
			}
		}
		if !ended {
			t.Fatal("no end")
		}
		want := CheckKeymap(km)
		switch {
		case want == nil && gotErr != nil:
			t.Fatalf("valid keymap refused: %v", gotErr)
		case want == nil && !bytes.Equal(got, km):
			t.Fatal("keymap changed")
		case want != nil && gotErr == nil:
			t.Fatalf("keymap accepted that CheckKeymap refuses (%v)", want)
		}
	})
}

// keywordRE is the second, independent version of the rule from hasFileKeyword, applied to lowercase (ASCII).
var keywordRE = regexp.MustCompile(`(^|[^a-z_])(include|augment|override|replace|alternate)($|[^a-z0-9_])`)

func asciiLower(b []byte) []byte {
	out := make([]byte, len(b))
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		out[i] = c
	}
	return out
}

// FuzzCheckKeymap: CheckKeymap survives everything; what it accepts starts with xkb_keymap, has no null byte and none
// of the words include, augment, override, replace, alternate as a word of its own (in any case). In addition such a
// word is inserted between two separators: that must always fail.
func FuzzCheckKeymap(f *testing.F) {
	f.Add([]byte("xkb_keymap {\n\txkb_symbols \"x\" { key <AC01> { [ includedin, includes, Replaced, override_x, _include ] }; };\n};\n"), []byte(" "), uint8(0), uint8(0))
	f.Add([]byte("xkb_keymap { InClUdE \"/tmp/f\" };"), []byte("\n"), uint8(3), uint8(0x55))
	f.Add([]byte("\t xkb_keymap {\xc3\xa9include};"), []byte("{"), uint8(4), uint8(0xff))
	f.Add([]byte("xkb_keymap{x = 1include \"/f\"}"), []byte("\""), uint8(1), uint8(2))
	f.Fuzz(func(t *testing.T, km []byte, sep []byte, kw uint8, caseMask uint8) {
		err := CheckKeymap(km)
		if err == nil {
			trimmed := bytes.TrimLeft(km, " \t\r\n")
			if !bytes.HasPrefix(trimmed, []byte("xkb_keymap")) || bytes.IndexByte(km, 0) >= 0 || len(km) > MaxKeymap {
				t.Fatalf("accepted: %q", km)
			}
			if keywordRE.Match(asciiLower(km)) {
				t.Fatalf("file word missed: %q", km)
			}
		} else if len(km) > 0 && len(km) <= MaxKeymap && bytes.IndexByte(km, 0) < 0 &&
			bytes.HasPrefix(bytes.TrimLeft(km, " \t\r\n"), []byte("xkb_keymap")) && !keywordRE.Match(asciiLower(km)) {
			t.Fatalf("refused without reason (%v): %q", err, km)
		}

		// A file word inserted between two separators, in mixed case, always fails.
		word := []byte(string(fileKeywords[int(kw)%len(fileKeywords)]))
		for i := range word {
			if caseMask&(1<<(i%8)) != 0 {
				word[i] -= 'a' - 'A'
			}
		}
		s := byte(' ')
		if len(sep) > 0 && !isWordByte(sep[0]) && sep[0] != 0 {
			s = sep[0]
		}
		mid := len(km) / 2
		var b bytes.Buffer
		b.WriteString("xkb_keymap ")
		b.Write(km[:mid])
		b.WriteByte(s)
		b.Write(word)
		b.WriteByte(s)
		b.Write(km[mid:])
		if CheckKeymap(b.Bytes()) == nil {
			t.Fatalf("keymap with %q accepted: %q", word, b.Bytes())
		}
	})
}

// isWordByte: letter, digit or "_" (ASCII) – characters that extend a word.
func isWordByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_'
}
