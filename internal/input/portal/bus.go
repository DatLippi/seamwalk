package portal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/datlippi/seamwalk/internal/input/ei"
	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

// Names on the bus.
const (
	portalName = "org.freedesktop.portal.Desktop"
	portalPath = "/org/freedesktop/portal/desktop"
	captureIf  = "org.freedesktop.portal.InputCapture"
	remoteIf   = "org.freedesktop.portal.RemoteDesktop"
	requestIf  = "org.freedesktop.portal.Request"
	sessionIf  = "org.freedesktop.portal.Session"
	registryIf = "org.freedesktop.host.portal.Registry"

	gnomeSaver = "org.gnome.ScreenSaver"
	fdoSaver   = "org.freedesktop.ScreenSaver" // KDE; GNOME has it too, but only its own one says when it locks
)

var saverPath = map[string]dbus.ObjectPath{gnomeSaver: "/org/gnome/ScreenSaver", fdoSaver: "/org/freedesktop/ScreenSaver"}

// kind is one of the two portals.
type kind int

const (
	remote  kind = iota // RemoteDesktop: inject
	capture             // InputCapture: capture
	kinds
)

func (k kind) String() string { return [...]string{"remote_desktop", "input_capture"}[k] }

func (k kind) iface() string { return [...]string{remoteIf, captureIf}[k] }

// What we ask for: keyboard and pointer, the same bits in both portals, remembered until the user takes it back.
const (
	wantDevices = uint32(1 | 2)
	persist     = uint32(2)
)

// callTimeout is for everything that does not wait for the user.
const callTimeout = 10 * time.Second

var (
	// errRefused: the user said no in the dialog.
	errRefused = errors.New("refused by the user")
	// errNoPortal: this desktop has no such portal, or a version without EI.
	errNoPortal = errors.New("the desktop has no portal for sharing mouse and keyboard")
	// errHeld: the screen is locked, so the token was not tried.
	errHeld = errors.New("the screen is locked")
)

type options = map[string]dbus.Variant

type response struct {
	code    uint32
	results options
}

// bus is one connection of our own to the session bus. The app id belongs to the connection.
type bus struct {
	c   *dbus.Conn
	o   dbus.BusObject
	sig chan *dbus.Signal

	mu     sync.Mutex
	wait   map[dbus.ObjectPath]chan response
	owners map[string]string // well-known name → who has it now
}

func connect(ctx context.Context, address string, log func(string, ...any)) (*bus, error) {
	opts := []dbus.ConnOption{dbus.WithSignalHandler(dbus.NewSequentialSignalHandler())} // the order counts
	var c *dbus.Conn
	var err error
	if address == "" {
		c, err = dbus.ConnectSessionBus(opts...)
	} else {
		c, err = dbus.Connect(address, opts...)
	}
	if err != nil {
		return nil, fmt.Errorf("D-Bus: %w", err)
	}
	b := &bus{c: c, o: c.Object(portalName, portalPath), sig: make(chan *dbus.Signal, 64),
		wait: map[dbus.ObjectPath]chan response{}, owners: map[string]string{}}
	c.Signal(b.sig)
	if err := b.prepare(ctx, log); err != nil {
		c.Close()
		return nil, err
	}
	return b, nil
}

// prepare registers the app id (this must be the first call to the portal) and subscribes to the signals.
func (b *bus) prepare(ctx context.Context, log func(string, ...any)) error {
	register := func() error { return b.call(ctx, b.o, registryIf+".Register", AppID, options{}).Err }
	err := register()
	for _, name := range []string{portalName, gnomeSaver, fdoSaver} {
		// First subscribe, then ask, so that no change falls between.
		if err := b.c.AddMatchSignalContext(ctx, dbus.WithMatchSender("org.freedesktop.DBus"),
			dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, name)); err != nil {
			return err
		}
		if err := b.c.AddMatchSignalContext(ctx, dbus.WithMatchSender(name)); err != nil {
			return err
		}
		var owner string
		if b.call(ctx, b.c.BusObject(), "org.freedesktop.DBus.GetNameOwner", name).Store(&owner) == nil {
			b.owners[name] = owner
		}
	}
	var de dbus.Error
	if errors.As(err, &de) && de.Name == "org.freedesktop.DBus.Error.ServiceUnknown" && b.owners[portalName] != "" {
		err = register() // the portal came up in between
	}
	if err != nil {
		log("the desktop does not know seamwalk by name (is seamwalk.desktop installed?): %v", err)
	}
	return nil
}

