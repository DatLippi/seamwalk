// Package portaltest plays KDE or GNOME on a D-Bus of its own for tests: the portals InputCapture and RemoteDesktop,
// the registry of app ids and the service that knows the lock state. It behaves as measured on Plasma 6.8 and GNOME 51
// (docs/reports/2026-12-28-portal-spike.md) and notes what a client must not do.
package portaltest

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/input/ei/eistest"
	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

const (
	base      = "org.freedesktop.portal."
	portal    = base + "Desktop"
	path      = "/org/freedesktop/portal/desktop"
	Remote    = "RemoteDesktop"
	Capture   = "InputCapture"
	LockDelay = 30 * time.Millisecond // GNOME closes the sessions this long before it says "locked"
)

// Say is how the user answers a dialog.
type Say int

const (
	Allow Say = iota
	Once      // allows it, but the desktop shall ask again next time
	Refuse
	OnlyPointer // leaves the keyboard out
	Wait        // the dialog stays until Answer
)

// Options of a desktop; the zero value is a current KDE with a user who allows everything.
type Options struct {
	GNOME      bool
	OldCapture bool // InputCapture version 1: asks in CreateSession, knows no tokens
	NoCapture  bool // no InputCapture portal at all
	NoSaver    bool // nobody knows the lock state
	Locked     bool // the screen is locked from the start
	Say        Say
	Zones      []Zone // the monitors; none = one of 1280x800
	// Stuck: Release does nothing, as in the reports about captures that never end.
	Stuck bool
	// NoBarriers: every barrier is refused.
	NoBarriers bool
}

// Zone is a monitor as the capture portal describes it.
type Zone struct {
	W, H uint32
	X, Y int32
}

// Barrier is a pointer barrier: its number, one more than input.Side, and its line.
type Barrier struct {
	ID             uint32
	X1, Y1, X2, Y2 int32
}

type options = map[string]dbus.Variant

type session struct {
	kind  string
	path  dbus.ObjectPath
	token string // the restore token it was given
	eis   *eistest.Server

	barriers []Barrier
	enabled  bool
	active   uint32 // the capture that runs
	captures uint32 // number of the last one; every session starts anew
	asked    bool   // GetZones was called for the current monitors
	again    bool   // once more is fine: the call may have crossed the signal
}

// Desktop is a running fake.
type Desktop struct {
	t    testing.TB
	Addr string

	mu       sync.Mutex
	opt      Options
	pc, sc   *dbus.Conn // portal and shell
	sessions map[dbus.ObjectPath]*session
	tokens   map[string]string // valid restore token → kind
	spent    map[string]bool
	next     int
	locked   bool
	dialogs  []string // kinds, in order
	waiting  func(Say)
	starts   int // attempts to start a session
	created  int // sessions created
	wrong    []string
	apps     map[string]string // sender → app id
	talked   map[string]bool   // sender called a portal
	zoneSet  uint32
	given    []Release
}

const busConfig = `<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:tmpdir=/tmp</listen>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
`

