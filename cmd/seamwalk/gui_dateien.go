// Oberfläche: Dateien senden und empfangen. Die Liste der empfangenen Dateien lässt Teildateien laufender Empfänge
// (node.PartPrefix) weg; „Ordner öffnen“ legt den Zielordner wie der Dienst über node.EnsureDownloadDir an.

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"sort"
	"strings"
	"syscall"

	"github.com/datlippi/seamwalk/internal/ctl"
	"github.com/datlippi/seamwalk/internal/gui"
	"github.com/datlippi/seamwalk/internal/node"
)

// ---- Dateien ----

func (b *guiBackend) Send(ctx context.Context, path, name, to string) (gui.Sent, error) {
	e, err := load()
	if err != nil {
		return gui.Sent{}, err
	}
	if len(e.store.List()) == 0 {
		return gui.Sent{}, errors.New("noch kein Rechner gekoppelt – zuerst koppeln")
	}
	var r node.SendResult
	if daemonRunning() {
		var res []node.SendResult
		if err := callDaemon(ctl.Request{Cmd: "senden", Args: []string{path}, To: to}, 0, &res); err != nil {
			return gui.Sent{}, err
		}
		if len(res) == 0 {
			return gui.Sent{}, errors.New("keine Antwort vom Dienst")
		}
		r = res[0]
	} else {
		n, err := node.New(node.Options{Cfg: e.cfg, ID: e.id, Store: e.store})
		if err != nil {
			return gui.Sent{}, err
		}
		if r, err = n.SendFile(ctx, path, to); err != nil {
			return gui.Sent{}, err
		}
	}
	return gui.Sent{File: name, To: r.To, Bytes: r.Bytes, Ms: r.Took.Milliseconds()}, nil
}

func (b *guiBackend) Received() ([]gui.Received, error) {
	e, err := load()
	if err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(e.cfg.DownloadDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []gui.Received
	for _, en := range ents {
		info, err := en.Info()
		if err != nil || !info.Mode().IsRegular() || strings.HasPrefix(en.Name(), node.PartPrefix) {
			continue // Ordner, Verweise und Dateien, die gerade noch ankommen
		}
		out = append(out, gui.Received{Name: en.Name(), Bytes: info.Size(), Time: info.ModTime().Unix()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time > out[j].Time })
	if len(out) > 30 {
		out = out[:30]
	}
	return out, nil
}

func (b *guiBackend) OpenFolder() error {
	e, err := load()
	if err != nil {
		return err
	}
	dir, err := node.EnsureDownloadDir(e.cfg)
	if err != nil {
		return err
	}
	p, err := exec.LookPath("xdg-open")
	if err != nil {
		return errors.New("xdg-open fehlt – der Ordner liegt in " + dir)
	}
	c := exec.Command(p, dir)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}
