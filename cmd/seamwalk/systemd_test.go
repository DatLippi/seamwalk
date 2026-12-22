package main

// The units in contrib/systemd (Arch package) and Unit()/TrayUnit() (seamwalk setup --service) are the same apart from
// comment lines; the service is hardened, the tray icon on purpose not (it starts the browser and the file manager).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// unitLines returns the lines of a unit without comment and empty lines.
func unitLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, ";") {
			continue
		}
		out = append(out, l)
	}
	return out
}

// serviceHardening are the options that work in user mode without their own namespaces.
var serviceHardening = []string{
	"UMask=0077",
	"NoNewPrivileges=yes",
	"LockPersonality=yes",
	"RestrictRealtime=yes",
	"RestrictSUIDSGID=yes",
	"SystemCallArchitectures=native",
}

// inheritedByChildren are options the children of the tray icon (browser, file manager) would inherit.
var inheritedByChildren = []string{
	"NoNewPrivileges=", "LockPersonality=", "RestrictRealtime=", "RestrictSUIDSGID=", "SystemCallArchitectures=",
	"SystemCallFilter=", "MemoryDenyWriteExecute=", "RestrictNamespaces=", "RestrictAddressFamilies=", "PrivateTmp=",
	"ProtectSystem=", "ProtectHome=", "ProtectHostname=", "PrivateUsers=",
}

func TestSystemdUnitsMatchContrib(t *testing.T) {
	for _, c := range []struct{ file, code string }{
		{"../../contrib/systemd/seamwalk.service", Unit("/usr/bin/seamwalk")},
		{"../../contrib/systemd/seamwalk-tray.service", TrayUnit("/usr/bin/seamwalk")},
	} {
		b, err := os.ReadFile(c.file)
		if err != nil {
			t.Fatal(err)
		}
		got, want := unitLines(string(b)), unitLines(c.code)
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s differs from the code:\nfile:\n%s\ncode:\n%s", c.file, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
}

func TestServiceUnitIsHardenedTrayUnitIsNot(t *testing.T) {
	service := unitLines(Unit("/usr/bin/seamwalk"))
	for _, opt := range serviceHardening {
		if !containsLine(service, opt) {
			t.Errorf("seamwalk.service without %s", opt)
		}
	}
	tray := unitLines(TrayUnit("/usr/bin/seamwalk"))
	if !containsLine(tray, "UMask=0077") {
		t.Error("seamwalk-tray.service without UMask=0077")
	}
	for _, l := range tray {
		for _, opt := range inheritedByChildren {
			if strings.HasPrefix(l, opt) {
				t.Errorf("seamwalk-tray.service sets %s: the browser and file manager the tray icon starts inherit it", l)
			}
		}
	}
}

func containsLine(lines []string, want string) bool {
	for _, l := range lines {
		if l == want {
			return true
		}
	}
	return false
}

// A unit written by `setup --service` of 0.6.0 still calls the old name of the daemon command; `check` names it.
func TestOldUnitIsReported(t *testing.T) {
	dir := t.TempDir()
	if got := oldUnits(dir); len(got) != 0 {
		t.Fatalf("empty folder: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "seamwalk.service"), []byte(Unit("/usr/bin/seamwalk")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "seamwalk-tray.service"), []byte(TrayUnit("/usr/bin/seamwalk")), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := oldUnits(dir); len(got) != 0 {
		t.Fatalf("current units reported: %q", got)
	}
	old := strings.Replace(Unit("/usr/bin/seamwalk"), "seamwalk daemon", "seamwalk dienst", 1) // german-ok: what 0.6.0 wrote
	if err := os.WriteFile(filepath.Join(dir, "seamwalk.service"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := oldUnits(dir); len(got) != 1 || got[0] != (oldUnit{Name: "seamwalk.service", Old: "dienst", New: "daemon"}) { // german-ok: what 0.6.0 wrote
		t.Fatalf("old unit: %q", got)
	}
}
