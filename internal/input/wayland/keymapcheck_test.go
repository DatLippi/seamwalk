package wayland

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var goodKeymap = []byte("xkb_keymap {\n\txkb_keycodes \"x\" { <AC01> = 38; };\n\txkb_types \"x\" { };\n\txkb_compat \"x\" { };\n\txkb_symbols \"x\" { key <AC01> { [ a ] }; };\n};\n")

// fakeXkbcli creates a stand-in xkbcli that writes its call, environment and input to log and then runs body.
func fakeXkbcli(t *testing.T, body string) (log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "call")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >" + log + "\nenv >>" + log + "\necho --- >>" + log +
		"\nwhile IFS= read -r l; do printf '%s\\n' \"$l\" >>" + log + "; done\n" + body + "\n"
	p := filepath.Join(dir, "xkbcli")
	if err := os.WriteFile(p, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	old := xkbcli
	xkbcli = p
	t.Cleanup(func() { xkbcli = old })
	return log
}

// A foreign keymap goes to the compositor only if xkbcli compiled it without the system's include paths.
func TestForeignKeymapNeedsXkbcliCompile(t *testing.T) {
	log := fakeXkbcli(t, "exit 0")
	if err := checkForeignKeymap(goodKeymap); err != nil {
		t.Fatalf("compilable keymap refused: %v", err)
	}
	b, _ := os.ReadFile(log)
	got := string(b)
	if !strings.HasPrefix(got, "compile-keymap --include "+noIncludeDir+" --from-xkb -\n") {
		t.Errorf("xkbcli called wrongly:\n%s", got)
	}
	if strings.Contains(got, "HOME=") || strings.Contains(got, "XKB_") {
		t.Errorf("xkbcli inherits the environment:\n%s", got)
	}
	if !strings.Contains(got, "key <AC01> { [ a ] };") {
		t.Errorf("keymap did not arrive on standard input:\n%s", got)
	}

	fakeXkbcli(t, "exit 1")
	if err := checkForeignKeymap(goodKeymap); err == nil {
		t.Error("keymap taken although xkbcli does not compile it")
	}
}

// If compiling hangs, the keymap counts as refused after the deadline (otherwise the visit would hang).
func TestForeignKeymapCheckHasDeadline(t *testing.T) {
	fakeXkbcli(t, "exec sleep 5")
	old := keymapCheckTimeout
	keymapCheckTimeout = 200 * time.Millisecond
	t.Cleanup(func() { keymapCheckTimeout = old })
	start := time.Now()
	err := checkForeignKeymap(goodKeymap)
	if err == nil {
		t.Fatal("hanging check counts as passed")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("check returns only after %v", d)
	}
}

// Without xkbcli no foreign keymap is taken, and one with include is not even compiled.
func TestForeignKeymapRejectedWithoutXkbcliOrWithInclude(t *testing.T) {
	old := xkbcli
	xkbcli = filepath.Join(t.TempDir(), "does-not-exist")
	t.Cleanup(func() { xkbcli = old })
	if CanCheckKeymap() {
		t.Error("CanCheckKeymap reports a missing xkbcli as there")
	}
	if err := checkForeignKeymap(goodKeymap); err == nil {
		t.Error("taken without xkbcli")
	}
	log := fakeXkbcli(t, "exit 0")
	inc := []byte("xkb_keymap {\n\txkb_symbols { include \"/tmp/f\" };\n};\n")
	if err := checkForeignKeymap(inc); err == nil {
		t.Error("keymap with include taken")
	}
	if _, err := os.Stat(log); err == nil {
		t.Error("keymap with include went to xkbcli (libxkbcommon follows the path there)")
	}
}

// With the real xkbcli: the audit's keymap ("xkb_keymap { broken" with braces) fails, a real one does not.
func TestForeignKeymapRealXkbcli(t *testing.T) {
	if _, err := exec.LookPath("xkbcli"); err != nil {
		t.Skip("xkbcli missing")
	}
	real, err := exec.Command("xkbcli", "compile-keymap", "--layout", "de").Output()
	if err != nil {
		t.Skipf("xkbcli does not compile: %v", err)
	}
	if err := checkForeignKeymap(real); err != nil {
		t.Errorf("real keymap refused: %v", err)
	}
	if err := checkForeignKeymap([]byte("xkb_keymap { broken };")); err == nil {
		t.Error("broken keymap taken")
	}
}
