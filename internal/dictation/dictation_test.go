package dictation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/lippistudio/seamwalk/internal/desktop"
)

func TestClean(t *testing.T) {
	got := Clean(" Hallo  Welt\n[BLANK_AUDIO]\n  wie geht's?\n")
	if got != "Hallo Welt wie geht's?" {
		t.Fatalf("%q", got)
	}
}

func TestWhisperArgs(t *testing.T) {
	w := Whisper{Bin: "whisper-cli", Model: "/m/ggml-base.bin", Lang: "de"}
	want := []string{"-m", "/m/ggml-base.bin", "-f", "a.wav", "-l", "de", "--no-timestamps", "--no-prints"}
	if got := w.Args("a.wav"); !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
}

func TestNewChecksTools(t *testing.T) {
	none := func(string) (string, error) { return "", errors.New("fehlt") }
	if _, err := New(Options{Kind: "whisper", LookPath: none}); err == nil {
		t.Fatal("whisper ohne Programm")
	}
	have := func(b string) (string, error) { return "/usr/bin/" + b, nil }
	if _, err := New(Options{Kind: "whisper", LookPath: have}); err == nil {
		t.Fatal("whisper ohne Modell")
	}
	if _, err := New(Options{Kind: "whisper", Model: "/gibt/es/nicht", LookPath: have}); err == nil {
		t.Fatal("whisper mit fehlendem Modell")
	}
	if _, err := New(Options{Kind: "quatsch"}); err == nil {
		t.Fatal("unbekanntes Backend")
	}
}

func TestFakeReadsMarker(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.wav")
	os.WriteFile(p, desktop.FakeWAV("Grüße von drüben"), 0o600)
	got, err := Fake{}.Transcribe(context.Background(), p)
	if err != nil || got != "Grüße von drüben" {
		t.Fatalf("%q %v", got, err)
	}
}
