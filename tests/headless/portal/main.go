// portal plays visits between two real desktops, KDE and GNOME in one container, over their real portals: the packages
// visit and input/portal run here exactly as in the service. tests/headless-portal.sh starts it; lines with "OK" or
// "FAIL" are its checks, the rest is log.
// Usage: portal SCENARIO SENDER RECEIVER (the names desktop.sh was given), portal seed NAME
package main

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/input/portal"
	"github.com/datlippi/seamwalk/internal/visit"
)

const (
	keyEsc   = 1
	key3     = 4
	keyA     = 30
	keyS     = 31
	keyShift = 42
	btnLeft  = 272
)

func tokenFile(name string) string { return "/run/" + name + ".portal.json" }

func main() {
	if len(os.Args) == 3 && os.Args[1] == "seed" {
		d, err := attach(os.Args[2])
		if err == nil {
			err = seed(d, tokenFile(d.name))
		}
		fatal(err)
		return
	}
	if len(os.Args) != 4 {
		fmt.Println("usage: portal SCENARIO SENDER RECEIVER | portal seed NAME")
		os.Exit(2)
	}
	r := &rig{exit: input.Right, entry: input.Left}
	if os.Args[1] == "corner" {
		r.exit, r.entry = input.Right, input.Bottom
	}
	var err error
	r.da, err = attach(os.Args[2])
	fatal(err)
	r.db, err = attach(os.Args[3])
	fatal(err)
	r.start()
	r.run(os.Args[1])
	r.stop()
	if r.failed {
		os.Exit(1)
	}
}

func fatal(err error) {
	if err != nil {
		fmt.Println("FAIL", err)
		os.Exit(1)
	}
}

// rig is A (the sender, where the real mouse is) and B (the receiver).
type rig struct {
	da, db      *desktop
	a, b        *portal.Backend
	ca, cb      *visit.Controller
	exit, entry input.Side // edge of A toward B and of B toward A
	cancel      context.CancelFunc
	win         window
	failed      bool
}

func (r *rig) check(ok bool, what string) bool {
	word := "OK"
	if !ok {
		word, r.failed = "FAIL", true
	}
	fmt.Println(word, what)
	return ok
}

// must reports an error of the test's own tools, which makes the result worthless.
func (r *rig) must(err error) {
	if err != nil {
		r.check(false, err.Error())
	}
}

func logf(who string) func(string, ...any) {
	t0 := time.Now()
	return func(f string, x ...any) {
		fmt.Printf("%s %5d ms: %s\n", who, time.Since(t0).Milliseconds(), fmt.Sprintf(f, x...))
	}
}

func openBackend(d *desktop, tokens string, log func(string, ...any)) *portal.Backend {
	return portal.Open(portal.Options{Address: d.env["DBUS_SESSION_BUS_ADDRESS"], TokenFile: tokens, Log: log})
}

func (r *rig) start() {
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	la, lb := logf("A"), logf("B")
	r.a, r.b = openBackend(r.da, tokenFile(r.da.name), la), openBackend(r.db, tokenFile(r.db.name), lb)
	r.cb = visit.New(visit.Config{Backend: r.b, Log: lb,
		Allowed:   func(input.Side) bool { return false }, // B only receives
		Neighbors: func() map[input.Side]string { return map[input.Side]string{r.entry: "a"} }})
	r.ca = visit.New(visit.Config{Backend: r.a, Log: la, ReleaseKey: 119, ReleaseEsc: true,
		Neighbors: func() map[input.Side]string { return map[input.Side]string{r.exit: "b"} },
		Dial: func(context.Context, string) (net.Conn, error) {
			c1, c2 := net.Pipe()
			go r.cb.Accept(ctx, "a", c2)
			return c1, nil
		}})
	go r.ca.Run(ctx)
	go r.cb.Run(ctx)
	r.check(r.ready(), "both desktops ready without a dialog")
	r.must(r.win.open(r.db))
}

func (r *rig) stop() {
	r.ca.ReleaseAll("end")
	time.Sleep(200 * time.Millisecond)
	r.cancel()
	r.a.Close()
	r.b.Close()
	r.win.close()
}

