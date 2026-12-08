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
		{Name: "rechner-b", Side: "links", Online: true, Active: true},
		{Name: "rechner-c", Side: "oben", Online: false},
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
	if strings.Index(out, "rechner-c") > strings.Index(out, "rechner-a") {
		t.Fatalf("rechner-c steht nicht oben:\n%s", out)
	}
}
