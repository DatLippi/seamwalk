package wire

import (
	"bytes"
	"compress/gzip"
	"strings"
	"testing"

	"github.com/datlippi/seamwalk/internal/input"
)

// fakeKeymap sieht aus wie eine XKB-Belegung und ist groß genug für viele Stücke.
func fakeKeymap() []byte {
	var b strings.Builder
	b.WriteString("xkb_keymap {\n")
	for i := 0; i < 3000; i++ {
		b.WriteString("\tkey <AE01> { [ 1, exclam, onesuperior, exclamdown ] };\n")
	}
	b.WriteString("};\n")
	return []byte(b.String())
}

// sendAll schreibt die Rahmen über die Leitung und setzt sie auf der anderen Seite zusammen.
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
	t.Fatal("kein Abschluss")
	return nil, nil
}

func TestKeymapTravelsWhole(t *testing.T) {
	km := fakeKeymap()
	fs, err := KeymapFrames(km)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) < 2 || fs[len(fs)-1].Type != TKeymapEnd {
		t.Fatalf("%d Rahmen, letzter %d", len(fs), fs[len(fs)-1].Type)
	}
	got, err := sendAll(t, fs)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, km) {
		t.Fatalf("Belegung verändert: %d statt %d Bytes", len(got), len(km))
	}
}

func TestKeymapRejectsBadInput(t *testing.T) {
	for name, km := range map[string][]byte{
		"leer":     nil,
		"kein XKB": []byte("#!/bin/sh\nrm -rf ~\n"),
		"Nullbyte": []byte("xkb_keymap {\x00};"),
		"riesig":   append([]byte("xkb_keymap {"), make([]byte, MaxKeymap)...),
	} {
		if _, err := KeymapFrames(km); err == nil {
			t.Errorf("%s: angenommen", name)
		}
	}
}

func TestKeymapAssemblerRejectsTampering(t *testing.T) {
	fs, err := KeymapFrames(fakeKeymap())
	if err != nil {
		t.Fatal(err)
	}
	// Ein Stück fehlt: Länge stimmt nicht.
	short := append(append([]Frame(nil), fs[:1]...), fs[2:]...)
	if _, err := sendAll(t, short); err == nil {
		t.Error("fehlendes Stück angenommen")
	}
	// Inhalt vollständig, aber die angekündigte Länge stimmt nicht: abweisen, nicht raten.
	wrong := append([]Frame(nil), fs...)
	wrong[len(wrong)-1].Event.Code++
	if _, err := sendAll(t, wrong); err == nil {
		t.Error("falsche Längenangabe angenommen")
	}
	// Gepackt gültig, aber entpackt keine XKB-Belegung.
	bad, _ := KeymapFrames([]byte("xkb_keymap {};"))
	var a KeymapAssembler
	a.buf.WriteString("kein gzip")
	if _, _, err := a.Add(Frame{Type: TKeymapEnd, Event: input.Event{Code: 9}}); err == nil {
		t.Error("kein gzip angenommen")
	}
	if _, err := sendAll(t, bad); err != nil {
		t.Errorf("kleine gültige Belegung abgelehnt: %v", err)
	}
	// Zu viele Stücke: Der Sammler hört bei MaxKeymapPacked auf.
	var b KeymapAssembler
	chunk := Frame{Type: TKeymap, Data: make([]byte, MaxFrame-1)}
	var gotErr error
	for i := 0; i < MaxKeymapPacked/(MaxFrame-1)+2 && gotErr == nil; i++ {
		_, _, gotErr = b.Add(chunk)
	}
	if gotErr == nil {
		t.Error("übergroße Belegung angenommen")
	}
}

func TestKeymapFramesOnTheWire(t *testing.T) {
	for name, b := range map[string][]byte{
		"leeres Stück":     {0, 1, TKeymap},
		"Ende ohne Länge":  {0, 1, TKeymapEnd},
		"Ende mit Länge 0": {0, 5, TKeymapEnd, 0, 0, 0, 0},
		"Ende zu groß":     {0, 5, TKeymapEnd, 0, 0x10, 0, 1},
	} {
		if _, err := Read(bytes.NewReader(b)); err == nil {
			t.Errorf("%s: angenommen", name)
		}
	}
	if _, err := Encode(Frame{Type: TKeymap, Data: make([]byte, MaxFrame)}); err == nil {
		t.Error("zu großes Stück geschrieben")
	}
}

// Eine Belegung, die Dateien nachlädt (include, augment, override, replace, alternate mit Zeichenkette), kommt nicht
// durch: libxkbcommon folgt auch absoluten Pfaden, und der Compositor übersetzt in seiner Hauptschleife.
func TestKeymapWithFileReferenceIsRejected(t *testing.T) {
	head := "xkb_keymap {\n\txkb_keycodes { <AC01> = 38; };\n\txkb_symbols {\n"
	for name, body := range map[string]string{
		"include":             `include "pc+us"`,
		"Pfad":                `include "/run/user/1000/f"`,
		"GROSS":               `INCLUDE "/tmp/f"`,
		"gemischt":            `InClUdE "/tmp/f"`,
		"augment":             `augment "/tmp/f"`,
		"override":            `override "/tmp/f"`,
		"replace":             `replace "/tmp/f"`,
		"alternate":           `alternate "/tmp/f"`,
		"ohne Leerzeichen":    `key <AC01> {[a]};include"/tmp/f"`,
		"nach Ziffer":         `x = 1include "/tmp/f"`,
		"am Ende":             `key <AC01> {[a]}; include`,
		"Zeilenumbruch":       "include\n\"%H/f\"",
		"Tabulator davor":     "\tinclude \"/tmp/f\"",
		"in Zeichenkette":     `key <AC01> { [ a ] }; name = "include";`,
		"hinter Kommentar":    "// x\ninclude \"/tmp/f\"",
		"Merge-Modus Taste":   `replace key <AC01> { [ b ] };`,
		"nach Klammer":        `{include "/tmp/f"}`,
		"nach Anführung":      `"x"include "/tmp/f"`,
		"nach Nicht-ASCII":    "\xc3\xa9include \"/tmp/f\"",
		"nach Raute":          "#\ninclude \"/tmp/f\"",
		"am Anfang der Zeile": "include \"/tmp/f\"\n",
		"nach Tastenname":     "key <AC01> { [ includes ] }; include \"/tmp/f\"",
	} {
		km := []byte(head + body + "\n\t};\n};\n")
		if _, err := KeymapFrames(km); err == nil {
			t.Errorf("%s: angenommen", name)
		}
	}
	// Auf der Empfängerseite gilt dieselbe Prüfung: Rahmen von Hand gebaut, an KeymapFrames vorbei.
	if _, err := sendAll(t, handFrames(t, []byte(head+`include "/tmp/f"`+"\n\t};\n};\n"))); err == nil {
		t.Error("Empfänger nimmt eine Belegung mit include an")
	}
}

// Tastennamen, die eines der Wörter nur enthalten, bleiben erlaubt (etwa die Zeichen includedin und includes).
func TestKeymapWithKeywordInsideNameIsAccepted(t *testing.T) {
	km := []byte("xkb_keymap {\n\txkb_symbols \"x\" { key <AC01> { [ includedin, includes, Replaced, override_x, _include ] }; };\n};\n")
	got, err := sendAll(t, mustFrames(t, km))
	if err != nil || !bytes.Equal(got, km) {
		t.Fatalf("Belegung mit Tastennamen abgewiesen: %v", err)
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

// handFrames packt km ohne die Prüfung von KeymapFrames, wie es ein fremder Sender könnte.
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
