// Package ctl ist der Steuer-Socket zwischen den Befehlen (`seamwalk status`, `senden`, `diktat` …) und dem
// laufenden Dienst. Eine Anfrage ist eine JSON-Zeile, die Antwort ebenso; `folgen` liefert fortlaufend Zeilen,
// bis der Befehl die Verbindung schließt. Der Socket liegt im Laufzeit-Ordner des Benutzers (0700) und ist nur
// für ihn erreichbar.
package ctl

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"
)

// Request ist eine Anfrage an den Dienst.
type Request struct {
	Cmd  string   `json:"befehl"`
	Args []string `json:"args,omitempty"`
	To   string   `json:"an,omitempty"`
}

// Response ist eine Antwort.
type Response struct {
	OK    bool            `json:"ok"`
	Error string          `json:"fehler,omitempty"`
	Data  json.RawMessage `json:"daten,omitempty"`
}

// Handler beantwortet eine Anfrage. Für fortlaufende Antworten ruft er emit mehrfach auf und kehrt erst zurück,
// wenn ctx endet.
type Handler func(ctx context.Context, req Request, emit func(any) error) error

// CheckPath prüft, ob der Pfad für einen Unix-Socket kurz genug ist (Grenze des Systems: etwa 108 Bytes).
func CheckPath(path string) error {
	if len(path) > 100 {
		return fmt.Errorf("der Pfad zum Steuer-Socket ist zu lang (%d Bytes, höchstens 100) – einen kürzeren Ordner für SEAMWALK_HOME bzw. XDG_RUNTIME_DIR wählen: %s", len(path), path)
	}
	return nil
}

// Serve lauscht auf path, bis ctx endet. Ein veralteter Socket (Dienst abgestürzt) wird ersetzt; läuft schon ein
// Dienst, kommt ein Fehler.
func Serve(ctx context.Context, path string, h Handler) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if c, err := net.DialTimeout("unix", path, 300*time.Millisecond); err == nil {
		c.Close()
		return fmt.Errorf("seamwalk-Dienst läuft schon (%s)", path)
	}
	if err := CheckPath(path); err != nil {
		return err
	}
	os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	os.Chmod(path, 0o600)
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	defer os.Remove(path)
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go serveConn(ctx, c, h)
	}
}

func serveConn(ctx context.Context, c net.Conn, h Handler) {
	defer c.Close()
	br := bufio.NewReader(c)
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	line, err := br.ReadBytes('\n')
	if err != nil {
		return
	}
	c.SetReadDeadline(time.Time{})
	var req Request
	enc := json.NewEncoder(c)
	if err := json.Unmarshal(line, &req); err != nil {
		enc.Encode(Response{Error: "unlesbare Anfrage"})
		return
	}
	// Schließt der Befehl die Verbindung, endet auch ein fortlaufender Handler.
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		br.ReadByte()
		cancel()
	}()
	sent := false
	emit := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		sent = true
		return enc.Encode(Response{OK: true, Data: b})
	}
	if err := h(cctx, req, emit); err != nil {
		enc.Encode(Response{Error: err.Error()})
		return
	}
	if !sent {
		enc.Encode(Response{OK: true})
	}
}

// ErrNotRunning heißt: kein Dienst am Socket.
var ErrNotRunning = errors.New("der seamwalk-Dienst läuft nicht – starten: systemctl --user enable --now seamwalk")

// Call schickt eine Anfrage und liefert die erste Antwort.
func Call(path string, req Request, timeout time.Duration) (json.RawMessage, error) {
	var out json.RawMessage
	err := Stream(context.Background(), path, req, timeout, func(d json.RawMessage) bool {
		out = d
		return false
	})
	return out, err
}

// Stream schickt eine Anfrage und gibt jede Antwort an f, bis f false liefert oder der Dienst aufhört.
func Stream(ctx context.Context, path string, req Request, timeout time.Duration, f func(json.RawMessage) bool) error {
	c, err := net.DialTimeout("unix", path, time.Second)
	if err != nil {
		return ErrNotRunning
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	if err := json.NewEncoder(c).Encode(req); err != nil {
		return err
	}
	dec := json.NewDecoder(bufio.NewReader(c))
	for {
		if timeout > 0 {
			c.SetReadDeadline(time.Now().Add(timeout))
		}
		var r Response
		if err := dec.Decode(&r); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("Dienst antwortet nicht: %w", err)
		}
		if r.Error != "" {
			return errors.New(r.Error)
		}
		if !f(r.Data) {
			return nil
		}
	}
}
