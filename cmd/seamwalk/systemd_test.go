package main

// Die Units aus contrib/systemd (Arch-Paket) und Unit()/TrayUnit() (seamwalk einrichten --dienst) sind dieselben, bis
// auf Kommentarzeilen; der Dienst ist gehärtet, das Symbol bewusst nicht (es startet Browser und Dateimanager).

import (
	"os"
	"strings"
	"testing"
)

// unitLines gibt die Zeilen einer Unit ohne Kommentar- und Leerzeilen zurück.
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

// serviceHardening sind die Optionen, die im Benutzermodus ohne eigene Namensräume wirken.
var serviceHardening = []string{
	"UMask=0077",
	"NoNewPrivileges=yes",
	"LockPersonality=yes",
	"RestrictRealtime=yes",
	"RestrictSUIDSGID=yes",
	"SystemCallArchitectures=native",
}

// inheritedByChildren sind Optionen, die Kinder des Symbols (Browser, Dateimanager) erben würden.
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
			t.Errorf("%s weicht vom Code ab:\nDatei:\n%s\nCode:\n%s", c.file, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
}

func TestServiceUnitIsHardenedTrayUnitIsNot(t *testing.T) {
	service := unitLines(Unit("/usr/bin/seamwalk"))
	for _, opt := range serviceHardening {
		if !containsLine(service, opt) {
			t.Errorf("seamwalk.service ohne %s", opt)
		}
	}
	tray := unitLines(TrayUnit("/usr/bin/seamwalk"))
	if !containsLine(tray, "UMask=0077") {
		t.Error("seamwalk-tray.service ohne UMask=0077")
	}
	for _, l := range tray {
		for _, opt := range inheritedByChildren {
			if strings.HasPrefix(l, opt) {
				t.Errorf("seamwalk-tray.service setzt %s: Browser und Dateimanager, die das Symbol startet, erben es", l)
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
