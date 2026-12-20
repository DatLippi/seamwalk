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

// fakeXkbcli legt ein Ersatz-xkbcli an, das Aufruf, Umgebung und Eingabe in log schreibt und dann body ausführt.
func fakeXkbcli(t *testing.T, body string) (log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "aufruf")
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

// Eine fremde Belegung geht nur an den Compositor, wenn xkbcli sie ohne Include-Pfade des Systems übersetzt hat.
func TestForeignKeymapNeedsXkbcliCompile(t *testing.T) {
	log := fakeXkbcli(t, "exit 0")
	if err := checkForeignKeymap(goodKeymap); err != nil {
		t.Fatalf("übersetzbare Belegung abgewiesen: %v", err)
	}
	b, _ := os.ReadFile(log)
	got := string(b)
	if !strings.HasPrefix(got, "compile-keymap --include "+noIncludeDir+" --from-xkb -\n") {
		t.Errorf("xkbcli falsch aufgerufen:\n%s", got)
	}
	if strings.Contains(got, "HOME=") || strings.Contains(got, "XKB_") {
		t.Errorf("xkbcli erbt die Umgebung:\n%s", got)
	}
	if !strings.Contains(got, "key <AC01> { [ a ] };") {
		t.Errorf("Belegung kam nicht auf der Standardeingabe an:\n%s", got)
	}

	fakeXkbcli(t, "exit 1")
	if err := checkForeignKeymap(goodKeymap); err == nil {
		t.Error("Belegung angenommen, obwohl xkbcli sie nicht übersetzt")
	}
}

// Hängt die Übersetzung, gilt die Belegung nach der Frist als abgewiesen (sonst hinge der Besuch).
func TestForeignKeymapCheckHasDeadline(t *testing.T) {
	fakeXkbcli(t, "exec sleep 5")
	old := keymapCheckTimeout
	keymapCheckTimeout = 200 * time.Millisecond
	t.Cleanup(func() { keymapCheckTimeout = old })
	start := time.Now()
	err := checkForeignKeymap(goodKeymap)
	if err == nil {
		t.Fatal("hängende Prüfung gilt als bestanden")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("Prüfung kehrt erst nach %v zurück", d)
	}
}

// Ohne xkbcli wird keine fremde Belegung übernommen, und eine mit include gar nicht erst übersetzt.
func TestForeignKeymapRejectedWithoutXkbcliOrWithInclude(t *testing.T) {
	old := xkbcli
	xkbcli = filepath.Join(t.TempDir(), "gibt-es-nicht")
	t.Cleanup(func() { xkbcli = old })
	if CanCheckKeymap() {
		t.Error("CanCheckKeymap meldet ein fehlendes xkbcli als da")
	}
	if err := checkForeignKeymap(goodKeymap); err == nil {
		t.Error("ohne xkbcli angenommen")
	}
	log := fakeXkbcli(t, "exit 0")
	inc := []byte("xkb_keymap {\n\txkb_symbols { include \"/tmp/f\" };\n};\n")
	if err := checkForeignKeymap(inc); err == nil {
		t.Error("Belegung mit include angenommen")
	}
	if _, err := os.Stat(log); err == nil {
		t.Error("Belegung mit include ging an xkbcli (dort folgt libxkbcommon dem Pfad)")
	}
}

// Mit dem echten xkbcli: die Belegung des Audits („xkb_keymap { kaputt“ samt Klammern) fällt durch, eine echte nicht.
func TestForeignKeymapRealXkbcli(t *testing.T) {
	if _, err := exec.LookPath("xkbcli"); err != nil {
		t.Skip("xkbcli fehlt")
	}
	real, err := exec.Command("xkbcli", "compile-keymap", "--layout", "de").Output()
	if err != nil {
		t.Skipf("xkbcli übersetzt nicht: %v", err)
	}
	if err := checkForeignKeymap(real); err != nil {
		t.Errorf("echte Belegung abgewiesen: %v", err)
	}
	if err := checkForeignKeymap([]byte("xkb_keymap { kaputt };")); err == nil {
		t.Error("kaputte Belegung angenommen")
	}
}
