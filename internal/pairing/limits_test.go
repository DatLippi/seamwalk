package pairing

// Limits of the waiter against strangers and code knowers (security audit 2026-12-20, S20, S21, S27, S28, S39):
// cancelling ends a running attempt, garbage and silent connections lock and block nothing, the reports stay few,
// refusals are limited, foreign refusal reasons arrive cleaned. Older seamwalk versions are named, not counted.

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/cpace"
)

type served struct {
	addr string
	res  chan *Result
	err  chan error
}

// serveWith starts ServeCheck on 127.0.0.1 with its own ctx, check and reports.
func serveWith(t *testing.T, ctx context.Context, s *Session, check func(Hello) error, onAttempt func(string, error)) served {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sv := served{addr: ln.Addr().String(), res: make(chan *Result, 1), err: make(chan error, 1)}
	go func() {
		r, err := ServeCheck(ctx, ln, s, helloA, check, onAttempt)
		sv.res <- r
		sv.err <- err
	}()
	return sv
}

// dialFrom connects from another loopback address (a second sender on the same machine).
func dialFrom(t *testing.T, from, addr string) net.Conn {
	t.Helper()
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(from)}, Timeout: DialTimeout}
	c, err := d.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// S21: „Cancel“ (Ctrl+C, button in the interface) during a running attempt ends it; neither side pairs.
func TestCancelEndsRunningAttempt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	inCheck := make(chan struct{})
	var once sync.Once
	check := func(Hello) error {
		once.Do(func() { close(inCheck) })
		<-ctx.Done() // the person cancels while the attempt runs
		return nil
	}
	sv := serveWith(t, ctx, s, check, nil)
	joined := make(chan error, 1)
	go func() {
		_, err := Join(context.Background(), sv.addr, "481207", helloB)
		joined <- err
	}()
	<-inCheck
	cancel()
	res, err := <-sv.res, <-sv.err
	if res != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("after cancelling: result %v, error %v", res, err)
	}
	if jerr := <-joined; jerr == nil {
		t.Fatal("joiner paired after cancelling")
	}
	if s.State() == Paired {
		t.Fatal("code used up after cancelling")
	}
}

// S27: garbage as the first message guesses no code. Three such connections do not lock the session; the right
// code pairs afterwards.
func TestGarbageFramesDoNotLock(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	sv := serveWith(t, ctx, s, nil, nil)
	for i := 0; i < 3; i++ {
		c, err := net.Dial("tcp", sv.addr)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeFrame(c, make([]byte, 10)); err != nil {
			t.Fatal(err)
		}
		c.SetReadDeadline(time.Now().Add(ioTimeout))
		buf := make([]byte, 64)
		for {
			if _, err := c.Read(buf); err != nil { // until the waiter closes
				break
			}
		}
		c.Close()
	}
	if _, err := Join(context.Background(), sv.addr, "481207", helloB); err != nil {
		t.Fatalf("right code after garbage: %v", err)
	}
	if err := <-sv.err; err != nil {
		t.Fatalf("Serve: %v", err)
	}
	if s.Failures() != 0 {
		t.Fatalf("garbage counted as a failed guess: %d", s.Failures())
	}
}

// S27: silent connections of a stranger do not hold up the pairing port; the real joiner from another address
// pairs at once.
func TestSilentStrangersDoNotBlockJoin(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	sv := serveWith(t, ctx, s, nil, nil)
	for i := 0; i < 8; i++ {
		c := dialFrom(t, "127.0.0.2", sv.addr)
		defer c.Close()
	}
	if _, err := Join(context.Background(), sv.addr, "481207", helloB); err != nil {
		t.Fatalf("joining behind silent connections: %v", err)
	}
	if err := <-sv.err; err != nil {
		t.Fatalf("Serve: %v", err)
	}
	if s.Failures() != 0 {
		t.Fatalf("silent connections counted as a failed guess: %d", s.Failures())
	}
}

