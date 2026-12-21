package wire

// Fuzz-Ziele für alles, was ein Nachbar über den Eingabestrom schickt: Rahmen, Stücke der Tastaturbelegung und die
// Prüfung der Belegung. Ohne -fuzz laufen sie nur mit dem Saat-Korpus (f.Add und testdata/fuzz/). Länger laufen lassen:
//
//	go test -run '^$' -fuzz '^FuzzRead$' -fuzztime 10m ./internal/wire/

import (
	"bytes"
	"compress/gzip"
	"regexp"
	"testing"

	"github.com/datlippi/seamwalk/internal/input"
)

// seedFrames liefert gültige Rahmen jeder Art als Saat.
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
		{Type: TKeymap, Data: []byte("stück")},
		{Type: TKeymapEnd, Event: input.Event{Code: 1234}},
	}
	return fs
}

// FuzzRead: Read übersteht beliebige Bytes, und ein gelesener Rahmen kommt über Encode und Read unverändert zurück.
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
		for i := 0; i < 64 && r.Len() > 0; i++ { // mehrere Rahmen hintereinander wie im Strom
			fr, err := Read(r)
			if err != nil {
				return
			}
			b, err := Encode(fr)
			if err != nil {
				t.Fatalf("gelesener Rahmen %+v lässt sich nicht schreiben: %v", fr, err)
			}
			if len(b) > 2+MaxFrame {
				t.Fatalf("geschriebener Rahmen hat %d Bytes", len(b))
			}
			g, err := Read(bytes.NewReader(b))
			if err != nil {
				t.Fatalf("geschriebener Rahmen %x unlesbar: %v", b, err)
			}
			if g.Type != fr.Type || g.Event != fr.Event || !bytes.Equal(g.Data, fr.Data) {
				t.Fatalf("hin und zurück: %+v → %+v", fr, g)
			}
			if fr.Event.Frac < 0 || fr.Event.Frac > 1 {
				t.Fatalf("Anteil %v außerhalb 0–1", fr.Event.Frac)
			}
		}
	})
}

// FuzzKeymapStream: ein Strom beliebiger Rahmen an den KeymapAssembler. Er übersteht alles, wächst nie über
// MaxKeymapPacked, und was er als fertig liefert, ist eine geprüfte Belegung.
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
	f.Add(enc(rawFrames([]byte("kein xkb"), 5)))
	f.Add(enc([]Frame{{Type: TKeymap, Data: []byte("kein gzip")}, {Type: TKeymapEnd, Event: input.Event{Code: 9}}}))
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
				t.Fatalf("Sammler hält %d Bytes", a.buf.Len())
			}
			if done && a.buf.Len() != 0 {
				t.Fatal("Sammler nach dem Ende nicht leer")
			}
			if err != nil {
				if km != nil {
					t.Fatal("Belegung trotz Fehler")
				}
				continue
			}
			if done {
				if cerr := CheckKeymap(km); cerr != nil {
					t.Fatalf("ungeprüfte Belegung durchgelassen: %v", cerr)
				}
			} else if km != nil {
				t.Fatal("Belegung vor dem Ende")
			}
		}
	})
}

// rawFrames packt km wie ein fremder Sender (ohne CheckKeymap) in Stücke von höchstens chunk Bytes.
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

// FuzzKeymapRoundtrip: beliebiger Text, von einem fremden Sender gepackt und in Stücke geteilt. Der Empfänger liefert
// ihn genau dann unverändert, wenn CheckKeymap ihn annimmt, und sonst einen Fehler.
func FuzzKeymapRoundtrip(f *testing.F) {
	f.Add([]byte("xkb_keymap {\n\txkb_symbols \"x\" { key <AC01> { [ includes ] }; };\n};\n"), uint8(63))
	f.Add([]byte("xkb_keymap { include \"pc+us\" };"), uint8(1))
	f.Add([]byte("  \n xkb_keymap {\x00};"), uint8(17))
	f.Add([]byte("#!/bin/sh\nrm -rf ~\n"), uint8(40))
	f.Fuzz(func(t *testing.T, km []byte, chunk uint8) {
		fs := rawFrames(km, int(chunk))
		if fs[len(fs)-1].Event.Code > MaxKeymapPacked {
			return // so groß packt kein Sender; der Empfänger weist es ab (TestKeymapAssemblerRejectsTampering)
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
				gotErr, ended = err, true // etwa gepackt größer als MaxKeymapPacked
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
			t.Fatal("kein Ende")
		}
		want := CheckKeymap(km)
		switch {
		case want == nil && gotErr != nil:
			t.Fatalf("gültige Belegung abgewiesen: %v", gotErr)
		case want == nil && !bytes.Equal(got, km):
			t.Fatal("Belegung verändert")
		case want != nil && gotErr == nil:
			t.Fatalf("Belegung angenommen, die CheckKeymap abweist (%v)", want)
		}
	})
}

// keywordRE ist die zweite, unabhängige Fassung der Regel aus hasFileKeyword, über Kleinbuchstaben (ASCII) gelegt.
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

// FuzzCheckKeymap: CheckKeymap übersteht alles; was es annimmt, beginnt mit xkb_keymap, hat kein Nullbyte und keines
// der Wörter include, augment, override, replace, alternate als eigenes Wort (in beliebiger Groß- und
// Kleinschreibung). Zusätzlich wird ein solches Wort zwischen zwei Trennzeichen eingesetzt: Das muss immer scheitern.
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
				t.Fatalf("angenommen: %q", km)
			}
			if keywordRE.Match(asciiLower(km)) {
				t.Fatalf("Datei-Wort übersehen: %q", km)
			}
		} else if len(km) > 0 && len(km) <= MaxKeymap && bytes.IndexByte(km, 0) < 0 &&
			bytes.HasPrefix(bytes.TrimLeft(km, " \t\r\n"), []byte("xkb_keymap")) && !keywordRE.Match(asciiLower(km)) {
			t.Fatalf("ohne Grund abgewiesen (%v): %q", err, km)
		}

		// Ein Datei-Wort zwischen zwei Trennzeichen eingesetzt, mit gemischter Schreibweise, scheitert immer.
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
			t.Fatalf("Belegung mit %q angenommen: %q", word, b.Bytes())
		}
	})
}

// isWordByte: Buchstabe, Ziffer oder „_“ (ASCII) – Zeichen, die ein Wort verlängern.
func isWordByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_'
}
