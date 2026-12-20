package node

// Tests zur Ablage empfangener Dateien: Namen ohne führenden Bindestrich, private Rechte unabhängig von der UMask,
// Teilname bis zum letzten Byte und Aufräumen abgebrochener Übertragungen beim Start.

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/trust"
)

// Wechseln sich Leerraum und Bindestriche am Anfang ab, bleibt trotzdem kein führender Bindestrich übrig.
func TestSafeNameNeverStartsWithDash(t *testing.T) {
	cases := map[string]string{
		"- --checkpoint-action=exec=sh x.sh": "checkpoint-action=exec=sh x.sh",
		"- -rf":                              "rf",
		" - - -x.txt":                        "x.txt",
		"-\t-\u00a0-y":                       "y",
		"- - -":                              "",
		"a-b.txt":                            "a-b.txt",
	}
	for in, want := range cases {
		if got := SafeName(in); got != want {
			t.Errorf("SafeName(%q) = %q, erwartet %q", in, got, want)
		}
	}
	// Alle Folgen aus Bindestrich, Leerzeichen, Tab und „x“ bis Länge 6.
	alpha := []string{"-", " ", "\t", "x"}
	var walk func(prefix string, depth int)
	walk = func(prefix string, depth int) {
		if got := SafeName(prefix); strings.HasPrefix(got, "-") {
			t.Fatalf("SafeName(%q) = %q beginnt mit Bindestrich", prefix, got)
		}
		if depth == 0 {
			return
		}
		for _, a := range alpha {
			walk(prefix+a, depth-1)
		}
	}
	walk("", 6)
}

// receiveVia schickt eine Datei an a.handleFile, als käme sie von b.
func receiveVia(t *testing.T, a *testNode, name string, body io.Reader, length int64) channel.Response {
	t.Helper()
	from, ok := a.n.store.Get("rechner-b")
	if !ok {
		t.Fatal("rechner-b ist bei rechner-a nicht gekoppelt")
	}
	r := &channel.Request{
		Header: channel.Header{Kind: "datei", Meta: map[string]string{"name": name}, Length: length},
		From:   from,
		Body:   body,
	}
	return a.n.handleFile(context.Background(), r)
}