// Bus starts a D-Bus of its own and returns its address; it skips the test where there is no dbus-daemon.
func Bus(t testing.TB) string {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("dbus-daemon missing")
	}
	// Without service folders: the usual session configuration would start the real portal of this machine.
	conf := filepath.Join(t.TempDir(), "bus.conf")
	if err := os.WriteFile(conf, []byte(busConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("dbus-daemon", "--config-file="+conf, "--nofork", "--print-address=1", "--address=unix:path="+filepath.Join(t.TempDir(), "bus"))
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(line)
}

// Start starts the desktop on a bus of its own.
func Start(t testing.TB, opt Options) *Desktop {
	t.Helper()
	d := &Desktop{t: t, Addr: Bus(t), opt: opt, locked: opt.Locked, sessions: map[dbus.ObjectPath]*session{},
		tokens: map[string]string{}, spent: map[string]bool{}, apps: map[string]string{}, talked: map[string]bool{}}
	d.StartPortal()
	if !opt.NoSaver {
		d.StartShell()
	}
	t.Cleanup(func() {
		d.StopPortal()
		d.StopShell()
		if w := d.Wrong(); len(w) > 0 {
			t.Errorf("the client broke the rules: %s", strings.Join(w, "; "))
		}
	})
	return d
}

func (d *Desktop) connect() *dbus.Conn {
	c, err := dbus.Connect(d.Addr)
	if err != nil {
		d.t.Fatal(err)
	}
	return c
}

func (d *Desktop) own(c *dbus.Conn, name string) {
	if r, err := c.RequestName(name, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		d.t.Errorf("name %s: %v %v", name, r, err)
	}
}

// StartPortal and StopPortal: the portal comes up or crashes with all its sessions.
func (d *Desktop) StartPortal() {
	c := d.connect()
	d.mu.Lock()
	d.pc = c
	d.mu.Unlock()
	c.Export(registry{d}, path, "org.freedesktop.host.portal.Registry")
	c.Export(remote{d}, path, base+Remote)
	c.Export(props{d}, path, "org.freedesktop.DBus.Properties")
	if d.opt.OldCapture {
		c.Export(captureV1{edges{d}, d}, path, base+Capture)
	} else if !d.opt.NoCapture {
		c.Export(capture{edges{d}, d}, path, base+Capture)
	}
	d.own(c, portal)
}

func (d *Desktop) StopPortal() {
	d.mu.Lock()
	c := d.pc
	d.pc = nil
	for p, s := range d.sessions {
		if s.eis != nil {
			s.eis.Close()
		}
		delete(d.sessions, p)
	}
	d.mu.Unlock()
	if c != nil {
		c.Close()
	}
}

func (d *Desktop) saver() (name string, p dbus.ObjectPath) {
	if d.opt.GNOME {
		return "org.gnome.ScreenSaver", "/org/gnome/ScreenSaver"
	}
	return "org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver"
}

// StartShell and StopShell: the service that knows the lock state.
func (d *Desktop) StartShell() {
	c := d.connect()
	d.mu.Lock()
	d.sc = c
	d.mu.Unlock()
	name, p := d.saver()
	c.Export(saver{d}, p, name)
	d.own(c, name)
	if d.opt.GNOME { // a proxy that knows nothing about the lock
		c.Export(blind{}, "/org/freedesktop/ScreenSaver", "org.freedesktop.ScreenSaver")
		d.own(c, "org.freedesktop.ScreenSaver")
	}
}

func (d *Desktop) StopShell() {
	d.mu.Lock()
	c := d.sc
	d.sc = nil
	d.mu.Unlock()
	if c != nil {
		c.Close()
	}
}

func (d *Desktop) setLocked(on bool) {
	name, p := d.saver()
	d.mu.Lock()
	d.locked = on
	c := d.sc
	d.mu.Unlock()
	if c != nil {
		c.Emit(p, name+".ActiveChanged", on)
	}
}

// Lock locks the screen. GNOME closes every session first and says so only a moment later.
func (d *Desktop) Lock() {
	if d.opt.GNOME {
		d.mu.Lock()
		d.locked = true
		d.mu.Unlock()
		d.CloseSession(Remote)
		d.CloseSession(Capture)
		time.Sleep(LockDelay)
	}
	d.setLocked(true)
}

// Unlock unlocks it.
func (d *Desktop) Unlock() { d.setLocked(false) }

// CloseSession ends the sessions of a kind, as a click on GNOME's sharing sign does with RemoteDesktop.
func (d *Desktop) CloseSession(kind string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for p, s := range d.sessions {
		if s.kind == kind {
			if s.eis != nil {
				s.eis.Close()
			}
			delete(d.sessions, p)
			d.pc.Emit(p, base+"Session.Closed", options{})
		}
	}
}

// BreakConnection cuts the EI connection of a kind; the session stays.
func (d *Desktop) BreakConnection(kind string) {
	if s := d.EIS(kind); s != nil {
		s.Close()
	}
}

// EIS returns the compositor's side of the EI connection of a kind, nil if there is none.
func (d *Desktop) EIS(kind string) *eistest.Server {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, s := range d.sessions {
		if s.kind == kind && s.eis != nil {
			return s.eis
		}
	}
	return nil
}

// SetSay changes how the user answers from now on.
func (d *Desktop) SetSay(s Say) { d.mu.Lock(); d.opt.Say = s; d.mu.Unlock() }

// Answer answers the dialog that is waiting (Wait). It reports whether there was one.
func (d *Desktop) Answer(s Say) bool {
	d.mu.Lock()
	f := d.waiting
	d.waiting = nil
	d.mu.Unlock()
	if f != nil {
		f(s)
	}
	return f != nil
}

// Asking says whether a dialog is waiting for an answer.
func (d *Desktop) Asking() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.waiting != nil }

