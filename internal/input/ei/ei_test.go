package ei

import (
	"bytes"
	"errors"
	"io"
	"math"
	"net"
	"os"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/input/ei/eistest"
	"github.com/datlippi/seamwalk/internal/input/ei/frame"
)

// session is a client connected to the fake compositor.
type session struct {
	*Conn
	srv  *eistest.Server
	evs  chan Event
	done chan error
}

// dial connects without waiting for the devices.
func dial(t testing.TB, role Role, opt eistest.Options) *session {
	t.Helper()
	srv, uc, err := eistest.Pair(opt)
	if err != nil {
		t.Fatal(err)
	}
	s := &session{srv: srv, evs: make(chan Event, 1024), done: make(chan error, 1)}
	s.Conn = New(uc, role, "seamwalk", func(e Event) {
		select {
		case s.evs <- e:
		default: // the fuzz target sends more than anyone reads
		}
	})
	go func() { s.done <- s.Run(); close(s.evs) }()
	t.Cleanup(func() { s.Close(); srv.Close() })
	return s
}

// open connects and waits until every device is there.
func open(t testing.TB, role Role, opt eistest.Options) *session {
	t.Helper()
	s := dial(t, role, opt)
	want := map[Role]int{Sender: 3, Receiver: 2}[role]
	for n := 0; n < want; {
		if e := s.next(t); e.Kind == Devices {
			n++
		}
	}
	return s
}

func (s *session) next(t testing.TB) Event {
	t.Helper()
	select {
	case e, ok := <-s.evs:
		if !ok {
			t.Fatalf("connection ended: %v", <-s.done)
		}
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}
	return Event{}
}

func (s *session) expect(t testing.TB, want ...Event) {
	t.Helper()
	for _, w := range want {
		if e := s.next(t); !reflect.DeepEqual(e, w) {
			t.Fatalf("event %+v, want %+v", e, w)
		}
	}
}

// ended waits for Run and returns its reason.
func (s *session) ended(t testing.TB) error {
	t.Helper()
	select {
	case err := <-s.done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("Run does not end")
	}
	return nil
}

// inputs waits for n inputs and checks that the client broke no rule.
func (s *session) inputs(t testing.TB, n int) []eistest.Input {
	t.Helper()
	all := s.srv.Wait(func(v eistest.View) bool { return len(v.Inputs) >= n })
	s.clean(t)
	if !all {
		t.Fatalf("%d inputs expected: %v", n, s.srv.View().Inputs)
	}
	return s.srv.View().Inputs
}

func (s *session) clean(t testing.TB) {
	t.Helper()
	if w := s.srv.View().Wrong; len(w) > 0 {
		t.Fatalf("against the protocol: %v", w)
	}
}

func ok(t testing.TB, errs ...error) {
	t.Helper()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
}

func TestHandshake(t *testing.T) {
	for role, bound := range map[Role]int{Sender: 3, Receiver: 2} { // a receiver leaves the absolute pointer alone
		s := open(t, role, eistest.Options{})
		v := s.srv.View()
		if v.Client["role"] != map[Role]string{Receiver: "1", Sender: "2"}[role] || v.Client["name"] != "seamwalk" ||
			v.Client["ei_connection"] != "1" || v.Client["ei_pingpong"] != "1" || v.Devices != bound {
			t.Errorf("role %d: %+v", role, v)
		}
		if s.Ready() != (role == Sender) {
			t.Errorf("role %d: Ready = %v", role, s.Ready())
		}
		s.srv.Ping()
		if !s.srv.Wait(func(v eistest.View) bool { return v.Pongs == 1 }) {
			t.Error("ping not answered")
		}
		s.clean(t)
	}
}

