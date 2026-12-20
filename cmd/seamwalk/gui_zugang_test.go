package main

// Tests zum Zugang von `seamwalk gui` zu einer laufenden Oberfläche: Der Dauer-Schlüssel aus gui.json verlässt den
// Prozess nie, ein fremdes Programm auf dem Port einer abgestürzten Oberfläche bekommt kein Fenster, und SIGHUP räumt
// gui.json auf.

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

// guiTestToken ist ein fester Testschlüssel (48 Hex-Zeichen), zur Laufzeit gebaut, damit kein Secret-Scanner ihn meldet.
var guiTestToken = strings.Repeat("0123456789abcdef", 3)

// foreignServer lauscht wie ein fremdes Programm auf 127.0.0.1, merkt sich jede Anfrage roh und antwortet mit answer
// (bekommt den Kopf X-Seamwalk-Beleg, falls einer kam).
func foreignServer(t *testing.T, answer func(beleg string) string) (addr string, seen func() string) {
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

// Ein fremdes Programm auf dem Port aus einer liegengebliebenen gui.json sieht den Dauer-Schlüssel nie und bekommt
// kein Fenster, gleich was es antwortet.
func TestFetchTicketNeverHandsKeyToForeignServer(t *testing.T) {
	answers := map[string]func(string) string{
		"Ticket ohne Beweis": func(string) string { return `{"ticket":"vom-fremden"}` },
		"Beleg als Beweis":   func(b string) string { return `{"ticket":"vom-fremden","beweis":"` + b + `"}` },
		"erfundener Beweis":  func(string) string { return `{"ticket":"vom-fremden","beweis":"` + strings.Repeat("0", 64) + `"}` },
		"Beweis zu anderem Schlüssel": func(string) string {
			return `{"ticket":"vom-fremden","beweis":"` + gui.ServerProof("anderer", strings.Repeat("ab", 32)) + `"}`
		},
	}
	for name, answer := range answers {
		addr, seen := foreignServer(t, answer)
		tk, err := fetchTicket(guiInfo{Addr: addr, Token: guiTestToken, PID: 1})
		if err == nil {
			t.Errorf("%s: fremder Server lieferte ein Ticket %q, `seamwalk gui` öffnete %s", name, tk, gui.URL(addr, tk))
		}
		if strings.Contains(seen(), guiTestToken) {
			t.Errorf("%s: Dauer-Schlüssel ging an den fremden Server:\n%s", name, seen())
		}
		if seen() == "" {
			t.Errorf("%s: keine Anfrage beim Server angekommen", name)
		}
	}
}

// Die eigene Oberfläche beweist sich und gibt ein Ticket, das einmal ein Fenster öffnet.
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
		t.Errorf("Ticket der eigenen Oberfläche: %d, erwartet 303", res.StatusCode)
	}
	if _, err := fetchTicket(guiInfo{Addr: addr, Token: "falsch"}); err == nil {
		t.Error("falscher Schlüssel bekam ein Ticket")
	}
}

// Hilfsprozess für TestSIGHUPRemovesGUIJSON: eine Oberfläche ohne Fenster mit dem Signal-Kontext von main.
func TestGUIHelperProcess(t *testing.T) {
	if os.Getenv("SEAMWALK_GUI_HELFER") != "1" {
		t.Skip("nur als Hilfsprozess")
	}
	ctx, stop := signalContext()
	defer stop()
	if err := runGUI(ctx, true, true, nil); err != nil {
		t.Fatal(err)
	}
}

// Schließt jemand das Terminal (SIGHUP), räumt die Oberfläche gui.json auf, statt einen Zeiger auf einen freien Port
// liegen zu lassen.
func TestSIGHUPRemovesGUIJSON(t *testing.T) {
	home := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestGUIHelperProcess$", "-test.count=1")
	cmd.Env = append(os.Environ(), "SEAMWALK_GUI_HELFER=1", "SEAMWALK_HOME="+home)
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
		t.Fatal("gui.json entstand nicht:", err)
	}
	cmd.Process.Signal(syscall.SIGHUP)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Oberfläche endete nach SIGHUP nicht")
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("gui.json liegt nach SIGHUP noch da")
	}
}

// Eine ältere Oberfläche löscht beim Beenden nicht die gui.json einer neueren, die sie inzwischen überschrieben hat.
func TestEndingGUIKeepsNewerGUIJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gui.json")
	mine := []byte(`{"adresse":"127.0.0.1:1","schluessel":"alt","pid":1}`)
	newer := []byte(`{"adresse":"127.0.0.1:2","schluessel":"neu","pid":2}`)
	os.WriteFile(path, newer, 0o600)
	removeIfUnchanged(path, mine)
	if _, err := os.Stat(path); err != nil {
		t.Fatal("gui.json der neueren Oberfläche gelöscht")
	}
	os.WriteFile(path, mine, 0o600)
	removeIfUnchanged(path, mine)
	if _, err := os.Stat(path); err == nil {
		t.Error("eigene gui.json blieb liegen")
	}
}