func (b *bus) close() { b.c.Close() }

// call is a call that answers at once.
func (b *bus) call(ctx context.Context, o dbus.BusObject, method string, args ...any) *dbus.Call {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	return o.CallWithContext(ctx, method, 0, args...)
}

// version of a portal, 0 = there is none.
func (b *bus) version(ctx context.Context, iface string) (uint32, error) {
	var v dbus.Variant
	err := b.call(ctx, b.o, "org.freedesktop.DBus.Properties.Get", iface, "version").Store(&v)
	var de dbus.Error
	if errors.As(err, &de) {
		return 0, nil // no portal at all, or not this one
	}
	n, _ := v.Value().(uint32)
	return n, err
}

// owner returns who has a name; "" = nobody.
func (b *bus) owner(name string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.owners[name]
}

// saver returns the name of the service that knows the lock state; "" = there is none.
func (b *bus) saver() string {
	for _, name := range []string{gnomeSaver, fdoSaver} {
		if b.owner(name) != "" {
			return name
		}
	}
	return ""
}

func newToken() string {
	var r [12]byte
	rand.Read(r[:])
	return "seamwalk_" + hex.EncodeToString(r[:])
}

// answer hands a Response signal to the request waiting for it.
func (b *bus) answer(s *dbus.Signal) {
	var r response
	if len(s.Body) != 2 {
		return
	}
	r.code, _ = s.Body[0].(uint32)
	r.results, _ = s.Body[1].(options)
	b.mu.Lock()
	defer b.mu.Unlock()
	if ch := b.wait[s.Path]; ch != nil {
		delete(b.wait, s.Path)
		ch <- r
	}
}