// Dialogs returns the kinds the user was asked for so far.
func (d *Desktop) Dialogs() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.dialogs...)
}

// Starts counts the attempts to start a session, also with a token.
func (d *Desktop) Starts() int { d.mu.Lock(); defer d.mu.Unlock(); return d.starts }

// Created counts the sessions ever created.
func (d *Desktop) Created() int { d.mu.Lock(); defer d.mu.Unlock(); return d.created }

// Sessions returns the kinds of the sessions that stand.
func (d *Desktop) Sessions() map[string]int {
	d.mu.Lock()
	defer d.mu.Unlock()
	m := map[string]int{}
	for _, s := range d.sessions {
		m[s.kind]++
	}
	return m
}

// App returns the app ids that registered.
func (d *Desktop) App() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var r []string
	for _, a := range d.apps {
		r = append(r, a)
	}
	return r
}

// Wrong returns what the client did against the rules.
func (d *Desktop) Wrong() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.wrong...)
}

func (d *Desktop) bad(f string, a ...any) { d.wrong = append(d.wrong, fmt.Sprintf(f, a...)) }

// ---- D-Bus side ----

func clean(sender dbus.Sender) string {
	return strings.ReplaceAll(strings.TrimPrefix(string(sender), ":"), ".", "_")
}

func text(o options, key string) string { s, _ := o[key].Value().(string); return s }

// request answers a request: work returns the response, or calls reply later itself (nil results, wait true).
func (d *Desktop) request(sender dbus.Sender, o options, work func(reply func(uint32, options))) (dbus.ObjectPath, *dbus.Error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.talked[string(sender)] = true
	c := d.pc
	if c == nil { // StopPortal was faster
		return "", dbus.MakeFailedError(errors.New("the portal is ending"))
	}
	p := dbus.ObjectPath(path + "/request/" + clean(sender) + "/" + text(o, "handle_token"))
	if text(o, "handle_token") == "" || !p.IsValid() {
		d.bad("request without a valid handle_token")
		return "", dbus.MakeFailedError(errors.New("no handle_token"))
	}
	var once sync.Once
	reply := func(code uint32, r options) {
		once.Do(func() {
			if r == nil {
				r = options{}
			}
			go c.Emit(p, base+"Request.Response", code, r) // may overtake the answer to the call, as on a real bus
		})
	}
	c.Export(request{func() {
		d.mu.Lock()
		d.waiting = nil
		d.mu.Unlock()
		once.Do(func() {})
	}}, p, base+"Request")
	work(reply)
	return p, nil
}

func (d *Desktop) create(sender dbus.Sender, kind string, o options) *session {
	s := &session{kind: kind, path: dbus.ObjectPath(path + "/session/" + clean(sender) + "/" + text(o, "session_handle_token"))}
	if !s.path.IsValid() || text(o, "session_handle_token") == "" {
		d.bad("session without a valid token")
	}
	for _, other := range d.sessions {
		if other.kind == kind { // godbus handles every call on its own, so a Close sent before may still come
			time.AfterFunc(50*time.Millisecond, func() {
				d.mu.Lock()
				defer d.mu.Unlock()
				if d.sessions[other.path] == other {
					d.bad("second %s session", kind)
				}
			})
		}
	}
	d.sessions[s.path] = s
	d.created++
	d.pc.Export(closer{d, s.path}, s.path, base+"Session")
	return s
}