func TestReceiverGetsEveryInput(t *testing.T) {
	s := open(t, Receiver, eistest.Options{})
	s.srv.Start("pointer", 7)
	s.srv.Start("keyboard", 7)
	s.srv.Event("pointer", "ei_pointer", 1, eistest.Two(-3.5, 8))
	s.srv.Event("pointer", "ei_button", 1, eistest.Code(272, 1))
	s.srv.Event("pointer", "ei_button", 1, eistest.Code(272, 0))
	s.srv.Event("pointer", "ei_scroll", 1, eistest.Two(0, 2.5))
	s.srv.Event("pointer", "ei_scroll", 2, func(w *frame.Writer) { w.Int(0).Int(-120) })
	s.srv.Event("pointer", "ei_scroll", 3, func(w *frame.Writer) { w.Uint(0).Uint(1).Uint(0) })
	s.srv.Event("keyboard", "ei_keyboard", 2, eistest.Code(30, 1))
	s.srv.Mods(1, 2, 4, 3) // depressed, locked, latched, group
	s.srv.Event("keyboard", "ei_keyboard", 2, eistest.Code(30, 0))
	s.srv.Stop("pointer")
	s.srv.Stop("keyboard")
	s.expect(t,
		Event{Kind: Start, Seq: 7}, Event{Kind: Start, Seq: 7},
		Event{Kind: Move, Seq: 7, X: -3.5, Y: 8},
		Event{Kind: Button, Seq: 7, Code: 272, Down: true}, Event{Kind: Button, Seq: 7, Code: 272},
		Event{Kind: Scroll, Seq: 7, Y: 2.5}, Event{Kind: ScrollSteps, Seq: 7, Y: -120}, Event{Kind: ScrollStop, Seq: 7, Y: 1},
		Event{Kind: Key, Seq: 7, Code: 30, Down: true},
		Event{Kind: Mods, Seq: 7, Mods: [4]uint32{1, 4, 2, 3}}, // depressed, latched, locked, group
		Event{Kind: Key, Seq: 7, Code: 30},
		Event{Kind: Stop, Seq: 7}, Event{Kind: Stop, Seq: 7})
}

// Input outside a capture is dropped, and every way a capture can end gives a Stop: KDE and GNOME remove the devices
// without stop_emulating when the desktop's own brake is used.
// mutter sends motion that is no number now and then; the capture must go on.
func TestInvalidNumbersCountAsZero(t *testing.T) {
	s := open(t, Receiver, eistest.Options{})
	s.srv.Start("pointer", 1)
	s.srv.Event("pointer", "ei_pointer", 1, eistest.Two(float32(math.NaN()), 2))
	s.srv.Event("pointer", "ei_scroll", 1, eistest.Two(3, float32(math.Inf(-1))))
	s.expect(t, Event{Kind: Start, Seq: 1}, Event{Kind: Move, Seq: 1, Y: 2}, Event{Kind: Scroll, Seq: 1, X: 3})
}

func TestCaptureAlwaysEndsWithStop(t *testing.T) {
	s := open(t, Receiver, eistest.Options{})
	s.srv.Event("pointer", "ei_pointer", 1, eistest.Two(1, 1)) // before any start
	s.srv.Start("pointer", 1)
	s.srv.Remove("pointer")
	s.srv.Start("keyboard", 1)
	s.srv.Pause("keyboard")
	s.srv.Resume("keyboard")
	s.srv.Event("keyboard", "ei_keyboard", 2, eistest.Code(30, 1)) // resumed, but not started again
	s.srv.Start("keyboard", 2)
	s.srv.Start("keyboard", 3) // a new one without the end of the old
	s.srv.Event("keyboard", "ei_keyboard", 2, eistest.Code(48, 1))
	s.expect(t,
		Event{Kind: Start, Seq: 1}, Event{Kind: Stop, Seq: 1}, Event{Kind: Devices},
		Event{Kind: Start, Seq: 1}, Event{Kind: Stop, Seq: 1}, Event{Kind: Devices}, Event{Kind: Devices},
		Event{Kind: Start, Seq: 2}, Event{Kind: Stop, Seq: 2}, Event{Kind: Start, Seq: 3},
		Event{Kind: Key, Seq: 3, Code: 48, Down: true})
}

