// Package eistest plays the compositor's side of the EI protocol for tests (an EIS server). It offers one seat with a
// relative pointer, a keyboard and an absolute pointer, as KWin and mutter do, lets tests send any event, and notes
// both what the client asked for and what it did against the rules of the protocol.
package eistest

import (
	"fmt"
	"net"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/datlippi/seamwalk/internal/input/ei/frame"
	"golang.org/x/sys/unix"
)

// Keymap is what the keyboard hands out unless Options say otherwise.
const Keymap = "xkb_keymap {\n\txkb_keycodes { };\n};\n"

// Region of the absolute pointer.
type Region struct{ X, Y, W, H uint32 }

// Options of a server; the zero value is a desktop with one monitor of 1280x800.
type Options struct {
	Regions []Region
	Keymap  string
	Silent  bool // answers nothing at all
}

// Input is something the client injected, in the words of the protocol: "motion", "motion_absolute", "scroll",
// "scroll_discrete", "scroll_stop", "button", "key", "start", "stop".
type Input struct {
	Device string // "pointer", "keyboard", "absolute"
	What   string
	A, B   float64
}

// The interfaces of the devices, and the bits the seat gives them.
var (
	caps    = []string{"ei_pointer", "ei_pointer_absolute", "ei_scroll", "ei_button", "ei_keyboard"}
	devices = []struct {
		name   string
		main   string // created when the client binds this one
		ifaces []string
	}{
		{"pointer", "ei_pointer", []string{"ei_pointer", "ei_scroll", "ei_button"}},
		{"keyboard", "ei_keyboard", []string{"ei_keyboard"}},
		{"absolute", "ei_pointer_absolute", []string{"ei_pointer_absolute", "ei_scroll", "ei_button"}},
	}
)

type obj struct {
	iface string
	dev   *dev
}

type dev struct {
	name      string
	id        uint64
	ifaces    map[string]uint64
	resumed   bool
	emulating bool
	unframed  bool
	down      map[string]bool
}

// Server is the compositor's side of one connection.
type Server struct {
	opt Options
	c   *net.UnixConn

	mu      sync.Mutex
	cond    *sync.Cond
	next    uint64
	serial  uint32
	objects map[uint64]*obj
	devs    map[string]*dev
	client  map[string]string // name, role and versions the client gave
	bound   uint64
	seat    uint64
	conn    uint64
	inputs  []Input
	wrong   []string
	pongs   int
	bye     bool
	ended   bool
}

// Pair starts a server and returns the client's end of the socket.
func Pair(opt Options) (*Server, *net.UnixConn, error) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	var cs [2]*net.UnixConn
	for i, fd := range fds {
		f := os.NewFile(uintptr(fd), "eis")
		c, err := net.FileConn(f)
		f.Close()
		if err != nil {
			return nil, nil, err
		}
		cs[i] = c.(*net.UnixConn)
	}
	if opt.Regions == nil {
		opt.Regions = []Region{{0, 0, 1280, 800}}
	}
	if opt.Keymap == "" {
		opt.Keymap = Keymap
	}
	s := &Server{opt: opt, c: cs[0], next: frame.ServerID, objects: map[uint64]*obj{0: {iface: "ei_handshake"}},
		devs: map[string]*dev{}, client: map[string]string{}}
	s.cond = sync.NewCond(&s.mu)
	if !opt.Silent {
		s.Raw(0, 0, func(w *frame.Writer) { w.Uint(1) })
		go s.loop()
	}
	return s, cs[1], nil
}

// Close ends the connection without a word, like a compositor that crashed.
func (s *Server) Close() { s.c.Close() }

// Stall stops reading for good, like a compositor that hangs. The connection stays open.
func (s *Server) Stall() { s.c.SetReadDeadline(time.Now()) }

// Raw sends any message, also a wrong one.
func (s *Server) Raw(object uint64, opcode uint32, args func(w *frame.Writer)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.raw(object, opcode, args)
}

func (s *Server) raw(object uint64, opcode uint32, args func(w *frame.Writer)) {
	var w frame.Writer
	w.Begin(object, opcode)
	if args != nil {
		args(&w)
	}
	w.End()
	s.c.Write(w.Bytes())
}

// Bytes sends bytes that need not be a message.
func (s *Server) Bytes(b []byte) { s.c.Write(b) }

