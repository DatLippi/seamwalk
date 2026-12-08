// Package dictation wandelt Sprache in Text. Ein Backend bekommt eine WAV-Datei und liefert Text.
//
// whisper.cpp ist der Standard (Open Source, läuft auf dem Transkriptions-Rechner, bei Bedarf mit GPU);
// Superwhisper ist ein Zusatz-Adapter für alle, die es schon nutzen. Fake liest eine Marke aus der WAV-Datei
// und ist für Tests und die Vorführung.
package dictation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/lippistudio/seamwalk/internal/desktop"
)

// Timeout ist die längste Transkription.
const Timeout = 120 * time.Second

// MaxRecording ist die längste Aufnahme. Danach beendet seamwalk sie selbst; was bis dahin aufgenommen ist,
// wird beim nächsten Druck wie gewohnt transkribiert (MaxWAV lässt nur so viel zu).
const MaxRecording = 10*time.Minute - 5*time.Second

// MaxWAV ist die größte angenommene Aufnahme: zehn Minuten 16 kHz mono 16 bit plus Kopf.
const MaxWAV = 10*60*16000*2 + 4096

// Backend transkribiert eine WAV-Datei.
type Backend interface {
	Name() string
	Transcribe(ctx context.Context, wavPath string) (string, error)
}

// Options wählen und konfigurieren ein Backend.
type Options struct {
	Kind     string // whisper, superwhisper, fake
	Model    string // whisper.cpp-Modell (ggml-*.bin)
	Lang     string
	LookPath func(string) (string, error)
}

// New baut das Backend; ein fehlendes Werkzeug oder Modell ist ein Fehler mit Hinweis.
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
			return nil, errors.New("whisper.cpp fehlt (Programm whisper-cli) – installieren oder in config.json ein anderes Backend wählen")
		}
		if o.Model == "" {
			return nil, errors.New("kein whisper.cpp-Modell eingestellt (diktat.modell in config.json, z. B. ggml-base.bin)")
		}
		if _, err := os.Stat(o.Model); err != nil {
			return nil, fmt.Errorf("whisper.cpp-Modell nicht gefunden: %s", o.Model)
		}
		return &Whisper{Bin: bin, Model: o.Model, Lang: o.Lang}, nil
	case "superwhisper":
		p, err := o.LookPath("superwhisper")
		if err != nil {
			return nil, errors.New("superwhisper fehlt")
		}
		return &Superwhisper{Bin: p}, nil
	case "fake":
		return Fake{}, nil
	}
	return nil, fmt.Errorf("unbekanntes Diktat-Backend %q (whisper, superwhisper, fake)", o.Kind)
}

// Whisper ruft whisper.cpp auf.
type Whisper struct{ Bin, Model, Lang string }

func (Whisper) Name() string { return "whisper.cpp" }

// Args liefert die Argumente für whisper-cli.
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

// Superwhisper ruft `superwhisper transcribe DATEI` auf.
type Superwhisper struct{ Bin string }

func (Superwhisper) Name() string { return "superwhisper" }

func (s Superwhisper) Transcribe(ctx context.Context, wav string) (string, error) {
	return run(ctx, s.Bin, "transcribe", wav)
}

// Fake liefert die Marke aus einer Fake-WAV-Datei.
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
	return "", errors.New("Fake-Backend: keine Marke in der Aufnahme")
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

// Clean macht aus der Ausgabe eines Backends eine Zeile Text: Zeilen zusammenziehen, Leerraum glätten,
// Hinweise wie [BLANK_AUDIO] entfernen.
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
