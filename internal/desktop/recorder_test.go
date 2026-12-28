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

// Helper process for TestRecorderEndsWithService: stands in for the service, starts the recorder and waits until it dies.
func init() {
	wav := os.Getenv("SEAMWALK_TEST_RECORDER_SERVICE")
	if wav == "" {
		return
	}
	if _, err := (cmdRecorder{bin: "pw-record"}).Start(context.Background(), wav); err != nil {
		os.Exit(3)
	}
	select {} // until SIGKILL
}

// If the service dies in the middle of a recording (crash, SIGKILL, started without a systemd unit), the recorder
// ends too; the microphone does not stay open.
func TestRecorderEndsWithService(t *testing.T) {
	dir := t.TempDir()
	fakeTool(t, dir, "pw-record", `echo $$ > "$1.pid"; exec sleep 600`+"\n")
	wav := filepath.Join(dir, "recording.wav")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	svc := exec.Command(exe, "-test.run", "^$")
	svc.Env = append(os.Environ(), "SEAMWALK_TEST_RECORDER_SERVICE="+wav)
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	pid := 0
	waitFor(t, "recorder started", func() bool {
		b, _ := os.ReadFile(wav + ".pid")
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		return pid > 0
	})
	t.Cleanup(func() { syscall.Kill(pid, syscall.SIGKILL) })
	svc.Process.Signal(syscall.SIGKILL)
	svc.Wait()
	waitFor(t, "recorder ended", func() bool { return !alive(pid) })
}

// alive says whether pid still runs; a zombie (ended, not yet reaped) counts as ended.
func alive(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	i := bytes.LastIndexByte(b, ')')
	return i < 0 || i+2 >= len(b) || b[i+2] != 'Z'
}

// waitFor polls ok until it holds; it fails only after a long time, so a busy machine does not tip it over.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within 20 s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
