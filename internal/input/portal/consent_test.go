package portal

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/input/portal/portaltest"
)

func waitConsent(t *testing.T, b *Backend, want input.Consent) {
	t.Helper()
	eventually(t, "consent "+string(want), func() bool { return b.Consent() == want })
}

// No dialog appears before the user agreed here; then both come, and later starts need neither.
func TestAsksOnlyAfterTheUserAgreed(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d := portaltest.Start(t, portaltest.Options{GNOME: gnome, Say: portaltest.Wait})
		file := tokens(t)
		b := openFresh(t, d.Addr, file)
		waitWhy(t, b, whyNew)
		d.Lock()
		d.Unlock()
		stays(t, "the desktop is not asked", func() bool {
			return d.Starts() == 0 && len(d.Sessions()) == 0 && b.Consent() == input.ConsentNeeded
		})
		if ReadStored(file).Agreed {
			t.Error("agreed without the user")
		}
		b.Ask()
		if ok, why := b.Ready(); ok || why == whyNew || b.Consent() == input.ConsentNeeded {
			t.Errorf("right after Ask: ready %v, %q, %q", ok, why, b.Consent())
		}
		for range 2 {
			eventually(t, "a dialog", d.Asking)
			waitConsent(t, b, input.ConsentAsking)
			waitWhy(t, b, whyAsking)
			d.Answer(portaltest.Allow)
		}
		waitWhy(t, b, "")
		waitConsent(t, b, input.ConsentNone)
		b.Ask() // nothing to ask any more
		stays(t, "still ready", func() bool { ok, _ := b.Ready(); return ok && d.Starts() == 2 })
		b.Close()
		if got := ReadStored(file); got != (Stored{Agreed: true, Remembered: true}) {
			t.Errorf("stored %+v", got)
		}
		waitWhy(t, openFresh(t, d.Addr, file), "")
		if n := len(d.Dialogs()); n != 2 {
			t.Errorf("%d dialogs", n)
		}
	})
}

// Whoever says no in the dialog is not asked again at the next start, only after agreeing once more.
func TestRefusalTakesTheAgreementBack(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d := portaltest.Start(t, portaltest.Options{GNOME: gnome, Say: portaltest.Wait})
		file := tokens(t)
		b := openFresh(t, d.Addr, file)
		waitConsent(t, b, input.ConsentNeeded)
		b.Ask()
		eventually(t, "a dialog", d.Asking)
		d.Answer(portaltest.Refuse)
		waitWhy(t, b, whyRefused)
		waitConsent(t, b, input.ConsentNeeded)
		b.Close()
		b = openFresh(t, d.Addr, file)
		waitWhy(t, b, whyNew)
		stays(t, "no second dialog", func() bool { return len(d.Dialogs()) == 1 })
		for i := range 2 { // refused once more, asked once more: in the same run too
			b.Ask()
			eventually(t, "a dialog", d.Asking)
			if i == 0 {
				d.Answer(portaltest.Refuse)
				waitWhy(t, b, whyRefused)
			}
		}
		d.Answer(portaltest.Allow)
		eventually(t, "the second dialog", func() bool { return len(d.Dialogs()) == 4 && d.Asking() })
		d.Answer(portaltest.Allow)
		waitWhy(t, b, "")
	})
}

// Switched off in the desktop, then allowed again here: it comes back with the stored permission, without a dialog.
func TestAskAfterSwitchingOff(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d := portaltest.Start(t, portaltest.Options{GNOME: gnome})
		b := open(t, d, tokens(t))
		for i := range 2 {
			waitWhy(t, b, "")
			d.CloseSession([]string{remoteK, captureK}[i])
			waitWhy(t, b, whySwitched)
			waitConsent(t, b, input.ConsentNeeded)
			b.Ask()
		}
		waitWhy(t, b, "")
		if n := len(d.Dialogs()); n != 2 {
			t.Errorf("%d dialogs", n)
		}
	})
}

// A stored permission the desktop no longer knows brings its dialog back; then the user hears of it.
func TestForgottenPermissionCountsAsAsking(t *testing.T) {
	t.Parallel()
	d := portaltest.Start(t, portaltest.Options{Say: portaltest.Wait})
	file := tokens(t)
	openTokens(file, t.Logf).put(remote, "unknown")
	b := open(t, d, file)
	eventually(t, "a dialog", d.Asking)
	waitConsent(t, b, input.ConsentAsking)
	waitWhy(t, b, whyAsking)
}

