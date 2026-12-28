// Package dictation turns speech into text. A backend gets a WAV file and returns text.
//
// whisper.cpp is the default (open source, runs on the transcription machine, with a GPU if needed); Superwhisper
// is an add-on adapter for those who already use it. Fake reads a marker from the WAV file and is for tests and the
// demo.
package dictation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/datlippi/seamwalk/internal/desktop"
)

// Timeout is the longest transcription.
const Timeout = 120 * time.Second

// MaxRecording is the longest recording. After it seamwalk ends the recording itself; what was recorded until then
// is transcribed as usual on the next press (MaxWAV allows only that much).
const MaxRecording = 10*time.Minute - 5*time.Second

// MaxWAV is the largest accepted recording: ten minutes of 16 kHz mono 16 bit plus header.
const MaxWAV = 10*60*16000*2 + 4096

// Backend transcribes a WAV file.
type Backend interface {
	Name() string
	Transcribe(ctx context.Context, wavPath string) (string, error)
}

// Options choose and configure a backend.
type Options struct {
	Kind     string // whisper, superwhisper, fake
	Model    string // whisper.cpp model (ggml-*.bin)
	Lang     string
	LookPath func(string) (string, error)
}

// New builds the backend; a missing tool or model is an error with a hint.
func New(o Options) (Backend, error) {
	if o.LookPath == nil {
		o.LookPath = exec.LookPath
	}
	switch o.Kind {
	case "whisper", "":
		bin := ""
		for _, b := range []string{"whisper-cli", "whisper.cpp", "whisper-cpp"} {
			if p, err := o.LookPath(b); err == nil {
				bin = p
				break
			}
		}
		if bin == "" {
			return nil, errors.New("whisper.cpp is missing (program whisper-cli) – install it or choose another backend in config.json")
		}
		if o.Model == "" {
			return nil, errors.New("no whisper.cpp model set (dictation.model in config.json, e.g. ggml-base.bin)")
		}
		if _, err := os.Stat(o.Model); err != nil {
			return nil, fmt.Errorf("whisper.cpp model not found: %s", o.Model)
		}
		return &Whisper{Bin: bin, Model: o.Model, Lang: o.Lang}, nil
	case "superwhisper":
		p, err := o.LookPath("superwhisper")
		if err != nil {
			return nil, errors.New("superwhisper is missing")
		}
		return &Superwhisper{Bin: p}, nil
	case "fake":
		return Fake{}, nil
	}
	return nil, fmt.Errorf("unknown dictation backend %q (whisper, superwhisper, fake)", o.Kind)
}

// Whisper calls whisper.cpp.
type Whisper struct{ Bin, Model, Lang string }

func (Whisper) Name() string { return "whisper.cpp" }

// Args returns the arguments for whisper-cli.
func (w Whisper) Args(wav string) []string {
	lang := w.Lang
	if lang == "" {
		lang = "auto"
	}
	return []string{"-m", w.Model, "-f", wav, "-l", lang, "--no-timestamps", "--no-prints"}
}

func (w Whisper) Transcribe(ctx context.Context, wav string) (string, error) {
	return run(ctx, w.Bin, w.Args(wav)...)
}

// Superwhisper calls `superwhisper transcribe FILE`.
type Superwhisper struct{ Bin string }

func (Superwhisper) Name() string { return "superwhisper" }

func (s Superwhisper) Transcribe(ctx context.Context, wav string) (string, error) {
	return run(ctx, s.Bin, "transcribe", wav)
}

// Fake returns the marker from a fake WAV file.
type Fake struct{}

func (Fake) Name() string { return "fake" }

func (Fake) Transcribe(_ context.Context, wav string) (string, error) {
	b, err := os.ReadFile(wav)
	if err != nil {
		return "", err
	}
	if t := desktop.FakeWAVText(b); t != "" {
		return t, nil
	}
	return "", errors.New("fake backend: no marker in the recording")
}

func run(ctx context.Context, bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, args...).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return "", fmt.Errorf("%s: %v %s", bin, err, strings.TrimSpace(string(ee.Stderr)))
		}
		return "", err
	}
	return Clean(string(out)), nil
}

// Clean turns a backend's output into one line of text: join lines, smooth whitespace, remove notes like
// [BLANK_AUDIO].
func Clean(s string) string {
	var parts []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || (strings.HasPrefix(l, "[") && strings.HasSuffix(l, "]")) {
			continue
		}
		parts = append(parts, l)
	}
	return strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
}
