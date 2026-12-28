package main

// Tests of how `seamwalk gui` reaches a running interface: the permanent key from gui.json never leaves the process,
// a foreign program on the port of a crashed interface gets no window, and SIGHUP cleans up gui.json.

import (
	"bufio"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/gui"
)

// guiTestToken is a fixed test key (48 hex characters), built at run time so that no secret scanner reports it.
var guiTestToken = strings.Repeat("0123456789abcdef", 3)

// foreignServer listens like a foreign program on 127.0.0.1, keeps every request raw and answers with answer
// (which gets the header X-Seamwalk-Proof, if one came).
func foreignServer(t *testing.T, answer func(proof string) string) (addr string, seen func() string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var mu sync.Mutex
	var raw strings.Builder
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				c.SetDeadline(time.Now().Add(3 * time.Second))
				req, err := http.ReadRequest(bufio.NewReader(c))
				if err != nil {
					return
				}
				var b strings.Builder
				req.Write(&b)
				mu.Lock()
				raw.WriteString(b.String())
				mu.Unlock()
				body := answer(req.Header.Get(gui.ProofHeader))
				c.Write([]byte("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nConnection: close\r\n\r\n" + body))
			}(c)
		}
	}()
	return ln.Addr().String(), func() string { mu.Lock(); defer mu.Unlock(); return raw.String() }
}

// A foreign program on the port from a gui.json left behind never sees the permanent key and gets no window, whatever
// it answers.
func TestFetchTicketNeverHandsKeyToForeignServer(t *testing.T) {
	answers := map[string]func(string) string{
		"ticket without proof": func(string) string { return `{"ticket":"from-stranger"}` },
		"own proof echoed":     func(b string) string { return `{"ticket":"from-stranger","proof":"` + b + `"}` },
		"made-up proof":        func(string) string { return `{"ticket":"from-stranger","proof":"` + strings.Repeat("0", 64) + `"}` },
		"proof for another key": func(string) string {
			return `{"ticket":"from-stranger","proof":"` + gui.ServerProof("other", strings.Repeat("ab", 32)) + `"}`
		},
	}
	for name, answer := range answers {
		addr, seen := foreignServer(t, answer)
		tk, err := fetchTicket(guiInfo{Addr: addr, Token: guiTestToken, PID: 1})
		if err == nil {
			t.Errorf("%s: foreign server delivered a ticket %q, `seamwalk gui` opened %s", name, tk, gui.URL(addr, tk))
		}
		if strings.Contains(seen(), guiTestToken) {
			t.Errorf("%s: permanent key went to the foreign server:\n%s", name, seen())
		}
		if seen() == "" {
			t.Errorf("%s: no request reached the server", name)
		}
	}
}

// The own interface proves itself and gives a ticket that opens a window once.
func TestFetchTicketFromOwnServer(t *testing.T) {
	ts := httptest.NewUnstartedServer(nil)
	addr := ts.Listener.Addr().String()
	ts.Config.Handler = gui.New(&guiBackend{}, guiTestToken, addr, t.TempDir()).Handler()
	ts.Start()
	defer ts.Close()
	tk, err := fetchTicket(guiInfo{Addr: addr, Token: guiTestToken})
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Get(gui.URL(addr, tk))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther {
		t.Errorf("ticket of the own interface: %d, want 303", res.StatusCode)
	}
	if _, err := fetchTicket(guiInfo{Addr: addr, Token: "wrong"}); err == nil {
		t.Error("wrong key got a ticket")
	}
}

// Helper process for TestSIGHUPRemovesGUIJSON: an interface without a window, with the signal context of main.
func TestGUIHelperProcess(t *testing.T) {
	if os.Getenv("SEAMWALK_GUI_HELPER") != "1" {
		t.Skip("only as a helper process")
	}
	ctx, stop := signalContext()
	defer stop()
	if err := runGUI(ctx, true, true, nil); err != nil {
		t.Fatal(err)
	}
}

// When someone closes the terminal (SIGHUP), the interface cleans up gui.json instead of leaving a pointer to a free
// port behind.
func TestSIGHUPRemovesGUIJSON(t *testing.T) {
	home := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestGUIHelperProcess$", "-test.count=1")
	cmd.Env = append(os.Environ(), "SEAMWALK_GUI_HELPER=1", "SEAMWALK_HOME="+home)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	path := filepath.Join(home, "run", "gui.json")
	for i := 0; i < 200; i++ {
		if b, err := os.ReadFile(path); err == nil && json.Valid(b) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("gui.json was not created:", err)
	}
	cmd.Process.Signal(syscall.SIGHUP)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("interface did not end after SIGHUP")
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("gui.json still there after SIGHUP")
	}
}

// An older interface does not delete, on exit, the gui.json of a newer one that has overwritten it in the meantime.
func TestEndingGUIKeepsNewerGUIJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gui.json")
	mine := []byte(`{"address":"127.0.0.1:1","key":"old","pid":1}`)
	newer := []byte(`{"address":"127.0.0.1:2","key":"new","pid":2}`)
	os.WriteFile(path, newer, 0o600)
	removeIfUnchanged(path, mine)
	if _, err := os.Stat(path); err != nil {
		t.Fatal("gui.json of the newer interface deleted")
	}
	os.WriteFile(path, mine, 0o600)
	removeIfUnchanged(path, mine)
	if _, err := os.Stat(path); err == nil {
		t.Error("own gui.json stayed behind")
	}
}
