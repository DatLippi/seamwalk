package portal

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/input/portal/portaltest"
	"github.com/godbus/dbus/v5"
)

var fast = timing{settle: 300 * time.Millisecond, restore: 200 * time.Millisecond, retry: 50 * time.Millisecond,
	retryMax: 200 * time.Millisecond, steady: time.Minute, release: time.Second, rearm: 100 * time.Millisecond,
	edge: 2 * time.Second, entry: 20 * time.Millisecond, stall: 300 * time.Millisecond, mods: 30 * time.Millisecond}

const (
	remoteK  = portaltest.Remote
	captureK = portaltest.Capture
)

// open starts the backend for a user who agreed that the desktop asks.
func open(t *testing.T, d *portaltest.Desktop, tokens string) *Backend {
	t.Helper()
	openTokens(tokens, t.Logf).agree(true)
	return openFresh(t, d.Addr, tokens)
}

func openFresh(t *testing.T, addr, tokens string) *Backend {
	t.Helper()
	b := Open(Options{Address: addr, TokenFile: tokens, times: fast, Log: t.Logf})
	t.Cleanup(func() { b.Close() })
	return b
}

func tokens(t *testing.T) string { return filepath.Join(t.TempDir(), "settings", "portal.json") }

// waitWhy waits until the backend gives a reason that contains why; "" = ready.
func waitWhy(t *testing.T, b *Backend, why string) {
	t.Helper()
	end := time.After(5 * time.Second)
	for {
		ok, got := b.Ready()
		if ok != (got == "") {
			t.Fatalf("Ready() = %v, %q", ok, got)
		}
		if ok && why == "" || why != "" && strings.Contains(got, why) {
			return
		}
		select {
		case <-end:
			t.Fatalf("reason %q, want %q", got, why)
		case <-time.After(2 * time.Millisecond):
		}
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("did not happen: ", what)
		}
	}
}

// stays checks for a while that nothing changes.
func stays(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(3 * fast.settle); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if !ok() {
			t.Fatal("changed: ", what)
		}
	}
}

func stored(t *testing.T, path string) map[string]string {
	t.Helper()
	m := map[string]string{}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func both(t *testing.T, f func(t *testing.T, gnome bool)) {
	t.Helper()
	for _, gnome := range []bool{false, true} {
		t.Run(map[bool]string{false: "KDE", true: "GNOME"}[gnome], func(t *testing.T) { t.Parallel(); f(t, gnome) })
	}
}

func TestAsksOnceThenRestores(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d := portaltest.Start(t, portaltest.Options{GNOME: gnome})
		file := tokens(t)
		for i := range 3 {
			b := open(t, d, file)
			waitWhy(t, b, "")
			if got := d.Dialogs(); !reflect.DeepEqual(got, []string{remoteK, captureK}) {
				t.Fatalf("start %d: dialogs %v", i+1, got)
			}
			if got := stored(t, file); len(got) != 3 || got["agreed"] == "" || got["remote_desktop"] == "" || got["input_capture"] == "" {
				t.Fatalf("stored %v", got)
			}
			if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o600 {
				t.Errorf("permissions %v", fi.Mode())
			}
			b.Close()
			eventually(t, "both sessions closed", func() bool { return len(d.Sessions()) == 0 })
			if ok, _ := b.Ready(); ok {
				t.Error("ready after Close")
			}
			if _, open := <-b.Events(); open {
				t.Error("events open after Close")
			}
		}
		for _, app := range d.App() {
			if app != "seamwalk" {
				t.Errorf("app id %q", app)
			}
		}
	})
}

func TestNotReadyBeforeBothSessionsStand(t *testing.T) {
	t.Parallel()
	d := portaltest.Start(t, portaltest.Options{Say: portaltest.Wait})
	b := open(t, d, tokens(t))
	for range 2 {
		eventually(t, "a dialog", d.Asking)
		waitWhy(t, b, "look for its dialog")
		stays(t, "waiting for the user", func() bool { ok, _ := b.Ready(); return !ok })
		d.Answer(portaltest.Allow)
	}
	waitWhy(t, b, "")
}

func TestNotReadyWithoutDevices(t *testing.T) {
	t.Parallel()
	d := portaltest.Start(t, portaltest.Options{})
	b := open(t, d, tokens(t))
	waitWhy(t, b, "")
	srv := d.EIS(remoteK)
	srv.Remove("absolute") // a monitor change
	waitWhy(t, b, "no mouse and keyboard")
	srv.Add("absolute", nil)
	waitWhy(t, b, "")
	if n := d.Starts(); n != 2 {
		t.Errorf("%d starts; a monitor change must not reconnect", n)
	}
}

