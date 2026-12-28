package desktop

import (
	"strings"
	"testing"
)

// A foreign text becomes neither an option nor a terminal control sequence.
func TestNotifyArgsEndOptions(t *testing.T) {
	got := NotifyArgs("-u critical", "\x1b]0;x\x07name")
	want := []string{"-a", "seamwalk", "--", "-u critical", "]0;xname"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("NotifyArgs = %q", got)
	}
}

// The notification server reads the body as markup; a foreign text must neither turn bold nor carry a link.
func TestNotifyArgsEscapeMarkup(t *testing.T) {
	got := NotifyArgs("Dictation failed", "<a href='https://192.0.2.1/'>now</a> & <b>more</b>")
	want := "&lt;a href='https://192.0.2.1/'&gt;now&lt;/a&gt; &amp; &lt;b&gt;more&lt;/b&gt;"
	if got[len(got)-1] != want || got[len(got)-2] != "Dictation failed" {
		t.Fatalf("NotifyArgs = %q", got)
	}
}
