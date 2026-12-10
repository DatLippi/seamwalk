package desktop

import (
	"strings"
	"testing"
)

// Ein fremder Text wird weder Option noch Terminal-Steuerung.
func TestNotifyArgsEndOptions(t *testing.T) {
	got := NotifyArgs("-u critical", "\x1b]0;x\x07name")
	want := []string{"-a", "seamwalk", "--", "-u critical", "]0;xname"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("NotifyArgs = %q", got)
	}
}
