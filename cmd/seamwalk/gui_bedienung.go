// Oberfläche: Diktat, Sperre, Kanten, Einstellungen, Dienst, Prüfung.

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

	"github.com/lippistudio/seamwalk/internal/config"
	"github.com/lippistudio/seamwalk/internal/ctl"
	"github.com/lippistudio/seamwalk/internal/gui"
	"github.com/lippistudio/seamwalk/internal/node"
)

// ---- Bedienung ----

func (b *guiBackend) ToggleDictation(ctx context.Context) (string, error) {
	if !daemonRunning() {
		return "", errNoDaemon
	}
	var r node.DictationResult
	if err := callDaemon(ctl.Request{Cmd: "diktat"}, 5*time.Minute, &r); err != nil {
		return "", err
	}
	switch {
	case r.Phase == node.DictRecording:
		return "Aufnahme läuft (Mikro: " + micWord(r.Mic) + ") – noch einmal drücken zum Beenden", nil
	case r.Text != "":
		msg := fmt.Sprintf("eingefügt: %q (transkribiert auf %s)", r.Text, r.Server)
		if r.Note != "" {
			msg += " – " + r.Note
		}
		return msg, nil
	case r.Note != "":
		return r.Note, nil
	}
	return "Aufnahme beendet", nil
}

func (b *guiBackend) Lock(ctx context.Context) ([]string, []string, error) {
	if !daemonRunning() {
		return nil, nil, errNoDaemon
	}
	var r map[string][]string
	if err := callDaemon(ctl.Request{Cmd: "sperren"}, 15*time.Second, &r); err != nil {
		return nil, nil, err
	}
	return r["gesperrt"], r["fehlgeschlagen"], nil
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
	case "druecken", "loslassen", "wechseln":
	default:
		return fmt.Errorf("unbekannter Kantenmodus %q", what)
	}
	if !daemonRunning() {
		if what == "druecken" || what == "loslassen" || what == "wechseln" {
			return errNoDaemon
		}
		return nil // gespeichert; gilt beim nächsten Start
	}
	if err := callDaemon(ctl.Request{Cmd: "kante", Args: []string{what}}, 5*time.Second, nil); err != nil {
		return err
	}
	if what == "wechseln" { // „wechseln“ aus nahtlos schaltet auf umschalten; das bleibt über den Neustart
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
	c.Name = e.cfg.Name // der Name steckt im Zertifikat; ihn zu ändern hieße neu koppeln
	c.Edge = e.cfg.Edge // den Kantenmodus schaltet die Übersicht sofort; ein alter Stand der Seite überschreibt ihn nicht
	return config.Save(e.dir, c)
}

func (b *guiBackend) Service(ctx context.Context, action string) error {
	var args []string
	switch action {
	case "start", "stop", "restart":
		args = []string{"--user", action, "seamwalk.service"}
	case "aktivieren":
		args = []string{"--user", "enable", "--now", "seamwalk.service"}
	default:
		return fmt.Errorf("unbekannte Aktion %q", action)
	}
	out, err := exec.CommandContext(ctx, "systemctl", args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if strings.Contains(msg, "not found") || strings.Contains(msg, "does not exist") {
			return errors.New("die Dienst-Einheit ist nicht eingerichtet – im Terminal `seamwalk einrichten --dienst`")
		}
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

// Check lässt `seamwalk pruefen` laufen und liest die Zeilen: Die Prüfung gibt es nur an einer Stelle.
func (b *guiBackend) Check(ctx context.Context) ([]gui.CheckLine, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, exe, "pruefen")
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	out, _ := cmd.Output() // Ausgang 1 heißt „Punkte offen“, die Zeilen stehen trotzdem da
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
		kind := "kopf"
		switch {
		case strings.HasPrefix(t, "✓ "):
			kind, t = "ok", strings.TrimPrefix(t, "✓ ")
		case strings.HasPrefix(t, "✗ "):
			kind, t = "fehler", strings.TrimPrefix(t, "✗ ")
		case strings.HasPrefix(t, "! "):
			kind, t = "hinweis", strings.TrimPrefix(t, "! ")
		case strings.HasPrefix(t, "· "):
			kind, t = "info", strings.TrimPrefix(t, "· ")
		}
		lines = append(lines, gui.CheckLine{Kind: kind, Text: t})
	}
	// Die Schlusszeile („alles bereit“, „1 Punkt offen“) zeigt die Seite schon oben als Schild.
	if n := len(lines); n > 0 && lines[n-1].Kind == "kopf" {
		lines = lines[:n-1]
	}
	return lines
}