// request calls a portal method that answers with a signal; o are its options, which must be among args. With asks
// the user decides, so only ctx limits the wait; ending it takes the dialog away.
func (b *bus) request(ctx context.Context, asks bool, method string, o options, args ...any) (options, error) {
	token := newToken()
	o["handle_token"] = dbus.MakeVariant(token)
	sender := strings.ReplaceAll(strings.TrimPrefix(b.c.Names()[0], ":"), ".", "_")
	path := dbus.ObjectPath(portalPath + "/request/" + sender + "/" + token)
	ch := make(chan response, 1)
	b.mu.Lock()
	b.wait[path] = ch
	b.mu.Unlock()
	defer func() { b.mu.Lock(); delete(b.wait, path); b.mu.Unlock() }()
	name := method[strings.LastIndex(method, ".")+1:]
	giveUp := func() { b.c.Object(portalName, path).Call(requestIf+".Close", dbus.FlagNoReplyExpected) }
	if err := b.call(ctx, b.o, method, args...).Err; err != nil {
		if ctx.Err() != nil { // the call may have arrived all the same
			giveUp()
		}
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if !asks {
		c, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		ctx = c
	}
	select {
	case <-ctx.Done():
		giveUp()
		return nil, fmt.Errorf("%s: %w", name, context.Cause(ctx))
	case r := <-ch:
		switch r.code {
		case 0:
			return r.results, nil
		case 1:
			return nil, errRefused
		}
		return nil, fmt.Errorf("%s: the desktop answered with %d", name, r.code)
	}
}

// opener is what opening a session needs to know from outside.
type opener struct {
	tokens *tokenFile
	// made names the session as soon as it exists.
	made func(dbus.ObjectPath)
	// free returns an error while no token may be tried.
	free func() error
	// event gets the events of the EI connection.
	event   func(ei.Event)
	stopped *atomic.Uint32
}

// session is an open portal session with its EI connection.
type session struct {
	path dbus.ObjectPath
	conn *ei.Conn
	// stopped is the number of the last capture whose input the desktop has ended.
	stopped *atomic.Uint32
}

// open opens the session of one portal, with the stored token or by asking the user.
func (b *bus) open(ctx context.Context, k kind, op opener) (s *session, err error) {
	version, err := b.version(ctx, k.iface())
	if err != nil {
		return nil, err
	}
	if version == 0 || k == remote && version < 2 {
		return nil, errNoPortal
	}
	remember := k == remote || version >= 2
	if !remember {
		op.tokens.log("mouse sharing: this version of the desktop asks at every start")
	}
	path, err := b.create(ctx, k, remember)
	if err != nil {
		return nil, err
	}
	op.made(path)
	defer func() {
		if err != nil {
			b.end(path)
		}
	}()
	if remember {
		if err := b.start(ctx, k, path, op); err != nil {
			return nil, err
		}
	}
	var fd dbus.UnixFD
	if err := b.call(ctx, b.o, k.iface()+".ConnectToEIS", path, options{}).Store(&fd); err != nil {
		return nil, fmt.Errorf("ConnectToEIS: %w", err)
	}
	role := ei.Sender
	if k == capture {
		role = ei.Receiver
	}
	unix.CloseOnExec(int(fd))
	conn, err := ei.FromFD(int(fd), role, AppID, op.event)
	if err != nil {
		return nil, err
	}
	return &session{path, conn, op.stopped}, nil
}

// create makes the session. InputCapture before version 2 asks the user here, and at every start.
func (b *bus) create(ctx context.Context, k kind, remember bool) (dbus.ObjectPath, error) {
	o := options{"session_handle_token": dbus.MakeVariant(newToken())}
	var r options
	var err error
	switch {
	case k == remote:
		r, err = b.request(ctx, false, remoteIf+".CreateSession", o, o)
	case remember:
		if err = b.call(ctx, b.o, captureIf+".CreateSession2", o).Store(&r); err != nil {
			err = fmt.Errorf("CreateSession2: %w", err)
		}
	default:
		o["capabilities"] = dbus.MakeVariant(wantDevices)
		r, err = b.request(ctx, true, captureIf+".CreateSession", o, "", o)
		if err == nil && !given(r, "capabilities") {
			err = errRefused
		}
	}
	if err != nil {
		return "", err
	}
	// The documentation says string for one portal and object path for the other.
	switch h := r["session_handle"].Value().(type) {
	case dbus.ObjectPath:
		return h, nil
	case string:
		if p := dbus.ObjectPath(h); p.IsValid() {
			return p, nil
		}
	}
	return "", errors.New("the desktop named no session")
}

// start asks for the devices, with the stored token if there is one, and stores the next token at once.
func (b *bus) start(ctx context.Context, k kind, path dbus.ObjectPath, op opener) error {
	o := options{"persist_mode": dbus.MakeVariant(persist)}
	if err := op.free(); err != nil { // the last moment before a token could be spent
		return err
	}
	if tok := op.tokens.take(k); tok != "" {
		o["restore_token"] = dbus.MakeVariant(tok)
	}
	got := "devices"
	if k == remote { // consent belongs to the choice of devices here, to the start there
		o["types"] = dbus.MakeVariant(wantDevices)
		if _, err := b.request(ctx, false, remoteIf+".SelectDevices", o, path, o); err != nil {
			return err
		}
		o = options{}
	} else {
		got = "capabilities"
		o[got] = dbus.MakeVariant(wantDevices)
	}
	r, err := b.request(ctx, true, k.iface()+".Start", o, path, "", o)
	if err != nil {
		return err
	}
	if tok, _ := r["restore_token"].Value().(string); tok != "" {
		op.tokens.put(k, tok)
	} else {
		op.tokens.log("mouse sharing: the desktop does not remember its permission (%s) and will ask again at the next start; tick the box for it in the dialog", k)
	}
	if !given(r, got) {
		return errRefused // the user left out mouse or keyboard
	}
	return nil
}

// given says whether the user allowed mouse and keyboard.
func given(r options, key string) bool {
	n, _ := r[key].Value().(uint32)
	return n&wantDevices == wantDevices
}

// end closes a session; the desktop may have done so already.
func (b *bus) end(path dbus.ObjectPath) {
	b.c.Object(portalName, path).Call(sessionIf+".Close", dbus.FlagNoReplyExpected)
}

// from says whether a signal comes from the owner of one of the names.
func (b *bus) from(s *dbus.Signal, names ...string) bool {
	return s.Sender != "" && slices.ContainsFunc(names, func(n string) bool { return b.owner(n) == s.Sender })
}
