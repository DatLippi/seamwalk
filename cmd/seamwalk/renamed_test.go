package main

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

// TestEveryOldCommandHasOneCurrentCommand: each old name maps to a command that exists, no two old names share a
// current one, and help lists none of the old names.
func TestEveryOldCommandHasOneCurrentCommand(t *testing.T) {
	names := map[string]bool{"help": true, "version": true}
	for _, c := range commands {
		names[c.name] = true
	}
	seen := map[string]string{}
	for old, cur := range renamedCommands {
		if !names[cur] {
			t.Errorf("%s → %s: no such command", old, cur)
		}
		if names[old] {
			t.Errorf("old name %s is still a command", old)
		}
		if o, dup := seen[cur]; dup {
			t.Errorf("%s and %s both map to %s", o, old, cur)
		}
		seen[cur] = old
	}
	var b bytes.Buffer
	usage(&b)
	for old := range renamedCommands {
		if strings.Contains(b.String(), " "+old+" ") {
			t.Errorf("help shows old name %q", old)
		}
	}
}

func TestTranslateOld(t *testing.T) {
	for _, c := range []struct{ in, want []string }{
		{[]string{"dienst"}, []string{"daemon"}},
		{[]string{"diktat", "umschalten"}, []string{"dictation", "toggle"}},
		{[]string{"kante", "druecken"}, []string{"edge", "press"}},
		{[]string{"kante", "standard", "--nachbar", "machine-b"}, []string{"edge", "default", "--neighbor", "machine-b"}},
		{[]string{"kante", "halten", "--nachbar", "machine-b"}, []string{"edge", "hold", "--neighbor", "machine-b"}},
		{[]string{"koppeln", "192.0.2.2", "--seite=links"}, []string{"pair", "192.0.2.2", "--side=left"}},
		{[]string{"anordnen", "machine-b", "oben", "--drueben", "rechts"}, []string{"arrange", "machine-b", "top", "--there", "right"}},
		{[]string{"status", "--folgen", "--waybar"}, []string{"status", "--follow", "--waybar"}},
		{[]string{"senden", "links", "--an", "machine-b"}, []string{"send", "links", "--to", "machine-b"}}, // a file named links stays
		{[]string{"gui", "--kein-fenster", "--bleiben"}, []string{"gui", "--no-window", "--stay"}},
		{[]string{"vorfuehren", "--behalten"}, []string{"demo", "--keep"}},
		{[]string{"anordnen", "links", "rechts"}, []string{"arrange", "links", "right"}},                                  // a machine named links stays
		{[]string{"anordnen", "--drueben=unten", "links", "oben"}, []string{"arrange", "--there=bottom", "links", "top"}}, // flags before
		{[]string{"anordnen", "--drueben", "unten", "links", "oben"}, []string{"arrange", "--there", "bottom", "links", "top"}},
		{[]string{"koppeln", "--seite", "oben", "links"}, []string{"pair", "--side", "top", "links"}}, // an address named links stays
		{[]string{"kante", "--nachbar", "halten", "gesperrt"}, []string{"edge", "--neighbor", "halten", "locked"}},
		{[]string{"refuse", "links", "--minuten", "2"}, []string{"refuse", "links", "--minutes", "2"}},
		{[]string{"senden", "a.txt", "--an=machine-b"}, []string{"send", "a.txt", "--to=machine-b"}}, // a value with = stays
		{[]string{"koppeln", "192.0.2.2", "--seite=left"}, []string{"pair", "192.0.2.2", "--side=left"}},
	} {
		got, changed := translateOld(c.in)
		if !changed || !reflect.DeepEqual(got, c.want) {
			t.Errorf("translateOld(%q) = %q, %v; want %q", c.in, got, changed, c.want)
		}
	}
	if got, changed := translateOld([]string{"pair", "192.0.2.2", "--side", "left"}); changed || got[0] != "pair" {
		t.Errorf("current call changed: %q", got)
	}
	// A value only translates where the command expects one: machine names that look like old values stay.
	for _, in := range [][]string{
		{"arrange", "links"}, {"arrange", "links", "left"}, {"pair", "links"}, {"arrange", "machine-b", "left", "rechts"},
		{"edge", "--neighbor", "halten"}, {"send", "--to", "links", "oben"}, {"pair", "rechts", "--replace"},
	} {
		if got, changed := translateOld(in); changed || !reflect.DeepEqual(got, in) {
			t.Errorf("translateOld(%q) = %q, %v; want it unchanged", in, got, changed)
		}
	}
}
