package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/datlippi/seamwalk/internal/input/ei"
)

// desktop is one running KDE or GNOME. It plays the person in front of it: the real mouse and keyboard, the screen
// lock and the monitors. All of it goes through private ways of the compositor, never through the portals under test.
type desktop struct {
	name, kind string
	env        map[string]string
	bus        *dbus.Conn
	hw         hardware
}

type hardware interface {
	To(x, y float64) error // the pointer to a point of the desktop
	Move(dx, dy float64) error
	Button(code uint32, down bool) error
	Scroll(dy float64) error
	Key(code uint32, down bool) error
}

// attach connects to the desktop that desktop.sh started under name.
func attach(name string) (*desktop, error) {
	d := &desktop{name: name, env: map[string]string{}}
	f, err := os.Open("/run/" + name + ".env")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	for sc := bufio.NewScanner(f); sc.Scan(); {
		k, v, _ := strings.Cut(sc.Text(), "=")
		d.env[k] = v
	}
	d.kind = strings.ToLower(d.env["XDG_CURRENT_DESKTOP"])
	if d.bus, err = dbus.Connect(d.env["DBUS_SESSION_BUS_ADDRESS"]); err != nil {
		return nil, err
	}
	switch d.kind {
	case "kde":
		d.hw, err = kwinInput(d.bus)
	case "gnome":
		d.hw, err = d.shellInput()
	default:
		err = fmt.Errorf("desktop %q", d.kind)
	}
	return d, err
}

// command prepares a program that runs in this desktop.
func (d *desktop) command(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.Env = os.Environ()
	for k, v := range d.env {
		c.Env = append(c.Env, k+"="+v)
	}
	return c
}