// wait polls until ok, at most d.
func wait(d time.Duration, ok func() bool) bool {
	for end := time.Now().Add(d); ; time.Sleep(5 * time.Millisecond) {
		if ok() {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}

func (r *rig) ready() bool {
	ok := wait(6*time.Second, func() bool {
		a, _ := r.a.Ready()
		b, _ := r.b.Ready()
		return a && b
	})
	if !ok {
		_, a := r.a.Ready()
		_, b := r.b.Ready()
		fmt.Printf("not ready: A %q, B %q\n", a, b)
	}
	return ok
}

func (r *rig) over() bool { return r.ca.State().SendingTo == "b" }

// push moves the real mouse until done says so, at most n times.
func (r *rig) push(dx, dy float64, n int, done func() bool) bool {
	for i := 0; i < n && !done(); i++ {
		r.must(r.da.hw.Move(dx, dy))
		time.Sleep(4 * time.Millisecond)
	}
	return wait(300*time.Millisecond, done)
}

// cross goes from the middle of A over its edge to B.
func (r *rig) cross() bool {
	if r.over() {
		return false
	}
	time.Sleep(150 * time.Millisecond) // the last visit puts the pointer back a moment after its end
	r.must(r.da.hw.To(640, 360))
	time.Sleep(50 * time.Millisecond)
	if !r.push(12, 0, 400, r.over) {
		return false
	}
	time.Sleep(300 * time.Millisecond) // B sets up its way back
	return r.over()
}

// back pushes on B toward its edge with A until the visit is over.
func (r *rig) back() bool {
	dx, dy := -12.0, 0.0
	if r.entry == input.Bottom {
		dx, dy = 0, 12
	}
	from, known := r.db.pointer()
	ok := r.push(dx, dy, 400, func() bool { return !r.over() })
	if !ok && known {
		to, _ := r.db.pointer()
		fmt.Printf("no way back: B's pointer went from %s to %s\n", from, to)
	}
	return ok
}

func (r *rig) key(code uint32, down bool) {
	r.must(r.da.hw.Key(code, down))
	time.Sleep(20 * time.Millisecond)
}

func (r *rig) tap(code uint32) { r.key(code, true); r.key(code, false) }

func (r *rig) click() {
	r.must(r.da.hw.Button(btnLeft, true))
	r.must(r.da.hw.Button(btnLeft, false))
}

func (r *rig) run(scenario string) {
	if !r.check(r.cross(), "across") {
		return
	}
	switch scenario {
	case "back_and_forth":
		for i := 1; i <= 3; i++ {
			if !r.check(r.back(), fmt.Sprintf("round %d back", i)) || !r.check(r.cross(), fmt.Sprintf("round %d across again", i)) {
				return
			}
		}
	case "parked": // B's own mouse was pushed into the top left corner, where GNOME holds it with a barrier of its own
		for _, first := range []string{"up", "left"} {
			r.check(r.back(), "back")
			for i := range 6 {
				if (i < 3) == (first == "up") {
					r.must(r.db.hw.Move(0, -600))
				} else {
					r.must(r.db.hw.Move(-2600, 0))
				}
			}
			time.Sleep(100 * time.Millisecond)
			r.check(r.cross(), "across with B's pointer in the corner, pushed "+first+" first")
			at, known := r.db.pointer()
			r.check(!known || strings.HasSuffix(at, ",360"), "the visitor arrives halfway down the edge "+at)
		}
		r.check(r.back(), "back")
	case "corner":
		r.check(r.back(), "back over the bottom edge")
		r.check(r.cross(), "across again")
	case "hold": // a held key reaches B once, and a quick Shift is not lost
		n := r.win.mark()
		r.key(keyA, true)
		time.Sleep(1500 * time.Millisecond)
		r.key(keyA, false)
		r.check(r.win.keys(n, "30+ 30-"), "A held for 1.5 s arrives as one press and one release")
		n = r.win.mark()
		r.key(keyShift, true)
		r.tap(key3)
		r.key(keyShift, false)
		r.check(r.win.keys(n, "42+ 4+ 4- 42-"), "Shift+3 arrives in order")
		r.check(r.win.has(n, "mods 1 "), "B knows that Shift is down")
	case "esc": // click, scroll and Esc, never three Esc within one second (emergency brake)
		n := r.win.mark()
		for i := range 12 {
			r.click()
			r.must(r.da.hw.Scroll(15))
			r.must(r.da.hw.Scroll(-15))
			r.tap(keyEsc)
			time.Sleep(110 * time.Millisecond)
			if i%2 == 1 {
				time.Sleep(time.Second)
			}
		}
		r.check(r.over(), "visit still runs after 12 Esc (no false emergency brake)")
		r.check(r.win.keys(n, strings.TrimSpace(strings.Repeat("1+ 1- ", 12))), "every Esc arrives")
		r.tap(keyEsc)
		r.tap(keyEsc)
		r.tap(keyEsc)
		r.check(wait(time.Second, func() bool { return !r.over() }), "three quick Esc end the visit")
	case "lock":
		r.lock(r.da, "A")
		r.lock(r.db, "B")
	case "monitors":
		r.monitors(r.da, "A")
		r.monitors(r.db, "B")
	case "stress": // the monitors change faster than the edges can follow, during a visit and without one
		before := r.da.owner() + r.db.owner()
		for i := range 12 {
			for _, d := range []*desktop{r.da, r.db} {
				r.must(d.second(i%2 == 1))
				r.push(8, 0, 5, func() bool { return false })
			}
			time.Sleep(time.Duration(i*30) * time.Millisecond)
		}
		r.check(r.da.owner()+r.db.owner() == before, "both compositors are still the same")
		time.Sleep(700 * time.Millisecond)
		if r.over() {
			r.check(r.back(), "back")
		}
		r.check(r.ready() && r.cross(), "across after 12 quick changes on both sides")
		r.check(r.back(), "and back")
	case "reconnect":
		r.check(r.back(), "back")
		r.reconnect(r.da, "A")
		r.reconnect(r.db, "B")
		r.check(r.ready() && r.cross(), "across after all that, on connections that never broke")
	default:
		r.check(false, "scenario "+scenario+" unknown")
	}
}

// lock: the visit ends when one side locks, nothing typed meanwhile reaches a window, and afterwards it works again.
func (r *rig) lock(d *desktop, who string) {
	if !r.over() && !r.check(r.cross(), "across before "+who+" locks") {
		return
	}
	n := r.win.mark()
	r.must(d.lock(true))
	// A lock on B shuts the injector; the service ends the visit through input.Readier, here the next motion does.
	r.check(r.push(1, 0, 400, func() bool { return !r.over() }), "lock on "+who+" ends the visit")
	r.check(!r.cross(), "no way across while "+who+" is locked")
	r.tap(keyS)
	r.check(!r.win.has(n, "key 31 "), "a key typed meanwhile stays away from the window on B")
	r.must(d.lock(false))
	r.check(r.ready(), "ready after the unlock without a dialog")
	r.check(wait(3*time.Second, r.cross), "across again after the unlock of "+who)
}

// monitors: the outer monitor goes and comes back, the edge follows it.
func (r *rig) monitors(d *desktop, who string) {
	for _, on := range []bool{false, true} {
		what := map[bool]string{false: "unplugged", true: "plugged in"}[on]
		if r.over() {
			r.check(r.back(), "back before "+who+"'s monitor is "+what)
		}
		r.must(d.second(on))
		time.Sleep(700 * time.Millisecond)
		r.check(r.ready() && r.cross(), "across after "+who+"'s right monitor was "+what)
		r.check(r.back(), "and back")
	}
}

// reconnect: a second program connects and leaves while the monitors change. seamwalk avoids that, because gnome-shell
// 51.2 crashes there now and then (mutter #5327); this scenario shows whether a newer one still does.
func (r *rig) reconnect(d *desktop, who string) {
	const rounds = 8
	before, tokens := d.owner(), tokenFile(d.name+"2")
	r.must(seed(d, tokens))
	opened := 0
	for i := range rounds {
		b := openBackend(d, tokens, func(string, ...any) {})
		b.SetEdges(map[input.Side]input.EdgeKind{input.Top: input.EdgeGrab})
		changed := make(chan error, 1)
		time.Sleep(time.Duration(i*40) * time.Millisecond) // a different moment of the start every time
		go func() { changed <- d.second(i%2 == 1) }()
		if wait(5*time.Second, func() bool { ok, _ := b.Ready(); return ok }) {
			opened++
		}
		b.Close()
		r.must(<-changed)
	}
	r.check(opened == rounds, fmt.Sprintf("%s: connected in %d of %d monitor changes", who, opened, rounds))
	r.check(before != "" && d.owner() == before, who+"'s compositor is still the same")
}

// window is tests/headless/window on B: it writes down every key it gets.
type window struct {
	mu   sync.Mutex
	got  []string
	stop func()
}

func (w *window) open(d *desktop) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	c := d.command(filepath.Join(filepath.Dir(exe), "window"))
	out, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	w.stop = func() { c.Process.Kill(); c.Wait() }
	go func() {
		for sc := bufio.NewScanner(out); sc.Scan(); {
			w.mu.Lock()
			w.got = append(w.got, sc.Text())
			w.mu.Unlock()
		}
	}()
	return d.until("focus of the window", func() bool { return w.has(0, "focus") })
}

func (w *window) close() {
	if w.stop != nil {
		w.stop()
	}
}

func (w *window) mark() int { w.mu.Lock(); defer w.mu.Unlock(); return len(w.got) }

func (w *window) has(from int, prefix string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, l := range w.got[from:] {
		if strings.HasPrefix(l, prefix) {
			return true
		}
	}
	return false
}

// keys waits until exactly these keys arrived since mark, as "code+" for down and "code-" for up.
func (w *window) keys(from int, want string) bool {
	var got string
	read := func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		var ks []string
		for _, l := range w.got[from:] {
			var code, state, at int
			if n, _ := fmt.Sscanf(l, "key %d %d %d", &code, &state, &at); n == 3 {
				ks = append(ks, fmt.Sprintf("%d%s", code, map[int]string{0: "-", 1: "+"}[state]))
			}
		}
		got = strings.Join(ks, " ")
		return got == want
	}
	if wait(time.Second, read) {
		return true
	}
	fmt.Printf("window: want %q, got %q\n", want, got)
	return false
}