func TestKeymapArrives(t *testing.T) {
	s := dial(t, Receiver, eistest.Options{})
	for {
		if e := s.next(t); e.Kind == Keymap {
			if string(e.Keymap) != eistest.Keymap {
				t.Errorf("keymap %q", e.Keymap)
			}
			return
		}
	}
}

func TestSenderInjectsEverything(t *testing.T) {
	s := open(t, Sender, eistest.Options{})
	ok(t, s.MoveTo(1279, 799), s.Move(-3, 2), s.Move(1, 0), s.Button(272, true), s.Button(272, false), s.Scroll(0, 7.5),
		s.ScrollSteps(0, -120), s.ScrollStop(false, true), s.Key(30, true), s.Key(30, false))
	got := s.inputs(t, 13)
	want := []eistest.Input{
		{Device: "absolute", What: "start", A: 1}, {Device: "absolute", What: "motion_absolute", A: 1279, B: 799},
		{Device: "pointer", What: "start", A: 2}, {Device: "pointer", What: "motion", A: -3, B: 2}, {Device: "pointer", What: "motion", A: 1},
		{Device: "pointer", What: "button", A: 272, B: 1}, {Device: "pointer", What: "button", A: 272},
		{Device: "pointer", What: "scroll", B: 7.5}, {Device: "pointer", What: "scroll_discrete", B: -120}, {Device: "pointer", What: "scroll_stop", B: 1},
		{Device: "keyboard", What: "start", A: 3}, {Device: "keyboard", What: "key", A: 30, B: 1}, {Device: "keyboard", What: "key", A: 30},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	for _, f := range []func(a, b float64) error{s.Move, s.MoveTo, s.Scroll} {
		if f(math.NaN(), 0) == nil || f(0, math.Inf(1)) == nil {
			t.Error("invalid number injected")
		}
	}
	s.clean(t)
}

// count returns how often what was injected with these values.
func count(in []eistest.Input, what string, a, b float64) (n int) {
	for _, i := range in {
		if i.What == what && i.A == a && i.B == b {
			n++
		}
	}
	return n
}

// Nothing stays down: ReleaseAll and Close lift what is held; what the desktop has reset itself is not lifted twice.
func TestHeldIsReleased(t *testing.T) {
	s := open(t, Sender, eistest.Options{})
	ok(t, s.Key(42, true), s.Key(42, true), s.Key(30, true), s.Button(273, true), s.ReleaseAll(), s.ReleaseAll())
	in := s.inputs(t, 10)
	if count(in, "key", 42, 1) != 1 || count(in, "key", 42, 0) != 1 || count(in, "key", 30, 0) != 1 || count(in, "button", 273, 0) != 1 ||
		count(in, "stop", 0, 0) != 2 || len(in) != 10 {
		t.Errorf("after ReleaseAll: %v", in)
	}
	ok(t, s.Key(42, false), s.Key(56, true)) // no second release; a new visit starts again
	s.Close()
	s.srv.Wait(func(v eistest.View) bool { return v.Ended })
	s.clean(t)
	if v := s.srv.View(); count(v.Inputs, "key", 56, 0) != 1 || count(v.Inputs, "key", 42, 0) != 1 || !v.Bye {
		t.Errorf("after Close: %+v", v)
	}
	if err := s.ended(t); err != ErrClosed {
		t.Errorf("Run = %v", err)
	}
	if err := s.Key(30, true); err != ErrClosed {
		t.Errorf("Key after Close = %v", err)
	}
	ok(t, s.Close())
}

func TestReleaseGoesToTheDeviceOfThePress(t *testing.T) {
	s := open(t, Sender, eistest.Options{})
	ok(t, s.Button(272, true), s.Key(30, true))
	s.inputs(t, 4)
	s.srv.Remove("pointer")
	s.srv.Pause("keyboard")
	s.expect(t, Event{Kind: Devices}, Event{Kind: Devices})
	if s.Ready() {
		t.Error("ready without pointer and keyboard")
	}
	// The absolute pointer has buttons too, but the press was not made there; the paused keyboard has let go itself.
	ok(t, s.Button(272, false), s.Key(30, false))
	if err := s.Key(31, true); err != ErrNoDevice {
		t.Errorf("Key on a paused keyboard = %v", err)
	}
	if err := s.Move(1, 1); err != ErrNoDevice {
		t.Errorf("Move without pointer = %v", err)
	}
	s.srv.Resume("keyboard")
	s.expect(t, Event{Kind: Devices})
	ok(t, s.Key(30, true), s.Key(30, false))
	in := s.inputs(t, 7)
	if count(in, "button", 272, 0) != 0 || count(in, "key", 30, 1) != 2 || count(in, "key", 30, 0) != 1 {
		t.Errorf("%v", in)
	}
}

func TestMoveToFollowsTheMonitors(t *testing.T) {
	s := open(t, Sender, eistest.Options{Regions: []eistest.Region{{X: 0, Y: 0, W: 100, H: 100}, {X: 100, Y: 50, W: 200, H: 100}}})
	if r := s.Regions(); len(r) != 2 || r[1] != (Region{X: 100, Y: 50, W: 200, H: 100, Scale: 1}) {
		t.Errorf("Regions = %v", r)
	}
	for _, p := range [][2]float64{{0, 0}, {99.5, 99.5}, {100, 50}, {299, 149}} {
		ok(t, s.MoveTo(p[0], p[1]))
	}
	for _, p := range [][2]float64{{-1, 0}, {100, 49}, {300, 60}, {50, 100}} {
		if err := s.MoveTo(p[0], p[1]); err != ErrOutside {
			t.Errorf("MoveTo%v = %v", p, err)
		}
	}
	s.inputs(t, 5)
	s.srv.Remove("absolute") // a monitor changes: the desktop replaces the device
	s.expect(t, Event{Kind: Devices})
	if err := s.MoveTo(1, 1); err != ErrNoDevice {
		t.Errorf("MoveTo without device = %v", err)
	}
	s.srv.Add("absolute", []eistest.Region{{X: 0, Y: 0, W: 500, H: 500}})
	s.expect(t, Event{Kind: Devices})
	ok(t, s.MoveTo(450, 450))
	s.inputs(t, 7)
}

func TestReasonOfTheEnd(t *testing.T) {
	s := open(t, Receiver, eistest.Options{})
	s.srv.Disconnect(0, "")
	var d *Disconnected
	if err := s.ended(t); !errors.As(err, &d) || d.Reason != 0 {
		t.Errorf("on purpose: %v", err)
	}
	s = open(t, Receiver, eistest.Options{})
	s.srv.Disconnect(3, "wrong move")
	if err := s.ended(t); !errors.As(err, &d) || d.Reason != 3 || !strings.Contains(err.Error(), "wrong move") {
		t.Errorf("with a reason: %v", err)
	}
	s = open(t, Sender, eistest.Options{})
	s.srv.Close()
	if err := s.ended(t); !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Errorf("crash: %v", err)
	}
	if err := s.Move(1, 1); err != ErrClosed {
		t.Errorf("Move after the end = %v", err)
	}
}

