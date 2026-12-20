// Befehl tray: Symbol im Systembereich.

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
	"github.com/datlippi/seamwalk/internal/tray"
)

// ---- Befehl tray ----

func cmdTray(ctx context.Context, args []string) error {
	fs := newFlags("tray", "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	return runGUI(ctx, true, true, func(open func() error) {
		go runTray(ctx, open)
	})
}

// notify zeigt eine Meldung des Desktops (notify-send), wenn es sie gibt. Der Text stammt oft vom Dienst oder einem
// Nachbarn (Transkript, Fehlertext): desktop.NotifyArgs säubert ihn, maskiert Markup und beendet die Optionen.
func notify(title, body string) {
	if p, err := exec.LookPath("notify-send"); err == nil {
		exec.Command(p, desktop.NotifyArgs(title, body)...).Run()
	}
}

// runTray hält das Symbol im Systemabschnitt auf dem Stand des Dienstes.
func runTray(ctx context.Context, open func() error) {
	be := &guiBackend{}
	var cur gui.State
	var mu sync.Mutex
	menu := func() []tray.Item {
		mu.Lock()
		s := cur
		mu.Unlock()
		return trayMenu(s, open, be)
	}
	tr, err := tray.Start(ctx, tray.Options{Title: "seamwalk", OnActivate: func() { open() }, Menu: menu})
	if err != nil {
		fmt.Fprintln(os.Stderr, "seamwalk tray: kein Symbol möglich: "+err.Error()+" – die Oberfläche läuft trotzdem (seamwalk gui)")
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
		l.Tooltip = "Dienst läuft nicht"
	case l.Remote:
		l.Tooltip = "Maus bei " + s.Active
	default:
		l.Tooltip = "Maus ist hier"
	}
	return l
}

// trayMenuKey ändert sich genau dann, wenn das Menü anders aussieht.
func trayMenuKey(s gui.State) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%v|%s|%s|", s.Running, s.Active, s.Dictation)
	for _, n := range s.Neighbours {
		fmt.Fprintf(&b, "%s/%s/%v;", n.Name, n.Side, n.Online)
	}
	return b.String()
}

func trayMenu(s gui.State, open func() error, be *guiBackend) []tray.Item {
	items := []tray.Item{{ID: 1, Label: "seamwalk öffnen", Run: func() { open() }}, {ID: 2, Separator: true}}
	where := "Maus ist hier"
	switch {
	case !s.Running:
		where = "Dienst läuft nicht"
	case s.Active != "" && s.Active != s.Name:
		where = "Maus ist bei " + s.Active
	}
	items = append(items, tray.Item{ID: 3, Label: where, Disabled: true})
	for i, n := range s.Neighbours {
		dot := "○ "
		if n.Online {
			dot = "● "
		}
		items = append(items, tray.Item{ID: int32(10 + i), Label: dot + n.Name + " · " + n.Side, Disabled: true})
	}
	items = append(items, tray.Item{ID: 4, Separator: true})
	if s.Running {
		label := "Diktat starten"
		if s.Dictation == "nimmt auf" {
			label = "Diktat beenden und einfügen"
		}
		items = append(items,
			tray.Item{ID: 20, Label: label, Run: func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
				defer cancel()
				msg, err := be.ToggleDictation(ctx)
				if err != nil {
					msg = err.Error()
				}
				notify("Diktat", msg)
			}},
			tray.Item{ID: 21, Label: "Andere Rechner sperren", Run: func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				locked, failed, err := be.Lock(ctx)
				switch {
				case err != nil:
					notify("Sperren", err.Error())
				case len(failed) > 0:
					notify("Sperren", "nicht gesperrt: "+strings.Join(failed, ", "))
				case len(locked) > 0:
					notify("Sperren", "gesperrt: "+strings.Join(locked, ", "))
				}
			}})
	} else {
		items = append(items, tray.Item{ID: 22, Label: "Dienst starten", Run: func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := be.Service(ctx, "start"); err != nil {
				notify("Dienst", err.Error())
			}
		}})
	}
	return items
}
