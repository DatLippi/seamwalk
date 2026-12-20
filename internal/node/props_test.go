package node

import (
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// Eigenschaft der Dateiablage, stichprobenhaft (sampled): 20 000 Namen aus einem feindlichen Alphabet
// (Schrägstriche, Punkte, Rückstriche, Nullbyte, Steuerzeichen, Unicode) plus bekannte Angriffe.
// Nachbedingung: SafeName lehnt ab ("") oder liefert einen Namen ohne Pfadtrenner, Steuerzeichen, führenden Bindestrich,
// "." und "..", höchstens
// 200 Bytes, aus gültigem UTF-8 wieder gültiges UTF-8; unverdächtige Namen bleiben unverändert. freePath legt
// die Datei direkt im Zielordner an – nie darüber, nie in einem Unterordner, nie über eine bestehende Datei.
// Annahmen: der Zielordner selbst ist kein Symlink, den ein Angreifer setzt (er gehört dem Nutzer).
func TestPropFileStaysInside(t *testing.T) {
	dir := t.TempDir()
	attacks := []string{"", ".", "..", "../x", "../../etc/passwd", "/etc/passwd", "a/../../b", `..\..\win`, "x\x00y",
		"....//", ". .", " ", "\n", "~/.ssh/authorized_keys", strings.Repeat("a", 400), strings.Repeat("ü", 150) + ".jpg", "a" + strings.Repeat("ü", 150) + ".jpg", "ü/ä", "-rf", ".hidden", "- --x"}
	alpha := []rune{'/', '.', '\\', 0, '\n', 'a', 'b', ' ', '~', '-', 'ü', '‮', ':', '*'}
	r := rand.New(rand.NewSource(1))
	names := append([]string{}, attacks...)
	for i := 0; i < 20000; i++ {
		n := make([]rune, r.Intn(12))
		for j := range n {
			n[j] = alpha[r.Intn(len(alpha))]
		}
		names = append(names, string(n))
	}
	for _, in := range names {
		got := SafeName(in)
		if got == "" {
			continue
		}
		bad := got == "." || got == ".." || strings.ContainsAny(got, "/\\") || len(got) > 200 || strings.HasPrefix(got, "-") ||
			strings.IndexFunc(got, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 ||
			(utf8.ValidString(in) && !utf8.ValidString(got))
		if bad {
			t.Fatalf("SafeName(%q) = %q", in, got)
		}
	}
	for _, ok := range []string{"urlaub.jpg", "Bericht 2026.pdf", "ü-ä.txt", "a b"} {
		if SafeName(ok) != ok {
			t.Fatalf("unverdächtiger Name %q verändert: %q", ok, SafeName(ok))
		}
	}
	// freePath: ein Teil der Namen wirklich anlegen, auch doppelt; jeder Aufruf bekommt eine eigene Datei.
	seen := map[string]bool{}
	for i, in := range names[:600] {
		if SafeName(in) == "" {
			continue
		}
		for k := 0; k < 1+i%2; k++ {
			p, f, err := freePath(dir, SafeName(in))
			if err != nil {
				t.Fatalf("freePath(%q): %v", in, err)
			}
			f.Close()
			if seen[p] {
				t.Fatalf("%q überschreibt die vorhandene Datei %q", in, p)
			}
			seen[p] = true
			if filepath.Dir(p) != dir {
				t.Fatalf("%q landet in %q, nicht in %q", in, filepath.Dir(p), dir)
			}
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() {
			t.Fatalf("Unterordner %q angelegt", e.Name())
		}
	}
}
