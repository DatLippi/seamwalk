// The desktop's permission for mouse and keyboard on KDE and GNOME: what its dialogs ask, and seamwalk setup --mouse.

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/ctl"
	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/input/portal"
	"github.com/datlippi/seamwalk/internal/node"
	"github.com/datlippi/seamwalk/internal/ui"
)

// askCommand lets the desktop ask, from a terminal.
const askCommand = "seamwalk setup --mouse"

// consentSteps says what the desktop will ask and what to click, one sentence per step (the same in setup and on the
// page); nil for a desktop that does not ask.
func consentSteps(desk string) []string {
	switch desk {
	case "kde":
		return []string{
			"KDE asks twice: once for controlling this machine (for visitors), once for taking over mouse and keyboard (for going to a neighbor). seamwalk needs both.",
			"In both dialogs, tick \"Allow the application to do this without asking next time\" and click \"Allow\". In the second one the box is empty at first; without it, KDE asks again at every login.",
			"KDE then shows the message \"Remote Control Started\" at login and \"Input Capture Started\" whenever the mouse leaves this machine. The settings button on the message turns it off.",
		}
	case "gnome":
		return []string{
			"GNOME asks twice: once for remote control (for visitors), once for capturing mouse and keyboard (for going to a neighbor). seamwalk needs both.",
			"In both dialogs, turn the switch on, leave \"Remember This Selection\" ticked and click \"Share\".",
			"From then on GNOME shows its orange sharing sign in the top bar. A click on it can switch mouse sharing off.",
		}
	}
	return nil
}

// portalState is what checkPortal judges: the desktop's portals, what is stored, and the service if it runs.
type portalState struct {
	desk   string
	info   portal.Info
	err    error
	stored portal.Stored
	status *node.Status // nil: the service is not running
}

// finding is a line of the check with its fix.
type finding struct {
	kind      byte // o = ok, w = note, f = open item
	text, fix string
}

// checkPortal says whether mouse and keyboard can cross on KDE or GNOME, and what is missing.
func checkPortal(s portalState) []finding {
	name, pkg := "KDE", "xdg-desktop-portal-kde"
	if s.desk == "gnome" {
		name, pkg = "GNOME", "xdg-desktop-portal-gnome"
	}
	switch {
	case s.err != nil:
		return []finding{{'f', "mouse sharing: the desktop does not answer: " + s.err.Error(), ""}}
	case !s.info.Portal:
		return []finding{{'f', "mouse sharing: this desktop offers no way to share mouse and keyboard", "install " + pkg + " and xdg-desktop-portal; it takes Plasma 6.1 or GNOME 46 at least"}}
	}
	var out []finding
	switch st := s.status; {
	case st != nil && st.Input:
		out = append(out, finding{'o', "mouse sharing: allowed by " + name + " and ready", ""})
	case st != nil && st.Consent == string(input.ConsentNeeded), st == nil && !s.stored.Agreed:
		why := "not allowed yet"
		if st != nil {
			why = st.NoMouse
		}
		out = append(out, finding{'f', "mouse sharing: " + why + " – " + name + " has to ask you, seamwalk explains it first", askCommand})
	case st != nil:
		out = append(out, finding{'w', "mouse sharing: off right now, " + st.NoMouse, ""})
	default:
		out = append(out, finding{'o', "mouse sharing: allowed by " + name, ""})
	}
	switch {
	case !s.info.Remember:
		out = append(out, finding{'w', "this version of " + name + " does not remember the permission and asks at every login (Plasma 6.7 and GNOME 51 remember it)", ""})
	case s.status != nil && s.status.Input && !s.stored.Remembered:
		out = append(out, finding{'w', name + " will ask again at the next login: the box for remembering was not ticked", "tick it when " + name + " asks again"})
	}
	if !s.info.Named {
		out = append(out, finding{'w', name + " does not know seamwalk by name, so its dialogs cannot say who asks", "seamwalk setup --service writes the entry for the app launcher; then restart the service"})
	}
	return out
}

// lookAtPortal collects what checkPortal needs.
func lookAtPortal(ctx context.Context, e *env, desk string) portalState {
	s := portalState{desk: desk, stored: portal.ReadStored(portalFile(e.dir))}
	s.info, s.err = portal.Probe(ctx, "")
	var st node.Status
	if callDaemon(ctlReq("status"), 3*time.Second, &st) == nil {
		s.status = &st
	}
	return s
}

// setupMouse explains the desktop's dialogs, waits for Enter and lets the desktop ask; it ends when the user answered.
func setupMouse(ctx context.Context, in io.Reader) error {
	var st node.Status
	if err := callDaemon(ctlReq("status"), 3*time.Second, &st); err != nil {
		if errors.Is(err, ctl.ErrNotRunning) {
			return errNoDaemon
		}
		return err
	}
	fmt.Println()
	fmt.Println("  " + ui.Bold("Mouse and keyboard"))
	switch steps := consentSteps(st.Desktop); {
	case st.Input:
		ui.OK(os.Stdout, "allowed and ready, there is nothing to do")
		fmt.Println()
		return nil
	case steps == nil:
		return fmt.Errorf("mouse sharing needs no permission on this desktop (%s), and yet it is off: %s", st.Desktop, st.NoMouse)
	case st.Consent != string(input.ConsentNeeded) && st.Consent != string(input.ConsentAsking):
		ui.OK(os.Stdout, "allowed")
		ui.Warn(os.Stdout, "off right now: %s", st.NoMouse)
		fmt.Println()
		return nil
	default:
		for _, l := range steps {
			ui.Info(os.Stdout, "%s", l)
		}
	}
	if st.Consent == string(input.ConsentNeeded) {
		fmt.Print("\n  Press Enter, then the desktop asks (Ctrl+C to leave it as it is): ")
		if err := waitEnter(ctx, in); err != nil {
			fmt.Println()
			return err
		}
		if err := callDaemon(ctlReq("mouse"), 3*time.Second, nil); err != nil {
			return err
		}
	}
	return followConsent(ctx)
}

// waitEnter waits for a line; the end of the input is no yes.
func waitEnter(ctx context.Context, in io.Reader) error {
	got := make(chan error, 1)
	go func() {
		_, err := bufio.NewReader(in).ReadString('\n')
		got <- err
	}()
	select {
	case <-ctx.Done():
		return errors.New("nothing changed")
	case err := <-got:
		if err != nil {
			return errors.New("no Enter, nothing changed")
		}
		return nil
	}
}

// followConsent reports until mouse sharing is ready, or refused.
func followConsent(ctx context.Context) error {
	sock, err := config.ControlSocket()
	if err != nil {
		return err
	}
	var last node.Status
	said := ""
	err = ctl.Stream(ctx, sock, ctlReq("follow"), 0, func(d json.RawMessage) bool {
		var st node.Status
		if json.Unmarshal(d, &st) != nil {
			return true
		}
		last = st
		if st.NoMouse != said && st.Consent == string(input.ConsentAsking) {
			said = st.NoMouse
			ui.Info(os.Stdout, "%s …", said)
		}
		return !st.Input && st.Consent != string(input.ConsentNeeded)
	})
	switch {
	case last.Input:
		ui.OK(os.Stdout, "allowed – the mouse can cross now")
		fmt.Println()
		return nil
	case last.Consent == string(input.ConsentNeeded):
		return fmt.Errorf("%s – to try again: %s", last.NoMouse, askCommand)
	case ctx.Err() != nil:
		return errors.New("stopped waiting; the desktop's dialog may still be open")
	case err != nil:
		return err
	}
	return errors.New("the service ended")
}