func TestRefusalStaysOff(t *testing.T) {
	t.Parallel()
	for name, say := range map[string]portaltest.Say{"cancelled": portaltest.Refuse, "without keyboard": portaltest.OnlyPointer} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			both(t, func(t *testing.T, gnome bool) {
				d := portaltest.Start(t, portaltest.Options{GNOME: gnome, Say: say})
				b := open(t, d, tokens(t))
				waitWhy(t, b, whyRefused)
				d.Lock()
				d.Unlock()
				stays(t, "one dialog only", func() bool { return len(d.Dialogs()) == 1 })
				if n := d.Sessions(); len(n) != 0 {
					t.Errorf("sessions left: %v", n)
				}
			})
		})
	}
}

func TestSecondRefusalGivesTheFirstBack(t *testing.T) {
	t.Parallel()
	d := portaltest.Start(t, portaltest.Options{Say: portaltest.Wait})
	b := open(t, d, tokens(t))
	eventually(t, "the first dialog", d.Asking)
	d.Answer(portaltest.Allow)
	eventually(t, "the second dialog", func() bool { return len(d.Dialogs()) == 2 && d.Asking() })
	d.Answer(portaltest.Refuse)
	waitWhy(t, b, whyRefused)
	eventually(t, "no session left", func() bool { return len(d.Sessions()) == 0 })
}

func TestLockGNOME(t *testing.T) {
	t.Parallel()
	d := portaltest.Start(t, portaltest.Options{GNOME: true})
	b := open(t, d, tokens(t))
	waitWhy(t, b, "")
	for i := range 3 {
		starts := d.Starts()
		d.Lock()
		waitWhy(t, b, "locked")
		stays(t, "nothing is tried while locked", func() bool { ok, _ := b.Ready(); return !ok && d.Starts() == starts })
		d.Unlock()
		waitWhy(t, b, "")
		if n := len(d.Dialogs()); n != 2 {
			t.Fatalf("lock %d: %d dialogs", i+1, n)
		}
	}
}

func TestShortLockGNOME(t *testing.T) { // unlocked again before we judge why the sessions ended
	t.Parallel()
	d := portaltest.Start(t, portaltest.Options{GNOME: true})
	b := open(t, d, tokens(t))
	waitWhy(t, b, "")
	d.Lock()
	d.Unlock()
	eventually(t, "both back", func() bool { return d.Starts() == 4 })
	waitWhy(t, b, "")
	if n := len(d.Dialogs()); n != 2 {
		t.Errorf("%d dialogs", n)
	}
}

func TestLockKDEKeepsTheSessions(t *testing.T) {
	t.Parallel()
	d := portaltest.Start(t, portaltest.Options{})
	b := open(t, d, tokens(t))
	waitWhy(t, b, "")
	d.Lock()
	waitWhy(t, b, "locked")
	d.Unlock()
	waitWhy(t, b, "")
	if n := d.Starts(); n != 2 {
		t.Errorf("%d starts", n)
	}
}

func TestStartedWhileLocked(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d := portaltest.Start(t, portaltest.Options{GNOME: gnome, Locked: true})
		b := open(t, d, tokens(t))
		waitWhy(t, b, "locked")
		stays(t, "nothing is asked while locked", func() bool { return d.Starts() == 0 })
		if n := d.Created(); n != 0 {
			t.Errorf("%d sessions created while locked", n)
		}
		d.Unlock()
		waitWhy(t, b, "")
	})
}

func TestLockDuringTheDialogGNOME(t *testing.T) {
	t.Parallel()
	d := portaltest.Start(t, portaltest.Options{GNOME: true, Say: portaltest.Wait})
	b := open(t, d, tokens(t))
	eventually(t, "a dialog", d.Asking)
	d.Lock()
	waitWhy(t, b, "locked")
	d.SetSay(portaltest.Allow)
	d.Unlock()
	waitWhy(t, b, "")
}

func TestUnknownLockStateIsNotReady(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d := portaltest.Start(t, portaltest.Options{GNOME: gnome, NoSaver: true})
		b := open(t, d, tokens(t))
		waitWhy(t, b, "does not say")
		stays(t, "nothing is asked", func() bool { return d.Starts() == 0 })
		d.StartShell()
		waitWhy(t, b, "")
		d.StopShell() // the shell crashed
		waitWhy(t, b, "does not say")
		d.StartShell()
		waitWhy(t, b, "")
	})
}

