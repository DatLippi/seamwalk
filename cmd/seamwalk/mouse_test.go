package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/input/portal"
	"github.com/datlippi/seamwalk/internal/node"
)

func TestCheckPortal(t *testing.T) {
	good := portal.Info{Portal: true, Remember: true, Named: true}
	kept := portal.Stored{Agreed: true, Remembered: true}
	ready := &node.Status{Input: true}
	for name, c := range map[string]struct {
		s     portalState
		kinds string
		texts []string
	}{
		"ready":              {portalState{info: good, stored: kept, status: ready}, "o", []string{"allowed by KDE and ready"}},
		"new":                {portalState{info: good, status: &node.Status{NoMouse: "not allowed yet", Consent: "needed"}}, "f", []string{"not allowed yet", askCommand}},
		"refused":            {portalState{info: good, status: &node.Status{NoMouse: "not allowed in the dialog", Consent: "needed"}}, "f", []string{"in the dialog", askCommand}},
		"locked":             {portalState{info: good, stored: kept, status: &node.Status{NoMouse: "the screen is locked"}}, "w", []string{"the screen is locked"}},
		"asking":             {portalState{info: good, status: &node.Status{NoMouse: "look for its dialog", Consent: "asking"}}, "w", []string{"look for its dialog"}},
		"box not ticked":     {portalState{info: good, stored: portal.Stored{Agreed: true}, status: ready}, "ow", []string{"ask again at the next login", "tick it"}},
		"old version":        {portalState{desk: "gnome", info: portal.Info{Portal: true, Named: true}, stored: portal.Stored{Agreed: true}, status: ready}, "ow", []string{"this version of GNOME", "every login"}},
		"unnamed":            {portalState{info: portal.Info{Portal: true, Remember: true}, stored: kept, status: ready}, "ow", []string{"by name", "setup --service"}},
		"no portal":          {portalState{desk: "gnome", info: portal.Info{Named: true}}, "f", []string{"xdg-desktop-portal-gnome"}},
		"no bus":             {portalState{err: errors.New("D-Bus: gone")}, "f", []string{"D-Bus: gone"}},
		"no service, agreed": {portalState{info: good, stored: kept}, "o", []string{"allowed by KDE"}},
		"no service, new":    {portalState{info: good}, "f", []string{askCommand}},
	} {
		t.Run(name, func(t *testing.T) {
			kinds, all := "", ""
			for _, l := range checkPortal(c.s) {
				kinds += string(l.kind)
				all += l.text + "\n" + l.fix + "\n"
			}
			if kinds != c.kinds {
				t.Errorf("kinds %q, want %q:\n%s", kinds, c.kinds, all)
			}
			for _, w := range c.texts {
				if !strings.Contains(all, w) {
					t.Errorf("%q missing in:\n%s", w, all)
				}
			}
		})
	}
}

// Only Enter is a yes: neither the end of the input nor Ctrl+C lets the desktop ask.
func TestWaitEnter(t *testing.T) {
	if err := waitEnter(t.Context(), strings.NewReader("\n")); err != nil {
		t.Error(err)
	}
	if waitEnter(t.Context(), strings.NewReader("")) == nil {
		t.Error("the end of the input counted as a yes")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if waitEnter(ctx, blocked{}) == nil {
		t.Error("canceling counted as a yes")
	}
}

type blocked struct{}

func (blocked) Read([]byte) (int, error) { select {} }

func TestConsentStepsOnlyWhereTheDesktopAsks(t *testing.T) {
	for desk, want := range map[string]bool{"kde": true, "gnome": true, "hyprland": false, "wlroots": false, "x11": false, "": false} {
		if got := len(consentSteps(desk)) > 0; got != want {
			t.Errorf("%s: %v", desk, got)
		}
	}
}