// kwinInput is a connection to KWin's own EIS, the one behind the portal; it needs no consent.
func kwinInput(bus *dbus.Conn) (hardware, error) {
	var fd dbus.UnixFD
	var cookie int32
	if err := bus.Object("org.kde.KWin", "/org/kde/KWin/EIS/RemoteDesktop").
		Call("org.kde.KWin.EIS.RemoteDesktop.connectToEIS", 0, int32(3)).Store(&fd, &cookie); err != nil {
		return nil, err
	}
	c, err := ei.FromFD(int(fd), ei.Sender, "hardware", func(ei.Event) {})
	if err != nil {
		return nil, err
	}
	go c.Run()
	for range 200 {
		if c.Ready() {
			return kwin{c}, nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil, errors.New("KWin offers no devices")
}

type kwin struct{ *ei.Conn }

func (k kwin) To(x, y float64) error   { return k.MoveTo(x, y) }
func (k kwin) Scroll(dy float64) error { return k.Conn.Scroll(0, dy) }

// shellSetup runs once in gnome-shell: a virtual mouse and keyboard that go the way of real ones, the lock screen a
// headless shell leaves out, and closing remote sessions on lock, which main.js does everywhere but headless.
const shellSetup = `(() => {
if (globalThis.sw) return 'again';
const sw = globalThis.sw = {inhibited: false};
const {Clutter, GLib} = imports.gi;
const seat = global.stage.get_context().get_backend().get_default_seat();
sw.p = seat.create_virtual_device(Clutter.InputDeviceType.POINTER_DEVICE);
sw.k = seat.create_virtual_device(Clutter.InputDeviceType.KEYBOARD_DEVICE);
sw.now = () => GLib.get_monotonic_time();
Main.sessionMode.connect('updated', () => {
  const c = global.backend.get_remote_access_controller();
  if (Main.sessionMode.allowScreencast && sw.inhibited) { c.uninhibit_remote_access(); sw.inhibited = false; }
  else if (!Main.sessionMode.allowScreencast && !sw.inhibited) { c.inhibit_remote_access(); sw.inhibited = true; }
});
import('resource:///org/gnome/shell/ui/screenShield.js').then(m => { sw.shield = new m.ScreenShield(); });
return 'ok'; })()`

type shell struct{ d *desktop }

func (d *desktop) shellInput() (hardware, error) {
	s := shell{d}
	if _, err := s.eval(shellSetup); err != nil {
		return nil, err
	}
	// The shell shows its overview once at the end of the start animation; no edge works under it.
	return s, d.until("the lock screen", func() bool {
		r, _ := s.eval(`if (!Main.layoutManager._startingUp && Main.overview.visible) Main.overview.hide();
String(!!sw.shield && !Main.layoutManager._startingUp && !Main.overview.visible)`)
		return r == `"true"` && !d.locked() // asking also starts org.gnome.ScreenSaver, which a login does otherwise
	})
}

func (s shell) eval(js string) (string, error) {
	var ok bool
	var out string
	err := s.d.bus.Object("org.gnome.Shell", "/org/gnome/Shell").Call("org.gnome.Shell.Eval", 0, js).Store(&ok, &out)
	if err == nil && !ok {
		err = fmt.Errorf("gnome-shell: %s", out)
	}
	return out, err
}

func (s shell) do(f string, a ...any) error { _, err := s.eval(fmt.Sprintf(f, a...)); return err }

// To first moves down: the shell starts with the pointer in its hot corner, whose barrier would hold it there.
func (s shell) To(x, y float64) error {
	if err := s.Move(0, 200); err != nil {
		return err
	}
	return s.do("sw.p.notify_absolute_motion(sw.now(), %g, %g); 1", x, y)
}
func (s shell) Move(dx, dy float64) error {
	return s.do("sw.p.notify_relative_motion(sw.now(), %g, %g); 1", dx, dy)
}
func (s shell) Button(code uint32, down bool) error {
	return s.do("sw.p.notify_button(sw.now(), %d, %d); 1", code-271, b2i(down)) // BTN_LEFT is Clutter's button 1
}
func (s shell) Scroll(dy float64) error {
	return s.do("sw.p.notify_scroll_continuous(sw.now(), 0, %g, 1, 0); 1", dy)
}
func (s shell) Key(code uint32, down bool) error {
	return s.do("sw.k.notify_key(sw.now(), %d, %d); 1", code, b2i(down))
}

// pointer says where the pointer is; KWin does not tell.
func (d *desktop) pointer() (at string, known bool) {
	if d.kind != "gnome" {
		return "", false
	}
	at, _ = shell{d}.eval("global.get_pointer().slice(0, 2).join()")
	return strings.Trim(at, `"`), true
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (d *desktop) until(what string, ok func() bool) error {
	for range 500 {
		if ok() {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("%s: %s did not come", d.name, what)
}

// owner is the connection of the compositor on the bus; a new one means that it died in between.
func (d *desktop) owner() string {
	var s string
	d.bus.BusObject().Call("org.freedesktop.DBus.GetNameOwner", 0,
		map[string]string{"kde": "org.kde.KWin", "gnome": "org.gnome.Shell"}[d.kind]).Store(&s)
	return s
}

// locked asks the desktop as seamwalk does.
func (d *desktop) locked() bool {
	name, path := "org.freedesktop.ScreenSaver", dbus.ObjectPath("/org/freedesktop/ScreenSaver")
	if d.kind == "gnome" {
		name, path = "org.gnome.ScreenSaver", "/org/gnome/ScreenSaver"
	}
	var on bool
	d.bus.Object(name, path).Call(name+".GetActive", 0).Store(&on)
	return on
}

// lock locks or unlocks the screen and waits until it is done.
func (d *desktop) lock(on bool) error {
	var err error
	switch {
	case d.kind == "gnome" && on:
		err = shell{d}.do("sw.shield.lock(false); 1")
	case d.kind == "gnome":
		err = shell{d}.do("sw.shield.deactivate(false); 1")
	case on:
		err = d.bus.Object("org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver").Call("org.freedesktop.ScreenSaver.Lock", 0).Err
	default:
		var b []byte
		var pid int
		err = d.until("the lock window", func() bool {
			b, _ = os.ReadFile(d.env["XDG_RUNTIME_DIR"] + "/greeter.pid")
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
			return pid > 0
		})
		if err == nil {
			err = syscall.Kill(pid, syscall.SIGTERM)
		}
	}
	if err != nil {
		return err
	}
	return d.until(fmt.Sprintf("locked=%v", on), func() bool { return d.locked() == on })
}

// second switches the right one of the two monitors (1280×720 each, side by side) on or off.
func (d *desktop) second(on bool) error {
	if d.kind == "kde" {
		word := "disable"
		if on {
			word = "enable"
		}
		out, err := d.command("kscreen-doctor", "output.Virtual-1."+word).CombinedOutput()
		if err != nil {
			return fmt.Errorf("kscreen-doctor: %v %s", err, out)
		}
		return nil
	}
	o := d.bus.Object("org.gnome.Mutter.DisplayConfig", "/org/gnome/Mutter/DisplayConfig")
	call := o.Call("org.gnome.Mutter.DisplayConfig.GetCurrentState", 0)
	if call.Err != nil {
		return call.Err
	}
	type monitor struct {
		Connector, Mode string
		Props           map[string]dbus.Variant
	}
	type logical struct {
		X, Y      int32
		Scale     float64
		Transform uint32
		Primary   bool
		Monitors  []monitor
	}
	var ls []logical
	for i := range 1 + b2i(on) {
		ls = append(ls, logical{X: int32(1280 * i), Scale: 1, Primary: i == 0,
			Monitors: []monitor{{fmt.Sprintf("Meta-%d", i), "1280x720@60.000", map[string]dbus.Variant{}}}})
	}
	const temporary = uint32(1)
	return o.Call("org.gnome.Mutter.DisplayConfig.ApplyMonitorsConfig", 0, call.Body[0], temporary, ls, map[string]dbus.Variant{}).Err
}
