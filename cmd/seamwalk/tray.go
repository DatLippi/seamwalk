// Command tray: icon in the system tray.

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/datlippi/seamwalk/internal/desktop"
	"github.com/datlippi/seamwalk/internal/gui"
	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/node"
	"github.com/datlippi/seamwalk/internal/tray"
)

// ---- Command tray ----

func cmdTray(ctx context.Context, args []string) error {
	fs := newFlags("tray", "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	// "Quit" in the menu ends the tray and its interface server; the unit restarts only on failure, so it stays off
	// until the next login or "systemctl --user start seamwalk-tray".
	ctx, quit := context.WithCancel(ctx)
	defer quit()
	return runGUI(ctx, true, true, func(open func() error) {
		go runTray(ctx, open, quit)
	})
}

// notify shows a desktop notification (notify-send) if there is one. The text often comes from the service or a
// neighbor (transcript, error text): desktop.NotifyArgs cleans it, escapes markup and ends the options.
func notify(title, body string) {
	if p, err := exec.LookPath("notify-send"); err == nil {
		exec.Command(p, desktop.NotifyArgs(title, body)...).Run()
	}
}

// runTray keeps the icon in the system tray up to date with the service.
func runTray(ctx context.Context, open func() error, quit func()) {
	be := &guiBackend{}
	var cur gui.State
	var mu sync.Mutex
	menu := func() []tray.Item {
		mu.Lock()
		s := cur
		mu.Unlock()
		return trayMenu(s, open, quit, be)
	}
	tr, err := tray.Start(ctx, tray.Options{Title: "seamwalk", OnActivate: func() { open() }, Menu: menu})
	if err != nil {
		fmt.Fprintln(os.Stderr, "seamwalk tray: no icon possible: "+err.Error()+" – the interface runs anyway (seamwalk gui)")
		return
	}
	be.Follow(ctx, func(s gui.State) {
		mu.Lock()
		changed := trayLook(s) != trayLook(cur) || trayMenuKey(s) != trayMenuKey(cur)
		cur = s
		mu.Unlock()
		if changed {
			tr.SetLook(trayLook(s))
			tr.Refresh()
		}
	})
}

func trayLook(s gui.State) tray.Look {
	l := tray.Look{Down: !s.Running, Remote: s.Running && s.Active != "" && s.Active != s.Name}
	switch {
	case !s.Running:
		l.Tooltip = "Service not running"
	case l.Remote:
		l.Tooltip = "Mouse is on " + s.Active
	case s.Consent != "":
		l.Tooltip = "The mouse cannot cross yet: " + s.NoMouse
	default:
		l.Tooltip = "Mouse is here"
	}
	return l
}

// trayMenuKey changes exactly when the menu looks different.
func trayMenuKey(s gui.State) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%v|%s|%s|%s|", s.Running, s.Active, s.Dictation, s.Consent)
	for _, n := range s.Neighbors {
		fmt.Fprintf(&b, "%s/%s/%v;", n.Name, n.Side, n.Online)
	}
	return b.String()
}

// trayMenu builds the menu; quit ends the tray (last item, "Quit tray").
func trayMenu(s gui.State, open func() error, quit func(), be *guiBackend) []tray.Item {
	items := []tray.Item{{ID: 1, Label: "Open seamwalk", Run: func() { open() }}, {ID: 2, Separator: true}}
	where := "Mouse is here"
	switch {
	case !s.Running:
		where = "Service not running"
	case s.Active != "" && s.Active != s.Name:
		where = "Mouse is on " + s.Active
	}
	items = append(items, tray.Item{ID: 3, Label: where, Disabled: true})
	if s.Running && s.Consent == string(input.ConsentNeeded) { // the page explains the desktop's dialogs first
		items = append(items, tray.Item{ID: 7, Label: "Allow mouse sharing …", Run: func() { open() }})
	}
	for i, n := range s.Neighbors {
		dot := "○ "
		if n.Online {
			dot = "● "
		}
		items = append(items, tray.Item{ID: int32(10 + i), Label: dot + n.Name + " · " + n.Side, Disabled: true})
	}
	items = append(items, tray.Item{ID: 4, Separator: true})
	if s.Running {
		label := "Start dictation"
		if s.Dictation == node.DictRecording {
			label = "Stop dictation and paste"
		}
		items = append(items,
			tray.Item{ID: 20, Label: label, Run: func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
				defer cancel()
				msg, err := be.ToggleDictation(ctx)
				if err != nil {
					msg = err.Error()
				}
				notify("Dictation", msg)
			}},
			tray.Item{ID: 21, Label: "Lock neighbors", Run: func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				locked, failed, err := be.Lock(ctx)
				switch {
				case err != nil:
					notify("Lock", err.Error())
				case len(failed) > 0:
					notify("Lock", "not locked: "+strings.Join(failed, ", "))
				case len(locked) > 0:
					notify("Lock", "locked: "+strings.Join(locked, ", "))
				}
			}})
	} else {
		items = append(items, tray.Item{ID: 22, Label: "Start service", Run: func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := be.Service(ctx, "start"); err != nil {
				notify("Service", err.Error())
			}
		}})
	}
	return append(items, tray.Item{ID: 5, Separator: true}, tray.Item{ID: 6, Label: "Quit tray", Run: quit})
}