// ID returns the object id of an interface of a device ("" = the device itself), 0 if there is none.
func (s *Server) ID(device, iface string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.devs[device]
	switch {
	case d == nil:
		return 0
	case iface == "":
		return d.id
	}
	return d.ifaces[iface]
}

// Seat and Connection return the object ids of the seat and the connection.
func (s *Server) Seat() uint64       { s.mu.Lock(); defer s.mu.Unlock(); return s.seat }
func (s *Server) Connection() uint64 { s.mu.Lock(); defer s.mu.Unlock(); return s.conn }

func (s *Server) newID(iface string, d *dev) uint64 {
	id := s.next
	s.next++
	s.objects[id] = &obj{iface, d}
	return id
}

func (s *Server) tick() uint32 { s.serial++; return s.serial }

// Event sends an input event of a device: opcode and arguments of the protocol, followed by a frame.
func (s *Server) Event(device, iface string, opcode uint32, args func(w *frame.Writer)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.devs[device]
	s.raw(d.ifaces[iface], opcode, args)
	s.raw(d.id, 11, func(w *frame.Writer) { w.Uint(s.tick()).Long(1) })
}

// Two gives two numbers as arguments.
func Two(a, b float32) func(*frame.Writer) {
	return func(w *frame.Writer) { w.Float(a).Float(b) }
}

// Code gives a code and a state as arguments.
func Code(code, state uint32) func(*frame.Writer) {
	return func(w *frame.Writer) { w.Uint(code).Uint(state) }
}

// Start, Stop, Pause and Resume act on one device.
func (s *Server) Start(device string, seq uint32) {
	s.device(device, 9, func(w *frame.Writer) { w.Uint(s.tick()).Uint(seq) })
}
func (s *Server) Stop(device string) {
	s.device(device, 10, func(w *frame.Writer) { w.Uint(s.tick()) })
}
func (s *Server) Pause(device string) {
	s.device(device, 8, func(w *frame.Writer) { w.Uint(s.tick()) })
}
func (s *Server) Resume(device string) {
	s.device(device, 7, func(w *frame.Writer) { w.Uint(s.tick()) })
}

func (s *Server) device(name string, op uint32, args func(w *frame.Writer)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.devs[name]
	if op == 7 || op == 8 {
		d.resumed, d.emulating, d.down = op == 7, false, map[string]bool{}
	}
	s.raw(d.id, op, args)
}

// Remove takes a device away in the order libeis does it: first its interfaces, then the device.
func (s *Server) Remove(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.devs[name]
	for _, i := range caps {
		if id := d.ifaces[i]; id != 0 {
			s.raw(id, 0, func(w *frame.Writer) { w.Uint(s.tick()) })
			delete(s.objects, id)
		}
	}
	s.raw(d.id, 0, func(w *frame.Writer) { w.Uint(s.tick()) })
	delete(s.objects, d.id)
	delete(s.devs, name)
}

// Add creates a device again, for example after Remove, with the regions given (nil = those of the options).
func (s *Server) Add(name string, regions []Region) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if regions != nil {
		s.opt.Regions = regions
	}
	s.add(name)
}

func (s *Server) add(name string) {
	for _, t := range devices {
		if t.name != name {
			continue
		}
		d := &dev{name: name, ifaces: map[string]uint64{}, down: map[string]bool{}, resumed: true}
		d.id = s.newID("ei_device", d)
		s.devs[name] = d
		s.raw(s.seat, 4, func(w *frame.Writer) { w.Long(d.id).Uint(1) })
		s.raw(d.id, 1, func(w *frame.Writer) { w.Text("test " + name) })
		s.raw(d.id, 2, func(w *frame.Writer) { w.Uint(1) })
		if name == "absolute" {
			for _, r := range s.opt.Regions {
				s.raw(d.id, 4, func(w *frame.Writer) { w.Uint(r.X).Uint(r.Y).Uint(r.W).Uint(r.H).Float(1) })
			}
		}
		for _, i := range t.ifaces {
			if s.bound&(1<<index(i)) == 0 {
				continue
			}
			id := s.newID(i, d)
			d.ifaces[i] = id
			s.raw(d.id, 5, func(w *frame.Writer) { w.Long(id).Text(i).Uint(1) })
			if i == "ei_keyboard" {
				s.keymap(id, s.opt.Keymap)
			}
		}
		s.raw(d.id, 6, nil)
		s.raw(d.id, 7, func(w *frame.Writer) { w.Uint(s.tick()) })
	}
	s.cond.Broadcast()
}

