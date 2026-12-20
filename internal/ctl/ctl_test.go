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
	// Bereit ist der Socket erst mit 0600: zwischen Listen und Chmod gibt es ihn schon, und Call lehnt ihn dann ab.
	for i := 0; i < 100; i++ {
		if fi, err := os.Stat(path); err == nil && fi.Mode().Perm() == 0o600 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	return path
}

// Das eigene Konto bekommt eine Antwort, Socket und Ordner gehören nur ihm.
func TestOwnUserIsServedAndSocketIsPrivate(t *testing.T) {
	path := start(t, peerUID)
	raw, err := Call(path, Request{Cmd: "ping"}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var s string
	if json.Unmarshal(raw, &s) != nil || s != "pong" {
		t.Fatalf("Antwort %s", raw)
	}
	for p, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		fi, err := os.Stat(p)
		if err != nil || fi.Mode().Perm() != want {
			t.Fatalf("%s: %v %v", p, fi.Mode().Perm(), err)
		}
	}
}

// Ein anderes Konto (SO_PEERCRED) bekommt keine Antwort, auch wenn es den Socket öffnen kann.
func TestOtherUserIsRefused(t *testing.T) {
	path := start(t, func(net.Conn) (int, bool) { return os.Getuid() + 1, true })
	if _, err := Call(path, Request{Cmd: "ping"}, time.Second); err == nil {
		t.Fatal("fremdes Konto bekam eine Antwort")
	}
}