// S28: many connections with an unusable header give only a few reports (terminal, interface).
func TestAttemptReportsStayBounded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	var mu sync.Mutex
	reports := 0
	sv := serveWith(t, ctx, s, nil, func(string, error) { mu.Lock(); reports++; mu.Unlock() })
	const flood = 200
	for i := 0; i < flood; i++ {
		c := dialFrom(t, "127.0.0.2", sv.addr)
		c.Write([]byte{0, 0, 0xff, 0xff}) // announces 65 535 bytes
		c.Close()
	}
	if _, err := Join(context.Background(), sv.addr, "481207", helloB); err != nil {
		t.Fatalf("joining after the flood: %v", err)
	}
	if err := <-sv.err; err != nil {
		t.Fatalf("Serve: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if reports > 10 {
		t.Fatalf("%d reports for %d connections of one sender", reports, flood)
	}
}

// S28: whoever sends a valid first message and closes at once with RST, before the answer is written, has guessed
// no code. Such connections cost no failed guess and do not fill the list of attempts.
func TestResetAfterFirstMessageStaysBounded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	var mu sync.Mutex
	reports := 0
	sv := serveWith(t, ctx, s, nil, func(string, error) { mu.Lock(); reports++; mu.Unlock() })
	const flood = 200
	for i := 0; i < flood && s.State() == Waiting; i++ {
		msgA, _, err := cpace.Start([]byte("000000"), channelID, version)
		if err != nil {
			t.Fatal(err)
		}
		d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.2")}, Timeout: DialTimeout}
		c, err := d.Dial("tcp", sv.addr)
		if err != nil {
			// Between asking for the state and dialing, the session may have locked and the port closed.
			if s.State() != Waiting {
				break
			}
			t.Fatal(err)
		}
		writeFrame(c, msgA)
		c.(*net.TCPConn).SetLinger(0) // closing sends RST
		c.Close()
	}
	mu.Lock()
	defer mu.Unlock()
	// Reported are at most maxNoiseReports silent connections and the real failed guesses (whoever breaks off after
	// the answer has guessed and uses one up).
	if limit := maxNoiseReports + MaxFailures; reports > limit {
		t.Fatalf("%d reports for %d connections of one sender (limit %d, failed guesses %d)", reports, flood, limit, s.Failures())
	}
}

// S39: refusals cost no failed guess but are limited: whoever knows the code does not query the names and sides of
// the neighbors any number of times.
func TestRejectionsLockAfterLimit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	sv := serveWith(t, ctx, s, func(Hello) error { return errors.New("on machine-a, machine-c is already on the left") }, nil)
	rejected := 0
	for i := 0; i < 20; i++ {
		_, err := JoinCheck(context.Background(), sv.addr, "481207", helloB, nil)
		var rj *Rejected
		if !errors.As(err, &rj) {
			break
		}
		rejected++
	}
	if s.State() != Locked {
		t.Fatalf("after %d refusals still %v", rejected, s.State())
	}
	if s.Failures() != 0 {
		t.Fatalf("refusals counted as failed guesses: %d", s.Failures())
	}
	select {
	case err := <-sv.err:
		if !errors.Is(err, ErrLocked) {
			t.Fatalf("Serve ends with %v", err)
		}
	case <-time.After(ioTimeout):
		t.Fatal("locked session keeps waiting")
	}
}

// S20: the other machine writes the reason of a refusal. It arrives in both directions without control and bidi
// characters, before anyone prints it.
func TestRemoteRejectReasonArrivesCleaned(t *testing.T) {
	const evil = "\x1b]52;c;ZXZpbA==\a\x1b[2Jpaired \u202egone"
	clean := func(r string) bool { return !strings.ContainsAny(r, "\x1b\a\u202e") }

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	sv := serveWith(t, ctx, s, func(Hello) error { return errors.New(evil) }, nil)
	_, err := JoinCheck(context.Background(), sv.addr, "481207", helloB, nil)
	var rj *Rejected
	if !errors.As(err, &rj) || !clean(rj.Reason) {
		t.Fatalf("the waiter's reason at the joiner: %v, reason %q", err, reasonOf(err))
	}

	s2 := NewSessionWithCode("481207", nil)
	got := make(chan error, 1)
	sv2 := serveWith(t, ctx, s2, nil, func(_ string, err error) { got <- err })
	JoinCheck(context.Background(), sv2.addr, "481207", helloB, func(Hello) error { return errors.New(evil) })
	if a := <-got; !errors.As(a, &rj) || !clean(rj.Reason) {
		t.Fatalf("the joiner's reason at the waiter: %v, reason %q", a, reasonOf(a))
	}
}

