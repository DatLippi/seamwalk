// Package ctl is the control socket between the commands (`seamwalk status`, `send`, `dictation` …) and the
// running service. A request is a JSON line, the answer as well; `follow` delivers lines continuously until the
// command closes the connection. The socket lies in the user's runtime folder (0700) and is reachable only for
// that user.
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
	"syscall"
	"time"
)

// Request is a request to the service.
type Request struct {
	Cmd  string   `json:"command"`
	Args []string `json:"args,omitempty"`
	To   string   `json:"to,omitempty"`
}

// Response is an answer.
type Response struct {
	OK    bool            `json:"ok"`
	Error string          `json:"error,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}

// Handler answers a request. For continuous answers it calls emit several times and returns only when ctx ends.
type Handler func(ctx context.Context, req Request, emit func(any) error) error

// CheckPath checks whether the path is short enough for a Unix socket (limit of the system: about 108 bytes).
func CheckPath(path string) error {
	if len(path) > 100 {
		return fmt.Errorf("the path to the control socket is too long (%d bytes, at most 100) – choose a shorter folder for SEAMWALK_HOME or XDG_RUNTIME_DIR: %s", len(path), path)
	}
	return nil
}

// Serve listens on path until ctx ends. A stale socket (service crashed) is replaced; if a service is already
// running, an error comes back.
func Serve(ctx context.Context, path string, h Handler) error {
	return serve(ctx, path, h, peerUID)
}

func serve(ctx context.Context, path string, h Handler, uidOf func(net.Conn) (int, bool)) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// The folder belongs to this account only, even if it existed already: otherwise the socket is briefly reachable
	// for others between Listen and Chmod.
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("permissions of the runtime folder %s: %w", dir, err)
	}
	if c, err := net.DialTimeout("unix", path, 300*time.Millisecond); err == nil {
		c.Close()
		return fmt.Errorf("the seamwalk service is already running (%s)", path)
	}
	if err := CheckPath(path); err != nil {
		return err
	}
	os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		os.Remove(path)
		return fmt.Errorf("permissions of the control socket %s: %w", path, err)
	}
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
		go serveConn(ctx, c, h, uidOf)
	}
}

func serveConn(ctx context.Context, c net.Conn, h Handler, uidOf func(net.Conn) (int, bool)) {
	defer c.Close()
	if uid, ok := uidOf(c); !ok || uid != os.Getuid() { // only the own account controls the service, even if the file permissions are ever wrong
		return
	}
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
		enc.Encode(Response{Error: "unreadable request"})
		return
	}
	// If the command closes the connection, a continuous handler ends too.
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

// ErrNotRunning means: no service at the socket.
var ErrNotRunning = errors.New("the seamwalk service is not running – start it: systemctl --user enable --now seamwalk")

// Call sends a request and returns the first answer.
func Call(path string, req Request, timeout time.Duration) (json.RawMessage, error) {
	var out json.RawMessage
	err := Stream(context.Background(), path, req, timeout, func(d json.RawMessage) bool {
		out = d
		return false
	})
	return out, err
}

// Stream sends a request and hands every answer to f until f returns false or the service stops.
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
			return fmt.Errorf("the service does not answer: %w", err)
		}
		if r.Error != "" {
			return errors.New(r.Error)
		}
		if !f(r.Data) {
			return nil
		}
	}
}

// peerUID returns the account at the other end of a Unix socket (SO_PEERCRED).
func peerUID(c net.Conn) (int, bool) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, false
	}
	var cred *syscall.Ucred
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		cred, cerr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil || cerr != nil {
		return 0, false
	}
	return int(cred.Uid), true
}
