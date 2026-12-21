package dictation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/datlippi/seamwalk/internal/desktop"
)

func TestClean(t *testing.T) {
	got := Clean(" Hello  world\n[BLANK_AUDIO]\n  how's it going?\n")
	if got != "Hello world how's it going?" {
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
	none := func(string) (string, error) { return "", errors.New("missing") }
	if _, err := New(Options{Kind: "whisper", LookPath: none}); err == nil {
		t.Fatal("whisper without program")
	}
	have := func(b string) (string, error) { return "/usr/bin/" + b, nil }
	if _, err := New(Options{Kind: "whisper", LookPath: have}); err == nil {
		t.Fatal("whisper without model")
	}
	if _, err := New(Options{Kind: "whisper", Model: "/does/not/exist", LookPath: have}); err == nil {
		t.Fatal("whisper with missing model")
	}
	if _, err := New(Options{Kind: "nonsense"}); err == nil {
		t.Fatal("unknown backend")
	}
}

func TestFakeReadsMarker(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.wav")
	os.WriteFile(p, desktop.FakeWAV("Greetings from São Paulo"), 0o600)
	got, err := Fake{}.Transcribe(context.Background(), p)
	if err != nil || got != "Greetings from São Paulo" {
		t.Fatalf("%q %v", got, err)
	}
}
