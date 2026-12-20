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

// Der Meldedienst deutet den Text als Markup; ein fremder Text darf weder fett werden noch einen Link tragen.
func TestNotifyArgsEscapeMarkup(t *testing.T) {
	got := NotifyArgs("Diktat fehlgeschlagen", "<a href='https://192.0.2.1/'>jetzt</a> & <b>mehr</b>")
	want := "&lt;a href='https://192.0.2.1/'&gt;jetzt&lt;/a&gt; &amp; &lt;b&gt;mehr&lt;/b&gt;"
	if got[len(got)-1] != want || got[len(got)-2] != "Diktat fehlgeschlagen" {
		t.Fatalf("NotifyArgs = %q", got)
	}
}