func perm(t *testing.T, path string) os.FileMode {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

// Empfangsordner 0700 und Dateien 0600 auch ohne UMask=0077 der Unit (Start von Hand); ein eingestellter Ordner behält
// seine Rechte, ein fehlender eingestellter Ordner entsteht privat.
func TestReceivedFilesPrivateRegardlessOfUmask(t *testing.T) {
	old := syscall.Umask(0)
	t.Cleanup(func() { syscall.Umask(old) })
	home := t.TempDir()
	t.Setenv("HOME", home)
	// Eine ältere Fassung hat den eigenen Standardordner mit 0755 angelegt.
	stdDir := filepath.Join(home, "Downloads", "seamwalk")
	if err := os.MkdirAll(stdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	a := start(t, "rechner-a", true, nil, func(c *config.Config) { c.Downloads = "" })
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	resp := receiveVia(t, a, "geheim.txt", strings.NewReader("x"), 1)
	if resp.Err != nil {
		t.Fatal(resp.Err)
	}
	if got := perm(t, resp.Meta["pfad"]); got != 0o600 {
		t.Errorf("Datei im Standardordner %v, erwartet 0600", got)
	}
	if got := perm(t, stdDir); got != 0o700 {
		t.Errorf("Standardordner %v, erwartet 0700", got)
	}

	// Eingestellter, vorhandener Ordner des Nutzers: Rechte bleiben, die Datei ist trotzdem privat.
	own := filepath.Join(t.TempDir(), "eingang")
	if err := os.Mkdir(own, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default("rechner-a")
	cfg.Downloads = own
	if _, err := EnsureDownloadDir(cfg); err != nil {
		t.Fatal(err)
	}
	if got := perm(t, own); got != 0o755 {
		t.Errorf("eingestellter Ordner umgerechtet: %v", got)
	}
	a.n.cfg.Downloads = own
	resp = receiveVia(t, a, "auch-geheim.txt", strings.NewReader("y"), 1)
	if resp.Err != nil {
		t.Fatal(resp.Err)
	}
	if got := perm(t, resp.Meta["pfad"]); got != 0o600 {
		t.Errorf("Datei im eingestellten Ordner %v, erwartet 0600", got)
	}

	// Eingestellter, fehlender Ordner: entsteht mit 0700 (wie „Ordner öffnen“ in der Oberfläche).
	cfg.Downloads = filepath.Join(t.TempDir(), "neu", "eingang")
	dir, err := EnsureDownloadDir(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := perm(t, dir); got != 0o700 {
		t.Errorf("neu angelegter Ordner %v, erwartet 0700", got)
	}
}

// Während der Übertragung liegt die Datei unter einem Teilnamen; erst mit dem letzten Byte bekommt sie ihren Namen.
func TestFileArrivesUnderPartNameUntilComplete(t *testing.T) {
	a := start(t, "rechner-a", true, nil, nil)
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	pr, pw := io.Pipe()
	done := make(chan channel.Response, 1)
	go func() { done <- receiveVia(t, a, "archiv.tar", pr, 1000) }()
	// Write kehrt erst zurück, wenn handleFile gelesen hat – die Teildatei ist dann schon angelegt.
	if _, err := pw.Write([]byte(strings.Repeat("a", 400))); err != nil {
		t.Fatal(err)
	}
	dir := a.cfg.DownloadDir()
	if _, err := os.Stat(filepath.Join(dir, "archiv.tar")); err == nil {
		t.Fatal("halbe Datei liegt unter ihrem endgültigen Namen")
	}
	parts, _ := filepath.Glob(filepath.Join(dir, PartPrefix+"*"))
	if len(parts) != 1 {
		t.Fatalf("Teildateien während der Übertragung: %v", parts)
	}
	if got := perm(t, parts[0]); got != 0o600 {
		t.Errorf("Teildatei %v, erwartet 0600", got)
	}
	if _, err := pw.Write([]byte(strings.Repeat("b", 600))); err != nil {
		t.Fatal(err)
	}
	pw.Close()
	resp := <-done
	if resp.Err != nil {
		t.Fatal(resp.Err)
	}
	if resp.Meta["pfad"] != filepath.Join(dir, "archiv.tar") {
		t.Fatalf("abgelegt unter %s", resp.Meta["pfad"])
	}
	if data, err := os.ReadFile(resp.Meta["pfad"]); err != nil || len(data) != 1000 {
		t.Fatalf("fertige Datei: %d Bytes, %v", len(data), err)
	}
	if parts, _ := filepath.Glob(filepath.Join(dir, PartPrefix+"*")); len(parts) != 0 {
		t.Fatalf("Teildatei blieb liegen: %v", parts)
	}
	// Ein abgebrochener Empfang hinterlässt auch keine Teildatei.
	pr, pw = io.Pipe()
	go func() { done <- receiveVia(t, a, "abbruch.bin", pr, 1000) }()
	pw.Write([]byte("x"))
	pw.CloseWithError(io.ErrUnexpectedEOF)
	if resp := <-done; resp.Err == nil {
		t.Fatal("abgebrochene Datei angenommen")
	}
	if parts, _ := filepath.Glob(filepath.Join(dir, PartPrefix+"*")); len(parts) != 0 {
		t.Fatalf("Teildatei nach Abbruch: %v", parts)
	}
}

// Beim Start räumt der Dienst Teildateien eines abgebrochenen Laufs weg; eine, die ein anderer Prozess noch hält,
// bleibt, ebenso jede gewöhnliche Datei. Einen Teilnamen nimmt der Dienst von Nachbarn nicht an.
func TestStalePartsRemovedAtStart(t *testing.T) {
	var stale, held, normal string
	var holder *os.File
	a := start(t, "rechner-a", true, nil, func(c *config.Config) {
		if err := os.MkdirAll(c.Downloads, 0o700); err != nil {
			t.Fatal(err)
		}
		stale = filepath.Join(c.Downloads, PartPrefix+"123")
		held = filepath.Join(c.Downloads, PartPrefix+"456")
		normal = filepath.Join(c.Downloads, "fertig.txt")
		for _, p := range []string{stale, held, normal} {
			if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		f, err := os.Open(held)
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			t.Fatal(err)
		}
		holder = f
	})
	defer holder.Close()
	if _, err := os.Stat(stale); err == nil {
		t.Error("Teildatei eines abgebrochenen Laufs blieb liegen")
	}
	if _, err := os.Stat(held); err != nil {
		t.Error("gehaltene Teildatei gelöscht")
	}
	if _, err := os.Stat(normal); err != nil {
		t.Error("gewöhnliche Datei gelöscht")
	}
	b := start(t, "rechner-b", false, nil, nil)
	link(a, b, trust.Left)
	if resp := receiveVia(t, a, PartPrefix+"789", strings.NewReader("x"), 1); resp.Err == nil {
		t.Errorf("Teilname vom Nachbarn angenommen: %s", resp.Meta["pfad"])
	}
}