func TestSwitchedOffByTheUserStaysOff(t *testing.T) {
	both(t, func(t *testing.T, gnome bool) {
		d := portaltest.Start(t, portaltest.Options{GNOME: gnome})
		file := tokens(t)
		b := open(t, d, file)
		waitWhy(t, b, "")
		d.CloseSession(remoteK)
		waitWhy(t, b, whySwitched)
		eventually(t, "capture given back", func() bool { return len(d.Sessions()) == 0 })
		d.Lock()
		d.Unlock()
		stays(t, "it stays off", func() bool { return d.Starts() == 2 })
		b.Close()
		b = open(t, d, file) // a restart turns it on again, without a dialog
		waitWhy(t, b, "")
		if n := len(d.Dialogs()); n != 2 {
			t.Errorf("%d dialogs", n)
		}
	})
}

func TestBrokenConnectionComesBack(t *testing.T) {
	t.Parallel()
	for _, k := range []string{remoteK, captureK} {
		t.Run(k, func(t *testing.T) {
			t.Parallel()
			d := portaltest.Start(t, portaltest.Options{})
			b := open(t, d, tokens(t))
			waitWhy(t, b, "")
			d.BreakConnection(k)
			// One session alone is not enough, also before the next try.
			eventually(t, "not ready", func() bool { _, why := b.Ready(); return why == whyStarting })
			eventually(t, "opened again", func() bool { return d.Starts() == 3 })
			waitWhy(t, b, "")
			if n := len(d.Dialogs()); n != 2 {
				t.Errorf("%d dialogs", n)
			}
			if got := d.Sessions(); got[remoteK] != 1 || got[captureK] != 1 {
				t.Errorf("sessions %v", got)
			}
		})
	}
}

func TestGivesUpAfterTooManyFailures(t *testing.T) {
	t.Parallel()
	d := portaltest.Start(t, portaltest.Options{})
	b := open(t, d, tokens(t))
	waitWhy(t, b, "")
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
				d.BreakConnection(captureK)
			}
		}
	})
	waitWhy(t, b, "does not let seamwalk in")
	close(stop)
	wg.Wait()
	n := d.Starts()
	if n > 2+maxFails {
		t.Errorf("%d starts", n)
	}
	stays(t, "no more tries", func() bool { return d.Starts() == n })
	b.Ask() // but the user may want it once more
	waitWhy(t, b, "")
}

func TestPortalRestart(t *testing.T) {
	t.Parallel()
	d := portaltest.Start(t, portaltest.Options{})
	b := open(t, d, tokens(t))
	waitWhy(t, b, "")
	d.StopPortal()
	waitWhy(t, b, "trying again")
	d.StartPortal()
	waitWhy(t, b, "")
	if n := len(d.Dialogs()); n != 2 {
		t.Errorf("%d dialogs", n)
	}
	if n := len(d.App()); n != 2 {
		t.Errorf("registered %d times, want once per connection", n)
	}
}

func TestDesktopWithoutPortal(t *testing.T) {
	t.Parallel()
	b := openFresh(t, portaltest.Bus(t), tokens(t))
	waitWhy(t, b, whyNew)
	b.Ask()
	waitWhy(t, b, "no portal")
	b.Close()
	d := portaltest.Start(t, portaltest.Options{NoCapture: true})
	waitWhy(t, open(t, d, tokens(t)), "no portal")
}

// The user allows it without the box "do not ask again": it works, and the log says what to expect.
func TestAllowedOnlyOnce(t *testing.T) {
	t.Parallel()
	d := portaltest.Start(t, portaltest.Options{Say: portaltest.Once})
	file := tokens(t)
	var mu sync.Mutex
	said := ""
	openTokens(file, t.Logf).agree(true)
	b := Open(Options{Address: d.Addr, TokenFile: file, times: fast, Log: func(f string, a ...any) {
		mu.Lock()
		said += fmt.Sprintf(f, a...) + "\n"
		mu.Unlock()
	}})
	waitWhy(t, b, "")
	b.Close()
	mu.Lock()
	defer mu.Unlock()
	if strings.Count(said, "will ask again at the next start") != 2 {
		t.Errorf("said %q", said)
	}
	if got := stored(t, file); len(got) != 1 || got["agreed"] == "" {
		t.Errorf("stored %v", got)
	}
	if got := ReadStored(file); got != (Stored{Agreed: true}) {
		t.Errorf("read %+v", got)
	}
}