func index(iface string) int {
	for i, c := range caps {
		if c == iface {
			return i
		}
	}
	return 63
}

// keymap sends the text in a memfd, the way compositors do it.
func (s *Server) keymap(id uint64, text string) {
	fd, err := unix.MemfdCreate("keymap", unix.MFD_CLOEXEC)
	if err != nil {
		s.wrong = append(s.wrong, "memfd: "+err.Error())
		return
	}
	defer unix.Close(fd)
	unix.Write(fd, append([]byte(text), 0))
	var w frame.Writer
	w.Begin(id, 1).Uint(1).Uint(uint32(len(text) + 1)).End()
	s.c.WriteMsgUnix(w.Bytes(), syscall.UnixRights(fd), nil)
}

// Mods sends the state of the modifiers in the order of the protocol.
func (s *Server) Mods(depressed, locked, latched, group uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.raw(s.devs["keyboard"].ifaces["ei_keyboard"], 3, func(w *frame.Writer) {
		w.Uint(s.tick()).Uint(depressed).Uint(locked).Uint(latched).Uint(group)
	})
}

// Ping asks the client for a sign of life; Pongs counts the answers.
func (s *Server) Ping() {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.newID("ei_pingpong", nil)
	s.raw(s.conn, 3, func(w *frame.Writer) { w.Long(id).Uint(1) })
}

// Disconnect sends the client away with a reason.
func (s *Server) Disconnect(reason uint32, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.raw(s.conn, 0, func(w *frame.Writer) {
		w.Uint(s.serial).Uint(reason)
		if text == "" {
			w.Uint(0)
		} else {
			w.Text(text)
		}
	})
	s.c.CloseWrite()
}

// Wait waits up to 5 s until ok holds; ok runs with the state locked and gets it as a View.
func (s *Server) Wait(ok func(v View) bool) bool {
	late := false
	t := time.AfterFunc(5*time.Second, func() { s.mu.Lock(); late = true; s.mu.Unlock(); s.cond.Broadcast() })
	defer t.Stop()
	s.mu.Lock()
	defer s.mu.Unlock()
	for !ok(s.view()) {
		if late {
			return false
		}
		s.cond.Wait()
	}
	return true
}

// View is a copy of what the server knows.
type View struct {
	Client  map[string]string
	Devices int
	Inputs  []Input
	Wrong   []string // violations of the protocol by the client
	Pongs   int
	Bye     bool // the client said goodbye
	Ended   bool // the connection is over
}

// View returns the current state.
func (s *Server) View() View { s.mu.Lock(); defer s.mu.Unlock(); return s.view() }

func (s *Server) view() View {
	cl := map[string]string{}
	for k, v := range s.client {
		cl[k] = v
	}
	return View{Client: cl, Devices: len(s.devs), Inputs: append([]Input(nil), s.inputs...),
		Wrong: append([]string(nil), s.wrong...), Pongs: s.pongs, Bye: s.bye, Ended: s.ended}
}

func (s *Server) loop() {
	r := frame.NewReader(s.c)
	defer r.Close()
	for {
		m, err := r.Next()
		s.mu.Lock()
		if err == nil {
			s.request(m)
			if err := m.Done(); err != nil {
				s.bad("object %#x request %d: %v", m.Object, m.Opcode, err)
			}
		} else {
			s.ended = true
		}
		s.cond.Broadcast()
		s.mu.Unlock()
		if err != nil {
			return
		}
	}
}

func (s *Server) bad(f string, a ...any) { s.wrong = append(s.wrong, fmt.Sprintf(f, a...)) }

