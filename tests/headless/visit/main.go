// visit plays a visit between two headless Sways (swa → swb) with the real packages visit and wayland.
// A driver in swa is the "real" mouse and keyboard, the window in swb (tests/headless/window) records along.
// Usage: visit <scenario>; tests/headless.sh starts the Sways and checks the output. Lines with "OK" or "FAIL" are
// its own checks, the rest is log.
package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/input/wayland"
	"github.com/datlippi/seamwalk/internal/visit"
)

// runtimeDir: folder of the headless Sway name; tests/headless.sh sets the root per run in HEADLESS_RUN.
func runtimeDir(name string) string {
	if root := os.Getenv("HEADLESS_RUN"); root != "" {
		return filepath.Join(root, name)
	}
	return fmt.Sprintf("/run/user/%d/%s", os.Getuid(), name)
}

func open(name string) *wayland.Backend {
	os.Setenv("XDG_RUNTIME_DIR", runtimeDir(name))
	os.Setenv("WAYLAND_DISPLAY", "wayland-1")
	b, err := wayland.Open()
	if err != nil {
		fmt.Printf("FAIL %s: %v\n", name, err)
		os.Exit(1)
	}
	return b
}

type rig struct {
	a, b, drv *wayland.Backend
	ca, cb    *visit.Controller
	fail      bool
}

func (r *rig) check(ok bool, what string) {
	if ok {
		fmt.Println("OK", what)
		return
	}
	fmt.Println("FAIL", what)
	r.fail = true
}

func (r *rig) over() bool { return r.ca.State().SendingTo == "b" }

// corner sets up across a corner: out of A on the left, into B at the bottom (scenario corner, environment variable CORNER).
var corner = os.Getenv("CORNER") != ""