func TestOldCaptureAsksEveryTime(t *testing.T) {
	t.Parallel()
	d := portaltest.Start(t, portaltest.Options{GNOME: true, OldCapture: true})
	file := tokens(t)
	for i := range 2 {
		b := open(t, d, file)
		waitWhy(t, b, "")
		b.Close()
		if got := d.Dialogs(); len(got) != 2+i {
			t.Errorf("dialogs %v", got)
		}
	}
}

func TestCloseTakesTheDialogAway(t *testing.T) {
	t.Parallel()
	d := portaltest.Start(t, portaltest.Options{Say: portaltest.Wait})
	b := open(t, d, tokens(t))
	eventually(t, "a dialog", d.Asking)
	start := time.Now()
	b.Close()
	if d := time.Since(start); d > time.Second {
		t.Errorf("Close took %v", d)
	}
	eventually(t, "the dialog is gone", func() bool { return !d.Asking() })
}

// A program on the bus that is neither the portal nor the shell must not be able to move the state.
func TestForeignSignalsDoNotCount(t *testing.T) {
	t.Parallel()
	d := portaltest.Start(t, portaltest.Options{})
	b := open(t, d, tokens(t))
	waitWhy(t, b, "")
	c, err := dbus.Connect(d.Addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.Emit("/org/freedesktop/ScreenSaver", fdoSaver+".ActiveChanged", true)
	b.w.do(b.w.ctx, func() {
		// Straight to the client, past its match rules.
		direct := func(p dbus.ObjectPath, iface, member string, arg any) {
			c.Send(&dbus.Message{Type: dbus.TypeSignal, Headers: map[dbus.HeaderField]dbus.Variant{
				dbus.FieldPath: dbus.MakeVariant(p), dbus.FieldInterface: dbus.MakeVariant(iface),
				dbus.FieldMember: dbus.MakeVariant(member), dbus.FieldDestination: dbus.MakeVariant(b.w.b.c.Names()[0]),
				dbus.FieldSignature: dbus.MakeVariant(dbus.SignatureOf(arg))}, Body: []any{arg}}, nil)
		}
		direct("/org/freedesktop/ScreenSaver", fdoSaver, "ActiveChanged", true)
		for _, s := range b.w.up {
			c.Emit(s.path, sessionIf+".Closed", options{})
			direct(s.path, sessionIf, "Closed", options{})
		}
	})
	stays(t, "ready", func() bool { ok, _ := b.Ready(); return ok })
}

func TestTokenIsGoneBeforeItIsUsed(t *testing.T) {
	t.Parallel()
	d := portaltest.Start(t, portaltest.Options{})
	file := tokens(t)
	b := open(t, d, file)
	waitWhy(t, b, "")
	b.Close()
	tf := openTokens(file, t.Logf)
	for _, k := range []kind{remote, capture} {
		if tf.take(k) == "" {
			t.Fatalf("no token for %s", k)
		}
		if got := openTokens(file, t.Logf).take(k); got != "" {
			t.Errorf("token %q of %s still in the file", got, k)
		}
		if tf.take(k) != "" {
			t.Errorf("token of %s handed out twice", k)
		}
	}
}

// The screen can lock between creating a session and asking for its devices: the token must survive that.
func TestTokenIsKeptWhenHeld(t *testing.T) {
	t.Parallel()
	file := tokens(t)
	tf := openTokens(file, t.Logf)
	tf.put(remote, "x")
	op := opener{tokens: tf, free: func() error { return errHeld }}
	if err := (&bus{}).start(t.Context(), remote, "/s", op); err != errHeld {
		t.Fatal(err)
	}
	if got := stored(t, file); got["remote_desktop"] != "x" {
		t.Errorf("stored %v", got)
	}
}

func TestBrokenTokenFileAsksAgain(t *testing.T) {
	t.Parallel()
	for _, content := range []string{"", "null", "[1]", "{", `{"remote_desktop": 5}`} {
		file := filepath.Join(t.TempDir(), "portal.json")
		os.WriteFile(file, []byte(content), 0o600)
		tf := openTokens(file, t.Logf)
		if tok := tf.take(remote); tok != "" {
			t.Errorf("%q: token %q", content, tok)
		}
		tf.put(capture, "x")
		if got := stored(t, file); got["input_capture"] != "x" {
			t.Errorf("%q: stored %v", content, got)
		}
	}
	// A folder that cannot be written: it still works, only without memory.
	said := ""
	tf := openTokens("/proc/seamwalk/portal.json", func(f string, a ...any) { said = fmt.Sprintf(f, a...) })
	tf.put(remote, "x")
	if tf.take(remote) != "x" || !strings.Contains(said, "ask again") {
		t.Errorf("said %q", said)
	}
}
