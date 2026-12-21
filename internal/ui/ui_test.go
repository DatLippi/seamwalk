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
		t.Fatalf("%d lines", len(lines))
	}
	if !strings.Contains(lines[0], "█   █") { // first digit 4
		t.Fatalf("digit 4 missing:\n%s", out)
	}
}

func TestMapSides(t *testing.T) {
	Color = false
	out := Map("machine-a", false, []Neighbour{
		{Name: "machine-b", Side: "left", There: "bottom", Online: true, Active: true},
		{Name: "machine-c", Side: "top", There: "left", Online: false},
	})
	lines := strings.Split(out, "\n")
	row := ""
	for _, l := range lines {
		if strings.Contains(l, "machine-a") {
			row = l
		}
	}
	if !strings.Contains(row, "machine-b") || strings.Index(row, "machine-b") > strings.Index(row, "machine-a") {
		t.Fatalf("machine-b is not on the left:\n%s", out)
	}
	if !strings.Contains(row, "machine-b ↪ bottom") {
		t.Fatalf("across a corner missing on the map:\n%s", out)
	}
	if !strings.Contains(out, "machine-c ↪ left · off") {
		t.Fatalf("off and across a corner at once missing:\n%s", out)
	}
	if strings.Index(out, "machine-c") > strings.Index(out, "machine-a") {
		t.Fatalf("machine-c is not on top:\n%s", out)
	}
}

// Foreign text loses control characters and direction overrides; accented letters stay.
func TestCleanStripsControls(t *testing.T) {
	cases := map[string]string{
		"\x1b[2Jgone":            "[2Jgone",
		"a\u009b31mb":            "a31mb",
		"line\none\ttwo":         "line one two",
		"file‮gnp.exe":           "filegnp.exe",
		"Café in São Paulo – ok": "Café in São Paulo – ok",
		"broken\xff":             "broken�",
		"\x07bell\x7f":           "bell",
		"a\u202ab\u2066c\u200fd": "abcd",
		// Invisible format characters (zero widths, soft hyphen, byte order mark, tag characters) are dropped, the
		// Unicode line and paragraph separators become spaces; the joiners for emoji and scripts stay.
		"mach\u200bine\u2060-a\ufeff": "machine-a",
		"hyph\u00aden\U000E0041":      "hyphen",
		"line\u2028para\u2029end":     "line para end",
		"👩\u200d💻 and \u200c":         "👩\u200d💻 and \u200c",
	}
	for in, want := range cases {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

// A neighbor that is away sits at no side in the drawing (otherwise it would look as if the mouse went over there),
// but stands below it as away.
func TestMapPutsAwayNeighbourBelow(t *testing.T) {
	Color = false
	out := Map("machine-a", false, []Neighbour{
		{Name: "machine-b", Side: "right", Online: true},
		{Name: "machine-c", Side: "left", Online: true, Away: true},
	})
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "machine-a") && strings.Contains(l, "machine-c") {
			t.Fatalf("machine-c stands next to machine-a although away:\n%s", out)
		}
	}
	if !strings.Contains(out, "away (paired, transition closed): machine-c") {
		t.Fatalf("away missing:\n%s", out)
	}
}
