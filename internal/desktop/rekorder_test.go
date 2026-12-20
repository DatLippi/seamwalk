package desktop

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Hilfsprozess für TestRecorderEndsWithService: steht für den Dienst, startet den Rekorder und wartet, bis er stirbt.
func init() {
	wav := os.Getenv("SEAMWALK_TEST_REKORDER_DIENST")
	if wav == "" {
		return
	}
	if _, err := (cmdRecorder{bin: "pw-record"}).Start(context.Background(), wav); err != nil {
		os.Exit(3)
	}
	select {} // bis SIGKILL
}

// Stirbt der Dienst mitten in einer Aufnahme (Absturz, SIGKILL, ohne systemd-Unit gestartet), endet auch der Rekorder;
// das Mikrofon bleibt nicht offen.
func TestRecorderEndsWithService(t *testing.T) {
	dir := t.TempDir()
	fakeTool(t, dir, "pw-record", `echo $$ > "$1.pid"; exec sleep 600`+"\n")
	wav := filepath.Join(dir, "aufnahme.wav")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	svc := exec.Command(exe, "-test.run", "^$")
	svc.Env = append(os.Environ(), "SEAMWALK_TEST_REKORDER_DIENST="+wav)
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	pid := 0
	waitFor(t, "Rekorder gestartet", func() bool {
		b, _ := os.ReadFile(wav + ".pid")
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		return pid > 0
	})
	t.Cleanup(func() { syscall.Kill(pid, syscall.SIGKILL) })
	svc.Process.Signal(syscall.SIGKILL)
	svc.Wait()
	waitFor(t, "Rekorder beendet", func() bool { return !alive(pid) })
}

// alive sagt, ob pid noch läuft; ein Zombie (beendet, noch nicht abgeholt) zählt als beendet.
func alive(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	i := bytes.LastIndexByte(b, ')')
	return i < 0 || i+2 >= len(b) || b[i+2] != 'Z'
}

// waitFor fragt ok, bis es stimmt; scheitert erst nach langer Zeit, damit eine ausgelastete Maschine nicht kippt.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: nicht innerhalb von 20 s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