// ask shows the dialog for a session, or restores it with its token.
func (d *Desktop) ask(s *session, key string, reply func(uint32, options)) {
	d.starts++
	tok := s.token
	if tok != "" {
		if d.spent[tok] {
			d.bad("token of %s used twice", s.kind)
		}
		d.spent[tok] = true
	}
	if d.locked && d.opt.GNOME { // spends the token all the same
		if tok != "" {
			d.bad("token of %s tried while locked", s.kind)
		}
		reply(2, nil)
		return
	}
	done := func(say Say) {
		switch say {
		case Refuse:
			if !d.opt.GNOME { // KDE closes the session first
				delete(d.sessions, s.path)
				d.pc.Emit(s.path, base+"Session.Closed", options{})
			}
			reply(1, nil)
		case OnlyPointer:
			reply(0, options{key: dbus.MakeVariant(uint32(2))})
		default:
			d.next++
			t := fmt.Sprintf("%s-%d", s.kind, d.next)
			d.tokens[t] = s.kind
			r := options{key: dbus.MakeVariant(uint32(3)), "restore_token": dbus.MakeVariant(t)}
			if say == Once {
				delete(r, "restore_token")
			}
			if d.opt.OldCapture && s.kind == Capture {
				delete(r, "restore_token")
				r["session_handle"] = dbus.MakeVariant(s.path)
			}
			reply(0, r)
		}
	}
	if d.tokens[tok] == s.kind && tok != "" {
		delete(d.tokens, tok)
		done(Allow)
		return
	}
	d.dialogs = append(d.dialogs, s.kind)
	if d.opt.Say == Wait {
		d.waiting = func(say Say) { d.mu.Lock(); defer d.mu.Unlock(); done(say) }
		return
	}
	done(d.opt.Say)
}

func (d *Desktop) connectToEIS(p dbus.ObjectPath) (dbus.UnixFD, *dbus.Error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.sessions[p]
	if s == nil {
		return 0, dbus.MakeFailedError(errors.New("no such session"))
	}
	if s.eis != nil {
		d.bad("second ConnectToEIS")
	}
	var rs []eistest.Region
	for _, z := range d.zones() {
		rs = append(rs, eistest.Region{X: uint32(z.X), Y: uint32(z.Y), W: z.W, H: z.H})
	}
	srv, c, err := eistest.Pair(eistest.Options{Regions: rs})
	if err != nil {
		return 0, dbus.MakeFailedError(err)
	}
	s.eis = srv
	f, err := c.File()
	c.Close()
	if err != nil {
		return 0, dbus.MakeFailedError(err)
	}
	fd, err := unix.FcntlInt(f.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	f.Close()
	if err != nil {
		return 0, dbus.MakeFailedError(err)
	}
	time.AfterFunc(2*time.Second, func() { unix.Close(fd) }) // sent by then
	return dbus.UnixFD(fd), nil
}

type registry struct{ d *Desktop }

func (r registry) Register(sender dbus.Sender, app string, _ options) *dbus.Error {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	if r.d.talked[string(sender)] || r.d.apps[string(sender)] != "" {
		r.d.bad("registered too late or twice")
		return dbus.MakeFailedError(errors.New("too late"))
	}
	r.d.apps[string(sender)] = app
	return nil
}

type props struct{ d *Desktop }

func (p props) Get(sender dbus.Sender, iface, name string) (dbus.Variant, *dbus.Error) {
	p.d.mu.Lock()
	defer p.d.mu.Unlock()
	p.d.talked[string(sender)] = true
	switch {
	case name != "version", iface == base+Capture && p.d.opt.NoCapture:
	case iface == base+Capture && p.d.opt.OldCapture:
		return dbus.MakeVariant(uint32(1)), nil
	case iface == base+Capture, iface == base+Remote:
		return dbus.MakeVariant(uint32(2)), nil
	}
	return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{"no such interface"})
}

