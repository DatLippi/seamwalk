package node

// Tests for storing received files: names without a leading dash, private permissions regardless of the UMask, a part
// name until the last byte, and cleaning up aborted transfers at start.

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

// If whitespace and dashes alternate at the start, still no leading dash is left.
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
			t.Errorf("SafeName(%q) = %q, want %q", in, got, want)
		}
	}
	// All sequences of dash, space, tab and „x“ up to length 6.
	alpha := []string{"-", " ", "\t", "x"}
	var walk func(prefix string, depth int)
	walk = func(prefix string, depth int) {
		if got := SafeName(prefix); strings.HasPrefix(got, "-") {
			t.Fatalf("SafeName(%q) = %q starts with a dash", prefix, got)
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

// receiveVia sends a file to a.handleFile as if it came from b.
func receiveVia(t *testing.T, a *testNode, name string, body io.Reader, length int64) channel.Response {
	t.Helper()
	from, ok := a.n.store.Get("machine-b")
	if !ok {
		t.Fatal("machine-b is not paired at machine-a")
	}
	r := &channel.Request{
		Header: channel.Header{Kind: "file", Meta: map[string]string{"name": name}, Length: length},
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

// Receive folder 0700 and files 0600 even without UMask=0077 of the unit (started by hand); a configured folder keeps
// its permissions, a missing configured folder is created private.
func TestReceivedFilesPrivateRegardlessOfUmask(t *testing.T) {
	old := syscall.Umask(0)
	t.Cleanup(func() { syscall.Umask(old) })
	home := t.TempDir()
	t.Setenv("HOME", home)
	// An older version created the own default folder with 0755.
	stdDir := filepath.Join(home, "Downloads", "seamwalk")
	if err := os.MkdirAll(stdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	a := start(t, "machine-a", true, nil, func(c *config.Config) { c.Downloads = "" })
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	resp := receiveVia(t, a, "secret.txt", strings.NewReader("x"), 1)
	if resp.Err != nil {
		t.Fatal(resp.Err)
	}
	if got := perm(t, resp.Meta["path"]); got != 0o600 {
		t.Errorf("file in the default folder %v, want 0600", got)
	}
	if got := perm(t, stdDir); got != 0o700 {
		t.Errorf("default folder %v, want 0700", got)
	}

	// Configured, existing folder of the user: permissions stay, the file is private anyway.
	own := filepath.Join(t.TempDir(), "inbox")
	if err := os.Mkdir(own, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default("machine-a")
	cfg.Downloads = own
	if _, err := EnsureDownloadDir(cfg); err != nil {
		t.Fatal(err)
	}
	if got := perm(t, own); got != 0o755 {
		t.Errorf("configured folder had its permissions changed: %v", got)
	}
	a.n.cfg.Downloads = own
	resp = receiveVia(t, a, "also-secret.txt", strings.NewReader("y"), 1)
	if resp.Err != nil {
		t.Fatal(resp.Err)
	}
	if got := perm(t, resp.Meta["path"]); got != 0o600 {
		t.Errorf("file in the configured folder %v, want 0600", got)
	}

	// Configured, missing folder: created with 0700 (like „Open folder“ in the interface).
	cfg.Downloads = filepath.Join(t.TempDir(), "new", "inbox")
	dir, err := EnsureDownloadDir(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := perm(t, dir); got != 0o700 {
		t.Errorf("newly created folder %v, want 0700", got)
	}
}

// During the transfer the file sits under a part name; only with the last byte does it get its name.
func TestFileArrivesUnderPartNameUntilComplete(t *testing.T) {
	a := start(t, "machine-a", true, nil, nil)
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	pr, pw := io.Pipe()
	done := make(chan channel.Response, 1)
	go func() { done <- receiveVia(t, a, "archive.tar", pr, 1000) }()
	// Write returns only once handleFile has read – the part file is created by then.
	if _, err := pw.Write([]byte(strings.Repeat("a", 400))); err != nil {
		t.Fatal(err)
	}
	dir := a.cfg.DownloadDir()
	if _, err := os.Stat(filepath.Join(dir, "archive.tar")); err == nil {
		t.Fatal("half a file sits under its final name")
	}
	parts, _ := filepath.Glob(filepath.Join(dir, PartPrefix+"*"))
	if len(parts) != 1 {
		t.Fatalf("part files during the transfer: %v", parts)
	}
	if got := perm(t, parts[0]); got != 0o600 {
		t.Errorf("part file %v, want 0600", got)
	}
	if _, err := pw.Write([]byte(strings.Repeat("b", 600))); err != nil {
		t.Fatal(err)
	}
	pw.Close()
	resp := <-done
	if resp.Err != nil {
		t.Fatal(resp.Err)
	}
	if resp.Meta["path"] != filepath.Join(dir, "archive.tar") {
		t.Fatalf("stored at %s", resp.Meta["path"])
	}
	if data, err := os.ReadFile(resp.Meta["path"]); err != nil || len(data) != 1000 {
		t.Fatalf("finished file: %d bytes, %v", len(data), err)
	}
	if parts, _ := filepath.Glob(filepath.Join(dir, PartPrefix+"*")); len(parts) != 0 {
		t.Fatalf("part file was left behind: %v", parts)
	}
	// An aborted receipt leaves no part file either.
	pr, pw = io.Pipe()
	go func() { done <- receiveVia(t, a, "aborted.bin", pr, 1000) }()
	pw.Write([]byte("x"))
	pw.CloseWithError(io.ErrUnexpectedEOF)
	if resp := <-done; resp.Err == nil {
		t.Fatal("aborted file accepted")
	}
	if parts, _ := filepath.Glob(filepath.Join(dir, PartPrefix+"*")); len(parts) != 0 {
		t.Fatalf("part file after abort: %v", parts)
	}
}

// At start the service clears part files of an aborted run; one that another process still holds stays, as does any
// ordinary file. The service does not take a part name from neighbors.
func TestStalePartsRemovedAtStart(t *testing.T) {
	var stale, held, normal string
	var holder *os.File
	a := start(t, "machine-a", true, nil, func(c *config.Config) {
		if err := os.MkdirAll(c.Downloads, 0o700); err != nil {
			t.Fatal(err)
		}
		stale = filepath.Join(c.Downloads, PartPrefix+"123")
		held = filepath.Join(c.Downloads, PartPrefix+"456")
		normal = filepath.Join(c.Downloads, "done.txt")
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
		t.Error("part file of an aborted run was left behind")
	}
	if _, err := os.Stat(held); err != nil {
		t.Error("held part file deleted")
	}
	if _, err := os.Stat(normal); err != nil {
		t.Error("ordinary file deleted")
	}
	b := start(t, "machine-b", false, nil, nil)
	link(a, b, trust.Left)
	if resp := receiveVia(t, a, PartPrefix+"789", strings.NewReader("x"), 1); resp.Err == nil {
		t.Errorf("part name from a neighbor accepted: %s", resp.Meta["path"])
	}
}