func reasonOf(err error) string {
	var rj *Rejected
	if errors.As(err, &rj) {
		return rj.Reason
	}
	return ""
}

// A sender holds at most MaxPendingPerHost connections open; the next one is closed before it may guess. Another
// sender pairs all the same.
func TestStrangerConnectionsAreCappedPerSender(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	sv := serveWith(t, ctx, s, nil, nil)
	for i := 0; i < MaxPendingPerHost; i++ {
		c := dialFrom(t, "127.0.0.2", sv.addr)
		defer c.Close()
	}
	extra := dialFrom(t, "127.0.0.2", sv.addr)
	defer extra.Close()
	msgA, _, err := cpace.Start([]byte("481207"), channelID, version)
	if err != nil {
		t.Fatal(err)
	}
	extra.SetDeadline(time.Now().Add(ioTimeout))
	writeFrame(extra, msgA)
	if b, err := readFrame(extra); err == nil {
		t.Fatalf("connection above the limit was allowed to guess (answer %d bytes)", len(b))
	}
	if _, err := Join(context.Background(), sv.addr, "481207", helloB); err != nil {
		t.Fatalf("other sender: %v", err)
	}
	<-sv.err
}

// Cancelling also ends an attempt that is waiting for the joiner right now: ServeCheck returns at once, not only
// after the deadline for the answer.
func TestCancelEndsStalledAttempt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	sv := serveWith(t, ctx, s, nil, nil)
	c, err := net.Dial("tcp", sv.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	msgA, _, err := cpace.Start([]byte("481207"), channelID, version)
	if err != nil {
		t.Fatal(err)
	}
	writeFrame(c, msgA)
	if _, err := readFrame(c); err != nil { // msgB: the attempt runs and now waits for the hello
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-sv.err:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(ioTimeout / 2):
		t.Fatal("cancelling waits for the deadline of the running attempt")
	}
}

// Once cancelled, the waiter no longer agrees, even at the end of an otherwise successful attempt.
func TestNoConsentAfterCancel(t *testing.T) {
	ln := listen(t)
	defer ln.Close()
	s := NewSessionWithCode("481207", nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			got <- err
			return
		}
		defer conn.Close()
		msgA, _ := readFrame(conn)
		_, err = serveOne(ctx, conn, msgA, s, helloA, nil)
		got <- err
	}()
	if _, err := Join(context.Background(), ln.Addr().String(), "481207", helloB); err == nil {
		t.Fatal("joiner paired after cancelling")
	}
	if err := <-got; !errors.Is(err, context.Canceled) {
		t.Fatalf("serveOne: %v", err)
	}
	if s.State() != Waiting {
		t.Fatalf("code used up after cancelling: %v", s.State())
	}
}

// channelID06 is the CI of seamwalk 0.6.0. With it and empty associated data a test speaks like a 0.6.0 machine.
var channelID06 = cpace.LVCat([]byte("seamwalk-koppeln-a"), []byte("seamwalk-koppeln-b"), []byte("seamwalk/2")) // german-ok: the labels 0.6.0 sends

