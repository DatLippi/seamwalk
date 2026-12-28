package ui

// Fuzz target for Clean, which defuses foreign text (names from the network, error texts, file names, transcripts) for
// the terminal and notifications. Without -fuzz it runs only with the seed corpus. Run it longer:
//
//	go test -run '^$' -fuzz '^FuzzClean$' -fuzztime 10m ./internal/ui/

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// FuzzClean: after Clean the text is valid UTF-8 without control characters (C0, DEL, C1), without line breaks and
// without format characters (Unicode Cf) except ZWNJ/ZWJ. Clean twice changes nothing more, and ordinary text stays.
func FuzzClean(f *testing.F) {
	for _, s := range []string{"\x1b[2Jgone", "a\u009b31mb", "line\none\ttwo", "file‮gnp.exe", "Café in São Paulo – ok",
		"broken\xff", "\x07bell\x7f", "a\u202ab\u2066c\u200fd", "mach\u200bine\u2060-a\ufeff", "hyph\u00aden\U000E0041",
		"line\u2028para\u2029end", "👩\u200d💻 and \u200c", "\xed\xa0\x80", "\xc2\x9b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		c := Clean(s)
		if !utf8.ValidString(c) {
			t.Fatalf("Clean(%q) = %q is not valid UTF-8", s, c)
		}
		for _, r := range c {
			switch {
			case r < 0x20 || r == 0x7f || r >= 0x80 && r <= 0x9f:
				t.Fatalf("Clean(%q) = %q contains control character %U", s, c, r)
			case r == 0x2028 || r == 0x2029:
				t.Fatalf("Clean(%q) = %q contains line separator %U", s, c, r)
			case unicode.Is(unicode.Cf, r) && r != 0x200c && r != 0x200d:
				t.Fatalf("Clean(%q) = %q contains format character %U", s, c, r)
			}
		}
		if cc := Clean(c); cc != c {
			t.Fatalf("Clean is not idempotent: %q → %q", c, cc)
		}
		// Printable ASCII without control characters stays as it is.
		plain := strings.Map(func(r rune) rune {
			if r >= 0x20 && r < 0x7f {
				return r
			}
			return -1
		}, s)
		if Clean(plain) != plain {
			t.Fatalf("ordinary text changed: %q", plain)
		}
	})
}