// The handler may send: the reaction to an event is an injection.
func TestHandlerMaySend(t *testing.T) {
	srv, uc, err := eistest.Pair(eistest.Options{})
	ok(t, err)
	defer srv.Close()
	var c *Conn
	c = New(uc, Sender, "seamwalk", func(e Event) {
		if c.Ready() {
			c.MoveTo(10, 10)
		}
	})
	go c.Run()
	defer c.Close()
	if !srv.Wait(func(v eistest.View) bool { return len(v.Inputs) > 0 }) {
		t.Fatal("no input")
	}
}

// A compositor that hangs must not hold us: the write gives up, and the connection is over.
func TestHangingDesktopEndsTheConnection(t *testing.T) {
	s := open(t, Sender, eistest.Options{})
	s.srv.Stall()
	start, err := time.Now(), error(nil)
	for err == nil && time.Since(start) < 10*time.Second {
		err = s.Move(1, 1)
	}
	if err == nil {
		t.Fatal("the write never gives up")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("gave up after %v", d)
	}
	if err := s.ended(t); err == ErrClosed || !strings.Contains(err.Error(), "does not take our input") {
		t.Errorf("Run = %v", err)
	}
}

func TestConcurrentUse(t *testing.T) {
	s := open(t, Sender, eistest.Options{})
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				s.Move(1, 0)
				s.Key(uint32(30+i), true)
				s.Key(uint32(30+i), false)
				s.Regions()
			}
		}()
	}
	for range 20 {
		s.srv.Pause("keyboard")
		s.srv.Resume("keyboard")
		s.srv.Ping()
	}
	wg.Wait()
	s.Close()
	s.ended(t)
}