// Without a connection to the desktop at all, Ask still counts, and the reason is the connection.
func TestAskWithoutABus(t *testing.T) {
	t.Parallel()
	file := tokens(t)
	b := openFresh(t, "unix:path=/nonexistent", file)
	waitWhy(t, b, whyNew)
	waitConsent(t, b, input.ConsentNeeded)
	b.Ask()
	waitWhy(t, b, "D-Bus")
	waitConsent(t, b, input.ConsentNone)
	if !ReadStored(file).Agreed {
		t.Error("the agreement is not stored")
	}
}

// Ask is heard at once, not only after a long pause between two tries; and the desktop's first dialog is named at once.
func TestAskIsNoticedAtOnce(t *testing.T) {
	t.Parallel()
	slow := fast
	slow.retry, slow.retryMax, slow.restore = time.Minute, time.Minute, time.Minute
	file := tokens(t)
	b := Open(Options{Address: "unix:path=/nonexistent", TokenFile: file, times: slow, Log: t.Logf})
	defer b.Close()
	time.Sleep(200 * time.Millisecond) // the pause has begun
	b.Ask()
	eventually(t, "the agreement", func() bool { return ReadStored(file).Agreed })

	d := portaltest.Start(t, portaltest.Options{Say: portaltest.Wait})
	b2 := Open(Options{Address: d.Addr, TokenFile: tokens(t), times: slow, Log: t.Logf})
	defer b2.Close()
	b2.Ask()
	waitConsent(t, b2, input.ConsentAsking)
}

// Ask changes nothing while the mouse can cross.
func TestAskWhileReady(t *testing.T) {
	t.Parallel()
	d := portaltest.Start(t, portaltest.Options{})
	b := open(t, d, tokens(t))
	waitWhy(t, b, "")
	b.Ask()
	if ok, why := b.Ready(); !ok || why != "" {
		t.Errorf("after Ask: %v, %q", ok, why)
	}
}

// Only both permissions together count as remembered.
func TestStoredNeedsBoth(t *testing.T) {
	for _, k := range []kind{remote, capture} {
		file := tokens(t)
		openTokens(file, t.Logf).put(k, "x")
		if got := ReadStored(file); got != (Stored{}) {
			t.Errorf("only %v: %+v", k, got)
		}
	}
}

// Looking at the portals asks nobody and opens nothing.
func TestProbe(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		opt  portaltest.Options
		want Info
	}{
		"KDE":         {portaltest.Options{}, Info{Portal: true, Remember: true, Named: true}},
		"GNOME":       {portaltest.Options{GNOME: true}, Info{Portal: true, Remember: true, Named: true}},
		"old capture": {portaltest.Options{OldCapture: true}, Info{Portal: true, Named: true}},
		"no capture":  {portaltest.Options{NoCapture: true}, Info{Named: true}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := portaltest.Start(t, c.opt)
			got, err := Probe(t.Context(), d.Addr)
			if err != nil || got != c.want {
				t.Errorf("%+v, %v, want %+v", got, err, c.want)
			}
			if len(d.Dialogs()) != 0 || d.Created() != 0 {
				t.Errorf("asked: %v, %d sessions", d.Dialogs(), d.Created())
			}
		})
	}
	if got, err := Probe(t.Context(), portaltest.Bus(t)); err != nil || got.Portal || got.Named {
		t.Errorf("without a portal: %+v, %v", got, err)
	}
	if _, err := Probe(t.Context(), "unix:path=/nonexistent"); err == nil {
		t.Error("no error without a bus")
	}
}

// While the answer about the lock is still under way, the reason is only that we wait.
func TestReasonWhileAskingForTheLock(t *testing.T) {
	w := newWorker(Options{TokenFile: filepath.Join(t.TempDir(), "portal.json"), Log: t.Logf, times: fast})
	w.tokens.agree(true)
	if got := w.reason(); got != whyUnknown {
		t.Errorf("nobody to ask: %q", got)
	}
	w.lockGen, w.lockAsked = 3, 4
	if got := w.reason(); got != whyStarting {
		t.Errorf("answer under way: %q", got)
	}
	w.lockGen++ // the shell went away meanwhile
	if got := w.reason(); got != whyUnknown {
		t.Errorf("outdated question: %q", got)
	}
}
