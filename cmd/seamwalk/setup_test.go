package main

import (
	"strings"
	"testing"
)

func TestSetupRestartsAnExistingService(t *testing.T) {
	if l := startUnitsLine(true); !strings.Contains(l, "restart seamwalk seamwalk-tray") {
		t.Fatalf("existing units: %q does not restart the running service", l)
	}
	if l := startUnitsLine(false); !strings.Contains(l, "enable --now seamwalk seamwalk-tray") {
		t.Fatalf("new units: %q does not enable them", l)
	}
}
