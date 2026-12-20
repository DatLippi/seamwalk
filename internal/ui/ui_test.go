package ui

import (
	"strings"
	"testing"
)

func TestBigCode(t *testing.T) {
	Color = false
	out := BigCode("481207")
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 5 {
		t.Fatalf("%d Zeilen", len(lines))
	}
	if !strings.Contains(lines[0], "█   █") { // erste Ziffer 4
		t.Fatalf("Ziffer 4 fehlt:\n%s", out)
	}
}

func TestMapSides(t *testing.T) {
	Color = false
	out := Map("rechner-a", false, []Neighbour{
		{Name: "rechner-b", Side: "links", There: "unten", Online: true, Active: true},
		{Name: "rechner-c", Side: "oben", There: "links", Online: false},
	})
	lines := strings.Split(out, "\n")
	row := ""
	for _, l := range lines {
		if strings.Contains(l, "rechner-a") {
			row = l
		}
	}
	if !strings.Contains(row, "rechner-b") || strings.Index(row, "rechner-b") > strings.Index(row, "rechner-a") {
		t.Fatalf("rechner-b steht nicht links:\n%s", out)
	}
	if !strings.Contains(row, "rechner-b ↪ unten") {
		t.Fatalf("über Eck fehlt auf der Karte:\n%s", out)
	}
	if !strings.Contains(out, "rechner-c ↪ links · aus") {
		t.Fatalf("aus und über Eck zugleich fehlt:\n%s", out)
	}
	if strings.Index(out, "rechner-c") > strings.Index(out, "rechner-a") {
		t.Fatalf("rechner-c steht nicht oben:\n%s", out)
	}
}

// Fremder Text verliert Steuerzeichen und Richtungsumkehr; Umlaute bleiben.
func TestCleanStripsControls(t *testing.T) {
	cases := map[string]string{
		"\x1b[2Jweg":             "[2Jweg",
		"a\u009b31mb":            "a31mb",
		"zeile\neins\tzwei":      "zeile eins zwei",
		"datei‮gnp.exe":          "dateignp.exe",
		"Grüße aus Köln – ok":    "Grüße aus Köln – ok",
		"kaputt\xff":             "kaputt�",
		"\x07klingel\x7f":        "klingel",
		"a\u202ab\u2066c\u200fd": "abcd",
		// Unsichtbare Formatzeichen (Nullbreiten, weiches Trennzeichen, Byte-Order-Mark, Tag-Zeichen) fallen weg, die
		// Unicode-Zeilen- und Absatztrenner werden zu Leerzeichen; die Verbinder für Emoji und Schriften bleiben.
		"rech\u200bner\u2060-a\ufeff": "rechner-a",
		"teil\u00adung\U000E0041":     "teilung",
		"zeile\u2028absatz\u2029ende": "zeile absatz ende",
		"👩\u200d💻 und \u200c":         "👩\u200d💻 und \u200c",
	}
	for in, want := range cases {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, erwartet %q", in, got, want)
		}
	}
}

// Ein Nachbar, der abseits steht, sitzt in der Zeichnung an keiner Seite (sonst sähe es aus, als ginge die Maus dort
// hinüber), sondern steht darunter als abseits.
func TestMapPutsAwayNeighbourBelow(t *testing.T) {
	Color = false
	out := Map("rechner-a", false, []Neighbour{
		{Name: "rechner-b", Side: "rechts", Online: true},
		{Name: "rechner-c", Side: "links", Online: true, Away: true},
	})
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "rechner-a") && strings.Contains(l, "rechner-c") {
			t.Fatalf("rechner-c steht neben rechner-a, obwohl abseits:\n%s", out)
		}
	}
	if !strings.Contains(out, "abseits (gekoppelt, Übergang zu): rechner-c") {
		t.Fatalf("abseits fehlt:\n%s", out)
	}
}