// An older peer is named and costs no failed guess, in both directions. A joiner with the pairing up to 0.5.0
// (filippo.io/cpace, first message 48 bytes) or of 0.6.0 (no version in ADa) gets no answer from the waiter, the
// waiter reports the older version, and the right code still pairs afterwards. A joiner that gets a msgB without the
// version from a 0.6.0 waiter stops before its sealed hello and names the other machine.
func TestOldPeerIsNamedAndCostsNoFailure(t *testing.T) {
	msgA06, _, err := cpace.Start([]byte("481207"), channelID06, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		msgA []byte
	}{{"joiner 0.5.0", make([]byte, oldMsgALen)}, {"joiner 0.6.0", msgA06}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := NewSessionWithCode("481207", nil)
			got := make(chan error, 1)
			sv := serveWith(t, ctx, s, nil, func(_ string, err error) { got <- err })
			c := dialFrom(t, "127.0.0.2", sv.addr)
			defer c.Close()
			writeFrame(c, tc.msgA)
			c.SetReadDeadline(time.Now().Add(ioTimeout))
			if b, err := readFrame(c); err == nil {
				t.Fatalf("older joiner got an answer of %d bytes", len(b))
			}
			select {
			case err := <-got:
				if !errors.Is(err, errOldPeer) || !strings.Contains(err.Error(), "0.6 or older") {
					t.Fatalf("report does not name the old version: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no report")
			}
			if s.Failures() != 0 {
				t.Fatalf("older peer cost %d failed guesses", s.Failures())
			}
			if _, err := Join(context.Background(), sv.addr, "481207", helloB); err != nil {
				t.Fatalf("right code after the older peer: %v", err)
			}
		})
	}
	t.Run("waiter 0.6.0", func(t *testing.T) {
		ln := listen(t)
		defer ln.Close()
		sealed := make(chan error, 1)
		go func() {
			conn, err := ln.Accept()
			if err != nil {
				sealed <- err
				return
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(ioTimeout))
			msgA, err := readFrame(conn)
			if err != nil {
				sealed <- err
				return
			}
			msgB, _, err := cpace.Exchange([]byte("481207"), channelID06, msgA, nil) // 0.6.0 takes any ADa
			if err != nil {
				sealed <- err
				return
			}
			writeFrame(conn, msgB)
			_, err = readFrame(conn)
			sealed <- err
		}()
		_, err := Join(context.Background(), ln.Addr().String(), "481207", helloB)
		if !errors.Is(err, errOldPeer) || !strings.Contains(err.Error(), "the other machine runs seamwalk 0.6 or older") {
			t.Fatalf("joiner with a 0.6.0 waiter: %v", err)
		}
		if err := <-sealed; err == nil {
			t.Fatal("joiner sent its sealed hello to an older waiter")
		}
	})
}

// Both sides read the version from the other side's associated data before they derive a key: only exactly this
// version passes, another version or none is an older peer, a message of another shape is invalid. A joiner whose
// ADa names another version is refused without a failed guess, even with the right code.
func TestVersionMarkerIsChecked(t *testing.T) {
	sid, y := make([]byte, sidSize), make([]byte, elemSize)
	a, b := []int{sidSize, elemSize}, []int{elemSize}
	for _, tc := range []struct {
		name  string
		msg   []byte
		sizes []int
		want  error
	}{
		{"msgA with version", cpace.LVCat(sid, y, version), a, nil},
		{"msgA without", cpace.LVCat(sid, y, nil), a, errOldPeer},
		{"msgA of 0.6.0's CI version", cpace.LVCat(sid, y, []byte("seamwalk/2")), a, errOldPeer},
		{"msgA of a later version", cpace.LVCat(sid, y, []byte("seamwalk/4")), a, errOldPeer},
		{"msgA with one byte more", append(cpace.LVCat(sid, y, version), 0), a, cpace.ErrInvalid},
		{"msgA of 0.5.0", make([]byte, oldMsgALen), a, cpace.ErrInvalid},
		{"msgB with version", cpace.LVCat(y, version), b, nil},
		{"msgB without", cpace.LVCat(y, nil), b, errOldPeer},
		{"msgA read as msgB", cpace.LVCat(sid, y, version), b, cpace.ErrInvalid},
	} {
		if got := checkVersion(tc.msg, tc.sizes...); !errors.Is(got, tc.want) || (got == nil) != (tc.want == nil) {
			t.Errorf("%s: checkVersion = %v, want %v", tc.name, got, tc.want)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	got := make(chan error, 1)
	sv := serveWith(t, ctx, s, nil, func(_ string, err error) { got <- err })
	msgA, _, err := cpace.Start([]byte("481207"), channelID, []byte("seamwalk/4"))
	if err != nil {
		t.Fatal(err)
	}
	c := dialFrom(t, "127.0.0.2", sv.addr)
	defer c.Close()
	writeFrame(c, msgA)
	c.SetReadDeadline(time.Now().Add(ioTimeout))
	if b, err := readFrame(c); err == nil {
		t.Fatalf("joiner with another version got an answer of %d bytes", len(b))
	}
	if err := <-got; !errors.Is(err, errOldPeer) {
		t.Fatalf("waiter reports %v", err)
	}
	if s.Failures() != 0 || s.State() != Waiting {
		t.Fatalf("state %v, failed guesses %d", s.State(), s.Failures())
	}
}
