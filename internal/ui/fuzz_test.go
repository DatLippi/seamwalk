package ui

// Fuzz-Ziel für Clean, das fremden Text (Namen aus dem Netz, Fehlertexte, Dateinamen, Transkripte) für Terminal und
// Meldungen entschärft. Ohne -fuzz läuft es nur mit dem Saat-Korpus. Länger laufen lassen:
//
//	go test -run '^$' -fuzz '^FuzzClean$' -fuzztime 10m ./internal/ui/

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// FuzzClean: Nach Clean ist der Text gültiges UTF-8 ohne Steuerzeichen (C0, DEL, C1), ohne Zeilenumbruch und ohne
// Formatzeichen (Unicode Cf) außer ZWNJ/ZWJ. Zweimal Clean ändert nichts mehr, und gewöhnlicher Text bleibt.
func FuzzClean(f *testing.F) {
	for _, s := range []string{"\x1b[2Jweg", "a\u009b31mb", "zeile\neins\tzwei", "datei‮gnp.exe", "Grüße aus Köln – ok",
		"kaputt\xff", "\x07klingel\x7f", "a\u202ab\u2066c\u200fd", "rech\u200bner\u2060-a\ufeff", "teil\u00adung\U000E0041",
		"zeile\u2028absatz\u2029ende", "👩\u200d💻 und \u200c", "\xed\xa0\x80", "\xc2\x9b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		c := Clean(s)
		if !utf8.ValidString(c) {
			t.Fatalf("Clean(%q) = %q ist kein gültiges UTF-8", s, c)
		}
		for _, r := range c {
			switch {
			case r < 0x20 || r == 0x7f || r >= 0x80 && r <= 0x9f:
				t.Fatalf("Clean(%q) = %q enthält Steuerzeichen %U", s, c, r)
			case r == 0x2028 || r == 0x2029:
				t.Fatalf("Clean(%q) = %q enthält Zeilentrenner %U", s, c, r)
			case unicode.Is(unicode.Cf, r) && r != 0x200c && r != 0x200d:
				t.Fatalf("Clean(%q) = %q enthält Formatzeichen %U", s, c, r)
			}
		}
		if cc := Clean(c); cc != c {
			t.Fatalf("Clean nicht idempotent: %q → %q", c, cc)
		}
		// Druckbares ASCII ohne Steuerzeichen bleibt, wie es ist.
		plain := strings.Map(func(r rune) rune {
			if r >= 0x20 && r < 0x7f {
				return r
			}
			return -1
		}, s)
		if Clean(plain) != plain {
			t.Fatalf("gewöhnlicher Text verändert: %q", plain)
		}
	})
}
