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

// dictate nimmt einmal auf und lässt transkribieren (zweimal Umschalten).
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

// Auch ein lokal transkribierter Text wird vor dem Tippen gesäubert: Das eigene Backend hört womöglich die Aufnahme
// des Mikro-Rechners, und was es ausgibt, bestimmt dann der Nachbar.
func TestLocalTranscriptIsCleanedBeforeTyping(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil) // Mikro-Rechner (Platz, verleiht sein Mikrofon)
	b := start(t, "rechner-b", false, dictation.Fake{}, func(c *config.Config) { c.Dictation.Mic = "rechner-a"; c.Dictation.Server = "" })
	link(a, b, trust.Left)
	a.desk.Speech = "ls\x1b:q!\x08\x7f\n\u202eevil\u2028\u200bende"
	res := dictate(t, b)
	typed := b.desk.TypedText()
	if res.Mic != "rechner-a" || res.Server != "rechner-b" || len(typed) != 1 {
		t.Fatalf("nicht lokal mit fremdem Mikrofon transkribiert: %+v, getippt %q", res, typed)
	}
	if typed[0] != "ls:q! evil ende" {
		t.Fatalf("getippt: %q", typed[0])
	}
}

// Kann das Werkzeug zum Tippen den Text nicht tippen (ydotool und Umlaute), landet er in der Zwischenablage, und der
// Hinweis sagt es; nichts wird verstümmelt getippt.
func TestUntypableTranscriptGoesToClipboard(t *testing.T) {
	b := start(t, "rechner-b", false, dictation.Fake{}, nil)
	b.desk.ASCIIOnly = true
	b.desk.Speech = "Grüße aus Köln"
	res := dictate(t, b)
	if typed := b.desk.TypedText(); len(typed) != 0 {
		t.Fatalf("getippt: %q", typed)
	}
	if clip := b.desk.Clip(); string(clip.Data) != "Grüße aus Köln" || !desktop.Transferable(clip.Mime) {
		t.Fatalf("Zwischenablage: %+v", clip)
	}
	if !res.Clipboard || !strings.Contains(res.Note, "Zwischenablage") {
		t.Fatalf("Ergebnis: %+v", res)
	}
	b.desk.Speech = "plain ascii"
	dictate(t, b)
	if typed := b.desk.TypedText(); len(typed) != 1 || typed[0] != "plain ascii" {
		t.Fatalf("ASCII nicht getippt: %q", typed)
	}
}

// Der Empfänger nimmt nur Typen an, die auch der Absender wählen würde: Text und Bilder, keine Dateilisten.
func TestClipboardReceiverRefusesFileLists(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	pa, _ := b.n.store.Get("rechner-a")
	call := func(typ, data string) error {
		_, _, err := b.n.client.Call(context.Background(), pa, "zwischenablage", map[string]string{"typ": typ},
			strings.NewReader(data), int64(len(data)), 1<<10)
		return err
	}
	for _, typ := range []string{"x-special/gnome-copied-files", "text/uri-list", "application/x-kde-cutselection"} {
		if err := call(typ, "cut\nfile:///home/rechner-a/Dokumente"); err == nil || !strings.Contains(err.Error(), "nicht angenommen") {
			t.Errorf("%s: %v", typ, err)
		}
	}
	if it := a.desk.Clip(); len(it.Data) != 0 {
		t.Fatalf("Zwischenablage geschrieben: %+v", it)
	}
	if err := call("text/plain;charset=utf-8", "hallo"); err != nil {
		t.Fatal(err)
	}
	if it := a.desk.Clip(); string(it.Data) != "hallo" {
		t.Fatalf("Text nicht angekommen: %+v", it)
	}
}

// Eine eigene Kopie über der Grenze wird nicht geschickt, und die Meldung sagt warum.
func TestTooBigLocalCopyIsReported(t *testing.T) {
	a := start(t, "rechner-a", true, nil, func(c *config.Config) { c.ClipMaxBytes = config.MinClipBytes })
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	a.desk.Copy(desktop.Item{Mime: "text/plain", Data: make([]byte, config.MinClipBytes+1)})
	a.n.onLocalClipboard(context.Background())
	notes := a.desk.Notices()
	if len(notes) == 0 || !strings.Contains(notes[len(notes)-1], "zu groß") {
		t.Fatalf("Meldungen: %q", notes)
	}
	if it := b.desk.Clip(); len(it.Data) != 0 {
		t.Fatal("zu große Kopie geschickt")
	}
}