// cross puts the pointer on swa at the opposite edge and pushes it toward the edge with B until A sends.
func (r *rig) cross() bool {
	from, dx := input.Left, 10.0
	if corner {
		from, dx = input.Right, -10
	}
	r.drv.Warp(from, 0.5)
	for i := 0; i < 500 && !r.over(); i++ {
		r.drv.Inject(input.Event{Kind: input.Move, DX: dx})
		time.Sleep(3 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	return r.over()
}

// back pushes on B toward the edge with A (left, across the corner bottom) until the visit ends.
func (r *rig) back() bool {
	ev := input.Event{Kind: input.Move, DX: -30}
	if corner {
		ev = input.Event{Kind: input.Move, DY: 30}
	}
	for i := 0; i < 300 && r.over(); i++ {
		r.drv.Inject(ev)
		time.Sleep(3 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	return !r.over()
}

func (r *rig) key(code uint32, down bool) {
	st := uint32(0)
	if down {
		st = 1
	}
	r.drv.Inject(input.Event{Kind: input.Key, Code: code, State: st})
	time.Sleep(20 * time.Millisecond)
}

func (r *rig) tap(code uint32) { r.key(code, true); r.key(code, false) }

// mods: a real keyboard reports modifiers through the compositor; the virtual driver has to set them itself.
func (r *rig) mods(dep uint32) {
	r.drv.Inject(input.Event{Kind: input.Mods, Mods: [4]uint32{dep, 0, 0, 0}})
	time.Sleep(20 * time.Millisecond)
}

func swaymsg(cmd string) {
	socks, _ := filepath.Glob(runtimeDir("swa") + "/sway-ipc*")
	if len(socks) == 0 {
		fmt.Println("FAIL no Sway socket for swa")
		return
	}
	c := exec.Command("swaymsg", "-s", socks[0], cmd)
	if out, err := c.CombinedOutput(); err != nil {
		fmt.Printf("FAIL swaymsg %s: %v %s\n", cmd, err, out)
	}
	time.Sleep(500 * time.Millisecond)
}

// lock locks the screen of who for d and does not wait; Wait on the result waits for the unlock.
func lock(who string, d time.Duration) *exec.Cmd {
	exe, _ := os.Executable()
	c := exec.Command(filepath.Join(filepath.Dir(exe), "lock"), d.String())
	c.Env = append(os.Environ(), "XDG_RUNTIME_DIR="+runtimeDir(who), "WAYLAND_DISPLAY=wayland-1")
	c.Stdout = os.Stdout
	if err := c.Start(); err != nil {
		fmt.Println("FAIL lock:", err)
	}
	time.Sleep(500 * time.Millisecond)
	return c
}

func main() {
	if len(os.Args) < 2 {
		fmt.Println("usage: visit <scenario>")
		os.Exit(2)
	}
	r := &rig{a: open("swa"), drv: open("swa"), b: open("swb")}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	logf := func(who string) func(string, ...any) {
		return func(f string, x ...any) { fmt.Printf("%s: %s\n", who, fmt.Sprintf(f, x...)) }
	}
	r.cb = visit.New(visit.Config{Backend: r.b, Log: logf("B"),
		Neighbors: func() map[input.Side]string {
			if corner {
				return map[input.Side]string{input.Bottom: "a"}
			}
			return map[input.Side]string{input.Left: "a"}
		}})
	r.ca = visit.New(visit.Config{Backend: r.a, Log: logf("A"), ReleaseKey: 119, ReleaseEsc: true,
		Neighbors: func() map[input.Side]string {
			if corner {
				return map[input.Side]string{input.Left: "b"}
			}
			return map[input.Side]string{input.Right: "b"}
		},
		SendKeymap: func(string) bool { return os.Getenv("NO_KEYMAP") == "" },
		Dial: func(_ context.Context, _ string) (net.Conn, error) {
			c1, c2 := net.Pipe()
			go r.cb.Accept(ctx, "a", c2)
			return c1, nil
		}})
	go r.ca.Run(ctx)
	go r.cb.Run(ctx)
	time.Sleep(500 * time.Millisecond)
	if os.Getenv("BEFORE") != "" { // pointer into the middle of the left monitor, away from every edge
		r.drv.Warp(input.Left, 0.5)
		for i := 0; i < 50; i++ {
			r.drv.Inject(input.Event{Kind: input.Move, DX: 10})
		}
	}
	for _, c := range strings.Split(os.Getenv("BEFORE"), "|") { // swaymsg commands to swa, such as unplugging a monitor
		if c != "" {
			swaymsg(c)
		}
	}
	if os.Getenv("BEFORE") != "" {
		for _, o := range append(r.a.Outputs(), r.drv.Outputs()...) {
			fmt.Printf("Monitor %s %d,%d %d×%d\n", o.Name, o.X, o.Y, o.W, o.H)
		}
	}
	r.run(os.Args[1])
	r.ca.ReleaseAll("end")
	time.Sleep(300 * time.Millisecond)
	if r.fail {
		os.Exit(1)
	}
}

func (r *rig) run(scenario string) {
	if !r.cross() {
		r.check(false, "across")
		return
	}
	switch scenario {
	case "keys": // AltGr+Q, Shift+2, Z, Y – headless.sh checks in the window what arrives
		r.key(100, true)
		r.mods(0x80) // Mod5 = LevelThree
		r.tap(16)
		r.key(100, false)
		r.mods(0)
		r.key(42, true)
		r.mods(1) // Shift
		r.tap(3)
		r.key(42, false)
		r.mods(0)
		r.tap(44)
		r.tap(21)
	case "hold": // hold key A for 1.5 s: over there the window repeats by itself
		r.key(30, true)
		time.Sleep(1500 * time.Millisecond)
		r.key(30, false)
	case "esc": // click, scroll, Esc – never three Esc within one second (emergency brake)
		for i := 0; i < 30; i++ {
			r.drv.Inject(input.Event{Kind: input.Button, Code: 272, State: 1})
			r.drv.Inject(input.Event{Kind: input.Button, Code: 272, State: 0})
			r.drv.Inject(input.Event{Kind: input.Axis, AxisID: 0, Value: 15})
			r.drv.Inject(input.Event{Kind: input.Axis, AxisID: 0, Value: -15})
			r.tap(1)
			time.Sleep(110 * time.Millisecond)
			if i%2 == 1 {
				time.Sleep(time.Second)
			}
		}
		r.check(r.over(), "visit still runs after 30 Esc (no false emergency brake)")
	case "back-and-forth":
		for i := 1; i <= 3; i++ {
			r.check(r.back(), fmt.Sprintf("round %d back", i))
			r.check(r.cross(), fmt.Sprintf("round %d across again", i))
		}
	case "lock-sender": // A locks during the visit: the visit ends, after the unlock it works again
		l := lock("swa", 2*time.Second)
		r.check(!r.over(), "lock on A ends the visit")
		l.Wait()
		time.Sleep(300 * time.Millisecond)
		r.check(r.cross(), "across again after the unlock")
		r.tap(31)
	case "lock-receiver": // B locks: the keyboard types into the lock field, after the unlock it goes back
		l := lock("swb", 2*time.Second)
		r.tap(30)
		r.check(r.over(), "visit stays while B is locked")
		l.Wait()
		time.Sleep(300 * time.Millisecond)
		r.check(r.back(), "back after the unlock")
	default:
		r.check(false, "scenario "+scenario+" unknown")
	}
}
