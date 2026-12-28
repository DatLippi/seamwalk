// Interface: dictation, lock, edges, settings, service, check.

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/ctl"
	"github.com/datlippi/seamwalk/internal/gui"
	"github.com/datlippi/seamwalk/internal/node"
)

// ---- Controls ----

func (b *guiBackend) ToggleDictation(ctx context.Context) (string, error) {
	if !daemonRunning() {
		return "", errNoDaemon
	}
	var r node.DictationResult
	if err := callDaemon(ctl.Request{Cmd: "dictation"}, 5*time.Minute, &r); err != nil {
		return "", err
	}
	switch {
	case r.Phase == node.DictRecording:
		return "recording (mic: " + micWord(r.Mic) + ") – press again to stop", nil
	case r.Text != "":
		msg := fmt.Sprintf("%s: %q (transcribed on %s)", dictatedWord(r), r.Text, r.Server)
		if r.Note != "" {
			msg += " – " + r.Note
		}
		return msg, nil
	case r.Note != "":
		return r.Note, nil
	}
	return "recording stopped", nil
}

func (b *guiBackend) Lock(ctx context.Context) ([]string, []string, error) {
	if !daemonRunning() {
		return nil, nil, errNoDaemon
	}
	var r map[string][]string
	if err := callDaemon(ctl.Request{Cmd: "lock"}, 15*time.Second, &r); err != nil {
		return nil, nil, err
	}
	return r["locked"], r["failed"], nil
}

func (b *guiBackend) AskMouse(context.Context) error {
	if !daemonRunning() {
		return errNoDaemon
	}
	return callDaemon(ctlReq("mouse"), 3*time.Second, nil)
}

func (b *guiBackend) SetPeerEdge(_ context.Context, name, what string) error {
	return setPeerEdgeQuiet(name, what)
}

func (b *guiBackend) SetEdge(ctx context.Context, what string) error {
	switch what {
	case config.EdgeSeamless, config.EdgeHold, config.EdgeToggle:
		e, err := load()
		if err != nil {
			return err
		}
		e.cfg.Edge = what
		if err := config.Save(e.dir, e.cfg); err != nil {
			return err
		}
	case "press", "release", "switch":
	default:
		return fmt.Errorf("unknown edge mode %q", what)
	}
	if !daemonRunning() {
		if what == "press" || what == "release" || what == "switch" {
			return errNoDaemon
		}
		return nil // saved; applies at the next start
	}
	if err := callDaemon(ctl.Request{Cmd: "edge", Args: []string{what}}, 5*time.Second, nil); err != nil {
		return err
	}
	if what == "switch" { // "switch" from seamless turns to toggle; that stays across the restart
		var st node.Status
		callDaemon(ctlReq("status"), 2*time.Second, &st)
		if e, err := load(); err == nil && st.Edge != "" && e.cfg.Edge != st.Edge {
			e.cfg.Edge = st.Edge
			config.Save(e.dir, e.cfg)
		}
	}
	return nil
}

func (b *guiBackend) Settings() (config.Config, error) {
	e, err := load()
	if err != nil {
		return config.Config{}, err
	}
	return e.cfg, nil
}

func (b *guiBackend) SaveSettings(c config.Config) error {
	e, err := load()
	if err != nil {
		return err
	}
	c.Name = e.cfg.Name // the name is in the certificate; changing it would mean pairing again
	c.Edge = e.cfg.Edge // the overview switches the edge mode at once; an old copy of the page does not overwrite it
	return config.Save(e.dir, c)
}

func (b *guiBackend) Service(ctx context.Context, action string) error {
	var args []string
	switch action {
	case "start", "stop", "restart":
		args = []string{"--user", action, "seamwalk.service"}
	case "enable":
		args = []string{"--user", "enable", "--now", "seamwalk.service"}
	default:
		return fmt.Errorf("unknown action %q", action)
	}
	out, err := exec.CommandContext(ctx, "systemctl", args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if strings.Contains(msg, "not found") || strings.Contains(msg, "does not exist") {
			return errors.New("the service unit is not set up – in a terminal: `seamwalk setup --service`")
		}
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

// Check runs `seamwalk check` and reads the lines: the check exists in one place only.
func (b *guiBackend) Check(ctx context.Context) ([]gui.CheckLine, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, exe, "check")
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	out, _ := cmd.Output() // exit code 1 means "items open", the lines are there anyway
	return parseCheck(string(out)), nil
}

func parseCheck(out string) []gui.CheckLine {
	var lines []gui.CheckLine
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		l := strings.TrimRight(sc.Text(), " ")
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		// "→ …" is the fix for the line above it.
		if f, ok := strings.CutPrefix(t, "→ "); ok && len(lines) > 0 {
			lines[len(lines)-1].Fix = f
			continue
		}
		kind := "head"
		switch {
		case strings.HasPrefix(t, "✓ "):
			kind, t = "ok", strings.TrimPrefix(t, "✓ ")
		case strings.HasPrefix(t, "✗ "):
			kind, t = "error", strings.TrimPrefix(t, "✗ ")
		case strings.HasPrefix(t, "! "):
			kind, t = "note", strings.TrimPrefix(t, "! ")
		case strings.HasPrefix(t, "· "):
			kind, t = "info", strings.TrimPrefix(t, "· ")
		}
		lines = append(lines, gui.CheckLine{Kind: kind, Text: t})
	}
	// The page already shows the closing line ("all ready", "1 item open") as a badge at the top.
	if n := len(lines); n > 0 && lines[n-1].Kind == "head" {
		lines = lines[:n-1]
	}
	return lines
}
