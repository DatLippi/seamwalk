package ctl

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func start(t *testing.T, uidOf func(net.Conn) (int, bool)) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ctl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "s.sock")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go serve(ctx, path, func(_ context.Context, req Request, emit func(any) error) error { return emit("pong") }, uidOf)
	// The socket is ready only with 0600: between Listen and Chmod it exists already, and Call then refuses it.
	for i := 0; i < 100; i++ {
		if fi, err := os.Stat(path); err == nil && fi.Mode().Perm() == 0o600 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	return path
}

// The own account gets an answer, socket and folder belong to it only.
func TestOwnUserIsServedAndSocketIsPrivate(t *testing.T) {
	path := start(t, peerUID)
	raw, err := Call(path, Request{Cmd: "ping"}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var s string
	if json.Unmarshal(raw, &s) != nil || s != "pong" {
		t.Fatalf("answer %s", raw)
	}
	for p, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		fi, err := os.Stat(p)
		if err != nil || fi.Mode().Perm() != want {
			t.Fatalf("%s: %v %v", p, fi.Mode().Perm(), err)
		}
	}
}

// Another account (SO_PEERCRED) gets no answer, even if it can open the socket.
func TestOtherUserIsRefused(t *testing.T) {
	path := start(t, func(net.Conn) (int, bool) { return os.Getuid() + 1, true })
	if _, err := Call(path, Request{Cmd: "ping"}, time.Second); err == nil {
		t.Fatal("foreign account got an answer")
	}
}