// openFDs counts the open file descriptors of this process.
func openFDs(t *testing.T) int {
	es, err := os.ReadDir("/proc/self/fd")
	ok(t, err)
	return len(es)
}

func TestFileDescriptorsAreClosed(t *testing.T) {
	before := openFDs(t)
	for range 3 {
		s := open(t, Receiver, eistest.Options{})
		for range 30 {
			s.srv.Remove("keyboard")
			s.srv.Add("keyboard", nil)
			for s.next(t).Kind != Keymap {
			}
		}
		s.Close()
		s.ended(t)
		s.srv.Close()
	}
	// descriptors nobody asked for
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	ok(t, err)
	c, err := FromFD(fds[0], Receiver, "seamwalk", func(Event) {})
	ok(t, err)
	done := make(chan error, 1)
	go func() { done <- c.Run() }()
	null, err := os.Open("/dev/null")
	ok(t, err)
	var w frame.Writer
	w.Begin(frame.ServerID+99, 0).End() // for an object that does not exist
	for range 20 {
		ok(t, syscall.Sendmsg(fds[1], w.Bytes(), syscall.UnixRights(int(null.Fd()), int(null.Fd())), nil, 0))
	}
	// All but the last two are closed while the connection is still up: before, the two ends, null and ours.
	for i := 0; openFDs(t) > before+3+2 && i < 50; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if n := openFDs(t); n > before+3+2 {
		t.Errorf("%d descriptors nobody asked for stay open", n-before-3)
	}
	null.Close()
	syscall.Close(fds[1])
	<-done
	for i := 0; openFDs(t) > before && i < 50; i++ { // the fake closes its end in the background
		time.Sleep(20 * time.Millisecond)
	}
	if after := openFDs(t); after > before {
		t.Errorf("%d descriptors before, %d after", before, after)
	}
}

