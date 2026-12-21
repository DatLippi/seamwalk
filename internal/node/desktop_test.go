package node

import (
	"context"
	"strings"
	"testing"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/desktop"
	"github.com/datlippi/seamwalk/internal/dictation"
	"github.com/datlippi/seamwalk/internal/trust"
)

// dictate records once and has it transcribed (toggling twice).
func dictate(t *testing.T, tn *testNode) DictationResult {
	t.Helper()
	ctx := context.Background()
	if _, err := tn.n.ToggleDictation(ctx); err != nil {
		t.Fatal(err)
	}
	res, err := tn.n.ToggleDictation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// A locally transcribed text is cleaned before typing too: the own backend may be hearing the recording of the mic
// machine, and what it outputs is then decided by the neighbor.
func TestLocalTranscriptIsCleanedBeforeTyping(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil) // mic machine (seat, lends its microphone)
	b := start(t, "machine-b", false, dictation.Fake{}, func(c *config.Config) { c.Dictation.Mic = "machine-a"; c.Dictation.Server = "" })
	link(a, b, trust.Left)
	a.desk.Speech = "ls\x1b:q!\x08\x7f\n\u202eevil\u2028\u200bend"
	res := dictate(t, b)
	typed := b.desk.TypedText()
	if res.Mic != "machine-a" || res.Server != "machine-b" || len(typed) != 1 {
		t.Fatalf("not transcribed locally with a foreign microphone: %+v, typed %q", res, typed)
	}
	if typed[0] != "ls:q! evil end" {
		t.Fatalf("typed: %q", typed[0])
	}
}

// If the typing tool cannot type the text (ydotool and umlauts), it goes into the clipboard, and the note says so;
// nothing is typed mangled.
func TestUntypableTranscriptGoesToClipboard(t *testing.T) {
	b := start(t, "machine-b", false, dictation.Fake{}, nil)
	b.desk.ASCIIOnly = true
	b.desk.Speech = "café crème à côté"
	res := dictate(t, b)
	if typed := b.desk.TypedText(); len(typed) != 0 {
		t.Fatalf("typed: %q", typed)
	}
	if clip := b.desk.Clip(); string(clip.Data) != "café crème à côté" || !desktop.Transferable(clip.Mime) {
		t.Fatalf("clipboard: %+v", clip)
	}
	if !res.Clipboard || !strings.Contains(res.Note, "clipboard") {
		t.Fatalf("result: %+v", res)
	}
	b.desk.Speech = "plain ascii"
	dictate(t, b)
	if typed := b.desk.TypedText(); len(typed) != 1 || typed[0] != "plain ascii" {
		t.Fatalf("ASCII not typed: %q", typed)
	}
}

// The receiver takes only types the sender would choose too: text and images, no file lists.
func TestClipboardReceiverRefusesFileLists(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	pa, _ := b.n.store.Get("machine-a")
	call := func(typ, data string) error {
		_, _, err := b.n.client.Call(context.Background(), pa, "clipboard", map[string]string{"type": typ},
			strings.NewReader(data), int64(len(data)), 1<<10)
		return err
	}
	for _, typ := range []string{"x-special/gnome-copied-files", "text/uri-list", "application/x-kde-cutselection"} {
		if err := call(typ, "cut\nfile:///home/machine-a/Documents"); err == nil || !strings.Contains(err.Error(), "not accepted") {
			t.Errorf("%s: %v", typ, err)
		}
	}
	if it := a.desk.Clip(); len(it.Data) != 0 {
		t.Fatalf("clipboard written: %+v", it)
	}
	if err := call("text/plain;charset=utf-8", "hello"); err != nil {
		t.Fatal(err)
	}
	if it := a.desk.Clip(); string(it.Data) != "hello" {
		t.Fatalf("text did not arrive: %+v", it)
	}
}

// An own copy above the limit is not sent, and the notification says why.
func TestTooBigLocalCopyIsReported(t *testing.T) {
	a := start(t, "machine-a", true, nil, func(c *config.Config) { c.ClipMaxBytes = config.MinClipBytes })
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	a.desk.Copy(desktop.Item{Mime: "text/plain", Data: make([]byte, config.MinClipBytes+1)})
	a.n.onLocalClipboard(context.Background())
	notes := a.desk.Notices()
	if len(notes) == 0 || !strings.Contains(notes[len(notes)-1], "too big") {
		t.Fatalf("notifications: %q", notes)
	}
	if it := b.desk.Clip(); len(it.Data) != 0 {
		t.Fatal("too large copy sent")
	}
}
