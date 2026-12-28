package node

import (
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// Property of file storage, sampled: 20 000 names from a hostile alphabet (slashes, dots, backslashes, null byte,
// control characters, Unicode) plus known attacks.
// Postcondition: SafeName refuses ("") or returns a name without path separators, control characters, a leading dash,
// "." and "..", at most
// 200 bytes, valid UTF-8 again from valid UTF-8; harmless names stay unchanged. freePath creates
// the file directly in the target folder – never above it, never in a subfolder, never over an existing file.
// Assumptions: the target folder itself is not a symlink an attacker sets (it belongs to the user).
func TestPropFileStaysInside(t *testing.T) {
	dir := t.TempDir()
	attacks := []string{"", ".", "..", "../x", "../../etc/passwd", "/etc/passwd", "a/../../b", `..\..\win`, "x\x00y",
		"....//", ". .", " ", "\n", "~/.ssh/authorized_keys", strings.Repeat("a", 400), strings.Repeat("é", 150) + ".jpg", "a" + strings.Repeat("é", 150) + ".jpg", "é/è", "-rf", ".hidden", "- --x"}
	alpha := []rune{'/', '.', '\\', 0, '\n', 'a', 'b', ' ', '~', '-', 'é', '‮', ':', '*'}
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
	for _, ok := range []string{"vacation.jpg", "Report 2026.pdf", "é-è.txt", "a b"} {
		if SafeName(ok) != ok {
			t.Fatalf("harmless name %q changed: %q", ok, SafeName(ok))
		}
	}
	// freePath: really create some of the names, also twice; every call gets its own file.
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
				t.Fatalf("%q overwrites the existing file %q", in, p)
			}
			seen[p] = true
			if filepath.Dir(p) != dir {
				t.Fatalf("%q ends up in %q, not in %q", in, filepath.Dir(p), dir)
			}
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() {
			t.Fatalf("subfolder %q created", e.Name())
		}
	}
}