func TestFromFDRefusesOtherFiles(t *testing.T) {
	f, err := os.Open("/dev/null")
	ok(t, err)
	defer f.Close()
	fd, err := syscall.Dup(int(f.Fd()))
	ok(t, err)
	if _, err := FromFD(fd, Receiver, "seamwalk", nil); err == nil {
		t.Error("/dev/null accepted")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	ok(t, err)
	defer l.Close()
	tf, err := l.(*net.TCPListener).File()
	ok(t, err)
	defer tf.Close()
	fd, err = syscall.Dup(int(tf.Fd()))
	ok(t, err)
	if _, err := FromFD(fd, Receiver, "seamwalk", nil); err == nil {
		t.Error("TCP socket accepted")
	}
}

// Broken messages end the connection with an error; no panic, no hang, no input from them.
func TestBrokenMessagesEndTheConnection(t *testing.T) {
	msg := func(obj uint64, op uint32, f func(w *frame.Writer)) []byte {
		var w frame.Writer
		w.Begin(obj, op)
		if f != nil {
			f(&w)
		}
		w.End()
		return w.Bytes()
	}
	length := func(b []byte, n byte) []byte { b[8] = n; return b }
	free := frame.ServerID + 500
	for name, make := range map[string]func(s *eistest.Server) []byte{
		"length below the header": func(s *eistest.Server) []byte { return length(msg(s.Seat(), 3, nil), 8) },
		"length not in steps":     func(s *eistest.Server) []byte { return length(msg(s.Seat(), 1, Text("ab")), 23) },
		"length too large": func(s *eistest.Server) []byte {
			b := msg(s.Seat(), 1, Text("ab"))
			copy(b[8:12], []byte{0xfc, 0xff, 0xff, 0x7f})
			return b
		},
		"length not in steps, for nobody": func(s *eistest.Server) []byte {
			return append(length(msg(free, 1, nil), 18), 0, 0)
		},
		"text longer, nothing after it": func(s *eistest.Server) []byte {
			return msg(s.Seat(), 1, func(w *frame.Writer) { w.Uint(4000) })
		},
		"argument missing": func(s *eistest.Server) []byte {
			return msg(s.ID("pointer", ""), 9, func(w *frame.Writer) { w.Uint(1) })
		},
		"argument too many": func(s *eistest.Server) []byte {
			return msg(s.ID("pointer", "ei_pointer"), 1, func(w *frame.Writer) { w.Float(1).Float(1).Float(1) })
		},
		"text longer than given": func(s *eistest.Server) []byte {
			return msg(s.Seat(), 1, func(w *frame.Writer) { w.Uint(4000).Uint(0) })
		},
		"text of 4 GB": func(s *eistest.Server) []byte {
			return msg(s.Seat(), 1, func(w *frame.Writer) { w.Uint(math.MaxUint32).Uint(0) })
		},
		"text without end": func(s *eistest.Server) []byte {
			return msg(s.Seat(), 1, func(w *frame.Writer) { w.Uint(4).Uint(0x41414141) })
		},
		"unknown event":        func(s *eistest.Server) []byte { return msg(s.ID("pointer", "ei_pointer"), 9, nil) },
		"unknown device event": func(s *eistest.Server) []byte { return msg(s.ID("pointer", ""), 77, nil) },
		"keymap without descriptor": func(s *eistest.Server) []byte {
			return msg(s.ID("keyboard", "ei_keyboard"), 1, func(w *frame.Writer) { w.Uint(1).Uint(10) })
		},
		"id of ours": func(s *eistest.Server) []byte { return msg(s.Seat(), 4, func(w *frame.Writer) { w.Long(5).Uint(1) }) },
		"id in use": func(s *eistest.Server) []byte {
			id := s.Seat()
			return msg(id, 4, func(w *frame.Writer) { w.Long(id).Uint(1) })
		},
		"version too new": func(s *eistest.Server) []byte {
			return msg(s.Seat(), 4, func(w *frame.Writer) { w.Long(free).Uint(2) })
		},
		"interface too late": func(s *eistest.Server) []byte {
			return msg(s.ID("keyboard", ""), 5, func(w *frame.Writer) { w.Long(free).Text("ei_pointer").Uint(1) })
		},
		"interface unknown": func(s *eistest.Server) []byte {
			return msg(s.ID("keyboard", ""), 5, func(w *frame.Writer) { w.Long(free).Text("ei_touchscreen").Uint(1) })
		},
		"region too late": func(s *eistest.Server) []byte {
			return msg(s.ID("pointer", ""), 4, func(w *frame.Writer) { w.Uint(0).Uint(0).Uint(1).Uint(1).Float(1) })
		},
		"endless devices": func(s *eistest.Server) []byte {
			var b []byte
			for i := range uint64(2000) {
				b = append(b, msg(s.Seat(), 4, func(w *frame.Writer) { w.Long(free + i).Uint(1) })...)
			}
			return b
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := open(t, Receiver, eistest.Options{})
			s.srv.Start("pointer", 1)
			s.expect(t, Event{Kind: Start, Seq: 1})
			s.srv.Bytes(make(s.srv))
			err := s.ended(t)
			if err == nil || errors.Is(err, io.EOF) || err == ErrClosed || !strings.HasPrefix(err.Error(), "ei: ") {
				t.Errorf("Run = %v", err)
			}
			for e := range s.evs {
				if e.Kind != Devices {
					t.Errorf("event from it: %+v", e)
				}
			}
		})
	}
	t.Run("input to a sender", func(t *testing.T) {
		s := open(t, Sender, eistest.Options{})
		s.srv.Event("pointer", "ei_pointer", 1, eistest.Two(1, 1))
		if err := s.ended(t); err == nil || errors.Is(err, io.EOF) {
			t.Errorf("Run = %v", err)
		}
	})
	t.Run("half a message", func(t *testing.T) {
		s := open(t, Receiver, eistest.Options{})
		s.srv.Bytes(msg(s.srv.Seat(), 1, Text("name"))[:20])
		s.srv.Close()
		if err := s.ended(t); err == nil {
			t.Error("no error")
		}
	})
}

