package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/identity"
	"github.com/datlippi/seamwalk/internal/trust"
)

// `seamwalk entkoppeln` meldet einen Fehler, wenn nicht feststeht, dass der laufende Dienst die neue Liste übernommen
// hat (kein XDG_RUNTIME_DIR, oder der Steuer-Socket beantwortet `neuladen` nicht); läuft kein Dienst, ist alles gut.
// Vergessen ist der Nachbar in jedem Fall.
func TestUnpairReportsServiceThatDidNotReload(t *testing.T) {
	for _, mode := range []string{"ohne XDG_RUNTIME_DIR", "neuladen kommt nicht an", "kein Dienst"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			ida, err := identity.LoadOrCreate(filepath.Join(dir, "a"), "rechner-a")
			if err != nil {
				t.Fatal(err)
			}
			idb, err := identity.LoadOrCreate(filepath.Join(dir, "b"), "rechner-b")
			if err != nil {
				t.Fatal(err)
			}
			store, err := trust.Open(filepath.Join(dir, "a"))
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Add(trust.Peer{Name: "rechner-b", Fingerprint: idb.Fingerprint, Side: trust.Right, Addr: "127.0.0.1", Port: 1}); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "ohne XDG_RUNTIME_DIR":
				t.Setenv("SEAMWALK_HOME", "")
				os.Unsetenv("SEAMWALK_HOME")
				t.Setenv("XDG_RUNTIME_DIR", "")
				os.Unsetenv("XDG_RUNTIME_DIR")
			case "neuladen kommt nicht an":
				short, err := os.MkdirTemp("", "swk") // Unix-Socket-Pfade haben höchstens 108 Bytes
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.RemoveAll(short) })
				t.Setenv("SEAMWALK_HOME", short)
				run, _ := config.RuntimeDir()
				if err := os.MkdirAll(run, 0o700); err != nil {
					t.Fatal(err)
				}
				sock, _ := config.ControlSocket()
				ln, err := net.Listen("unix", sock)
				if err != nil {
					t.Fatal(err)
				}
				defer ln.Close()
				go func() { // ein Dienst, der hängt: nimmt an, liest, antwortet nicht
					for {
						c, err := ln.Accept()
						if err != nil {
							return
						}
						io.Copy(io.Discard, io.LimitReader(c, 1))
						c.Close()
					}
				}()
			case "kein Dienst":
				t.Setenv("SEAMWALK_HOME", dir)
			}
			p, _ := store.Get("rechner-b")
			e := &env{dir: filepath.Join(dir, "a"), cfg: config.Default("rechner-a"), id: ida, store: store}
			_, err = unpairPeer(context.Background(), e, p)
			var stale *staleService
			if got, want := errors.As(err, &stale), mode != "kein Dienst"; got != want {
				t.Fatalf("Fehler %v, erwartet: Dienst nicht sicher neu geladen = %v", err, want)
			}
			if _, still := store.Get("rechner-b"); still {
				t.Fatal("rechner-b ist noch gekoppelt")
			}
		})
	}
}