type remote struct{ d *Desktop }

func (r remote) CreateSession(sender dbus.Sender, o options) (dbus.ObjectPath, *dbus.Error) {
	return r.d.request(sender, o, func(reply func(uint32, options)) {
		if r.d.locked && r.d.opt.GNOME {
			reply(2, nil)
			return
		}
		s := r.d.create(sender, Remote, o)
		reply(0, options{"session_handle": dbus.MakeVariant(string(s.path))})
	})
}

func (r remote) SelectDevices(sender dbus.Sender, p dbus.ObjectPath, o options) (dbus.ObjectPath, *dbus.Error) {
	return r.d.request(sender, o, func(reply func(uint32, options)) {
		s := r.d.sessions[p]
		if s == nil {
			reply(2, nil)
			return
		}
		s.token = text(o, "restore_token")
		reply(0, nil)
	})
}

func (r remote) Start(sender dbus.Sender, p dbus.ObjectPath, _ string, o options) (dbus.ObjectPath, *dbus.Error) {
	return r.d.request(sender, o, func(reply func(uint32, options)) {
		if s := r.d.sessions[p]; s != nil {
			r.d.ask(s, "devices", reply)
			return
		}
		reply(2, nil)
	})
}

func (r remote) ConnectToEIS(p dbus.ObjectPath, _ options) (dbus.UnixFD, *dbus.Error) {
	return r.d.connectToEIS(p)
}

type capture struct {
	edges
	d *Desktop
}

func (c capture) CreateSession2(sender dbus.Sender, o options) (options, *dbus.Error) {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	c.d.talked[string(sender)] = true
	s := c.d.create(sender, Capture, o)
	return options{"session_handle": dbus.MakeVariant(s.path)}, nil
}

func (c capture) Start(sender dbus.Sender, p dbus.ObjectPath, _ string, o options) (dbus.ObjectPath, *dbus.Error) {
	return c.d.request(sender, o, func(reply func(uint32, options)) {
		s := c.d.sessions[p]
		if s == nil {
			reply(2, nil)
			return
		}
		s.token = text(o, "restore_token")
		c.d.ask(s, "capabilities", reply)
	})
}

func (c capture) ConnectToEIS(p dbus.ObjectPath, _ options) (dbus.UnixFD, *dbus.Error) {
	return c.d.connectToEIS(p)
}

type captureV1 struct {
	edges
	d *Desktop
}

func (c captureV1) CreateSession(sender dbus.Sender, _ string, o options) (dbus.ObjectPath, *dbus.Error) {
	return c.d.request(sender, o, func(reply func(uint32, options)) {
		c.d.ask(c.d.create(sender, Capture, o), "capabilities", reply)
	})
}

func (c captureV1) ConnectToEIS(p dbus.ObjectPath, _ options) (dbus.UnixFD, *dbus.Error) {
	return c.d.connectToEIS(p)
}

type closer struct {
	d *Desktop
	p dbus.ObjectPath
}

func (c closer) Close() *dbus.Error {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	if s := c.d.sessions[c.p]; s != nil {
		if s.eis != nil {
			s.eis.Close()
		}
		delete(c.d.sessions, c.p)
	}
	return nil
}

type request struct{ close func() }

func (r request) Close() *dbus.Error { r.close(); return nil }

type saver struct{ d *Desktop }

func (s saver) GetActive() (bool, *dbus.Error) {
	s.d.mu.Lock()
	defer s.d.mu.Unlock()
	return s.d.locked, nil
}

type blind struct{}

func (blind) GetActive() (bool, *dbus.Error) { return false, nil }