func (s *Server) request(m *frame.Message) {
	o := s.objects[m.Object]
	if o == nil {
		s.raw(s.conn, 2, func(w *frame.Writer) { w.Uint(s.serial).Long(m.Object) })
		for range 8 { // the arguments do not matter any more
			m.Uint()
		}
		*m = frame.Message{Object: m.Object, Opcode: m.Opcode}
		return
	}
	switch o.iface {
	case "ei_handshake":
		s.handshake(m)
	case "ei_connection":
		if m.Opcode == 1 {
			s.bye = true
			return
		}
		id, _ := m.Long(), m.Uint() // sync
		s.raw(id, 0, func(w *frame.Writer) { w.Long(0) })
	case "ei_pingpong":
		m.Long()
		s.pongs++
		delete(s.objects, m.Object)
	case "ei_seat":
		if m.Opcode != 1 {
			return
		}
		mask := m.Long()
		if mask&^(1<<len(caps)-1) != 0 {
			s.bad("bind with unknown bits %#x", mask)
		}
		s.bound = mask
		for _, t := range devices {
			if s.devs[t.name] == nil && mask&(1<<index(t.main)) != 0 {
				s.add(t.name)
			}
		}
	default:
		s.input(m, o)
	}
}

func (s *Server) handshake(m *frame.Message) {
	switch m.Opcode {
	case 0:
		s.client["handshake"] = fmt.Sprint(m.Uint())
	case 1:
		delete(s.objects, 0)
		s.conn = s.newID("ei_connection", nil)
		s.raw(0, 2, func(w *frame.Writer) { w.Uint(s.tick()).Long(s.conn).Uint(1) })
		s.seat = s.newID("ei_seat", nil)
		s.raw(s.conn, 1, func(w *frame.Writer) { w.Long(s.seat).Uint(1) })
		s.raw(s.seat, 1, func(w *frame.Writer) { w.Text("default") })
		for i, c := range caps {
			s.raw(s.seat, 2, func(w *frame.Writer) { w.Long(1 << i).Text(c) })
		}
		s.raw(s.seat, 3, nil)
	case 2:
		s.client["role"] = fmt.Sprint(m.Uint())
	case 3:
		s.client["name"] = m.Text()
	case 4:
		n := m.Text()
		s.client[n] = fmt.Sprint(m.Uint())
	default:
		s.bad("handshake request %d", m.Opcode)
	}
}

func (s *Server) input(m *frame.Message, o *obj) {
	d := o.dev
	note := func(what string, a, b float64) { s.inputs = append(s.inputs, Input{d.name, what, a, b}) }
	if m.Opcode == 0 {
		return // release
	}
	if s.client["role"] != "2" {
		s.bad("a receiver sends request %d on %s", m.Opcode, o.iface)
	}
	if o.iface == "ei_device" {
		last := m.Uint()
		if last > s.serial {
			s.bad("serial %d was never sent", last)
		}
		switch m.Opcode {
		case 1:
			if !d.resumed || d.emulating {
				s.bad("start on %s at the wrong time", d.name)
			}
			d.emulating = true
			note("start", float64(m.Uint()), 0)
		case 2:
			if !d.emulating {
				s.bad("stop on %s without start", d.name)
			}
			if d.unframed {
				s.bad("stop on %s before the frame", d.name)
			}
			d.emulating = false
			note("stop", 0, 0)
		case 3:
			if t := m.Long(); t == 0 {
				s.bad("frame without time")
			}
			if !d.unframed {
				s.bad("empty frame on %s", d.name)
			}
			d.unframed = false
		default:
			s.bad("device request %d", m.Opcode)
		}
		return
	}
	if !d.emulating {
		s.bad("input on %s without start", d.name)
	}
	d.unframed = true
	switch o.iface + fmt.Sprint(m.Opcode) {
	case "ei_pointer1":
		note("motion", m.Float(), m.Float())
	case "ei_pointer_absolute1":
		note("motion_absolute", m.Float(), m.Float())
	case "ei_scroll1":
		note("scroll", m.Float(), m.Float())
	case "ei_scroll2":
		note("scroll_discrete", float64(m.Int()), float64(m.Int()))
	case "ei_scroll3":
		note("scroll_stop", float64(m.Uint()), float64(m.Uint()))
		m.Uint()
	case "ei_button1", "ei_keyboard1":
		what := map[string]string{"ei_button": "button", "ei_keyboard": "key"}[o.iface]
		code, state := m.Uint(), m.Uint()
		k := fmt.Sprint(what, code)
		if d.down[k] == (state == 1) {
			s.bad("%s %d on %s is already in state %d", what, code, d.name, state)
		}
		d.down[k] = state == 1
		note(what, float64(code), float64(state))
	default:
		s.bad("request %d on %s", m.Opcode, o.iface)
	}
}