func TestBrokenKeymapIsRefused(t *testing.T) {
	s := dial(t, Receiver, eistest.Options{Keymap: strings.Repeat("x", 2*maxKeymap)})
	if err := s.ended(t); err == nil || !strings.Contains(err.Error(), "keymap") {
		t.Errorf("keymap of 2 MiB: %v", err)
	}
}

// Text gives a text as the only argument.
func Text(s string) func(*frame.Writer) { return func(w *frame.Writer) { w.Text(s) } }

// A message for an object that is gone is skipped, as libei does it.
func TestMessageForUnknownObjectIsSkipped(t *testing.T) {
	s := open(t, Receiver, eistest.Options{})
	id := s.srv.ID("pointer", "ei_pointer")
	s.srv.Remove("pointer")
	s.expect(t, Event{Kind: Devices})
	s.srv.Raw(id, 1, eistest.Two(1, 1))
	s.srv.Raw(frame.ServerID+900, 44, Text(strings.Repeat("x", 40000)))
	s.srv.Start("keyboard", 4)
	s.expect(t, Event{Kind: Start, Seq: 4})
}

// Messages may arrive in pieces of any size.
func TestMessagesInPieces(t *testing.T) {
	s := open(t, Receiver, eistest.Options{})
	s.srv.Start("pointer", 1)
	s.expect(t, Event{Kind: Start, Seq: 1})
	var w frame.Writer
	id := s.srv.ID("pointer", "ei_pointer")
	for i := range 5 {
		w.Begin(id, 1).Float(float32(i)).Float(0).End()
	}
	for b := range bytes.SplitAfterSeq(w.Bytes(), nil) { // byte by byte
		s.srv.Bytes(b)
	}
	for i := range 5 {
		s.expect(t, Event{Kind: Move, Seq: 1, X: float64(i)})
	}
}

// FuzzRead: whatever the desktop sends after a proper start, Run ends when the connection ends; no panic, no hang.
//
//	go test -run '^$' -fuzz '^FuzzRead$' -fuzztime 10m -parallel 4 ./internal/input/ei/
func FuzzRead(f *testing.F) {
	id := func(n uint64) uint64 { return frame.ServerID + n } // 0 connection, 1 seat, then devices and interfaces
	for op := range uint32(13) {
		for _, o := range []uint64{0, 1, 2, 3, 4, 5, 6, 7} {
			var w frame.Writer
			w.Begin(id(o), op).Uint(1).Uint(2).Uint(3).Uint(4).End()
			f.Add(w.Bytes(), o%2 == 0)
		}
	}
	var w frame.Writer
	w.Begin(id(1), 4).Long(id(50)).Uint(1).End()
	w.Begin(id(50), 5).Long(id(51)).Text("ei_keyboard").Uint(1).End()
	w.Begin(id(50), 6).End()
	w.Begin(id(50), 7).Uint(9).End()
	w.Begin(id(50), 9).Uint(9).Uint(1).End()
	w.Begin(id(51), 2).Uint(30).Uint(1).End()
	w.Begin(id(50), 0).Uint(10).End()
	f.Add(w.Bytes(), false)
	f.Add([]byte{}, true)
	f.Fuzz(func(t *testing.T, data []byte, sender bool) {
		role := Receiver
		if sender {
			role = Sender
		}
		s := open(t, role, eistest.Options{})
		if sender {
			s.Key(30, true)
		}
		s.srv.Bytes(data)
		s.srv.Close()
		if err := s.ended(t); err == nil {
			t.Error("Run ends without a reason")
		}
	})
}
