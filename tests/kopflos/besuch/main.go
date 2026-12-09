// besuch spielt einen Besuch zwischen zwei kopflosen Sways (swa → swb) mit den echten Paketen visit und wayland durch.
// Ein Treiber im swa ist die „echte“ Maus und Tastatur, das Fenster im swb (tests/kopflos/fenster) liest mit.
// Aufruf: besuch <szenario>; tests/kopflos.sh startet die Sways und prüft die Ausgaben. Zeilen mit „OK“ oder „FEHLER“
// sind die eigenen Prüfungen, der Rest ist Protokoll.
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

	"github.com/lippistudio/seamwalk/internal/input"
	"github.com/lippistudio/seamwalk/internal/input/wayland"
	"github.com/lippistudio/seamwalk/internal/visit"
)

// runtimeDir: Ordner des kopflosen Sways name; die Wurzel setzt tests/kopflos.sh je Lauf in KOPFLOS_RUN.
func runtimeDir(name string) string {
	if root := os.Getenv("KOPFLOS_RUN"); root != "" {
		return filepath.Join(root, name)
	}
	return fmt.Sprintf("/run/user/%d/%s", os.Getuid(), name)
}

func open(name string) *wayland.Backend {
	os.Setenv("XDG_RUNTIME_DIR", runtimeDir(name))
	os.Setenv("WAYLAND_DISPLAY", "wayland-1")
	b, err := wayland.Open()
	if err != nil {
		fmt.Printf("FEHLER %s: %v\n", name, err)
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
	fmt.Println("FEHLER", what)
	r.fail = true
}

func (r *rig) over() bool { return r.ca.State().SendingTo == "b" }

// eck stellt über Eck auf: A links hinaus, bei B unten hinein (Szenario eck, Umgebungsvariable ECK).
var eck = os.Getenv("ECK") != ""

// cross setzt den Zeiger auf swa an die Gegenkante und schiebt ihn zur Kante mit B, bis A sendet.
func (r *rig) cross() bool {
	from, dx := input.Left, 10.0
	if eck {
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

// back schiebt auf B zur Kante mit A (links, über Eck unten), bis der Besuch endet.
func (r *rig) back() bool {
	ev := input.Event{Kind: input.Move, DX: -30}
	if eck {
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

// mods: Eine echte Tastatur meldet Modifier über den Compositor; der virtuelle Treiber muss sie selbst setzen.
func (r *rig) mods(dep uint32) {
	r.drv.Inject(input.Event{Kind: input.Mods, Mods: [4]uint32{dep, 0, 0, 0}})
	time.Sleep(20 * time.Millisecond)
}

func swaymsg(cmd string) {
	socks, _ := filepath.Glob(runtimeDir("swa") + "/sway-ipc*")
	if len(socks) == 0 {
		fmt.Println("FEHLER kein Sway-Socket für swa")
		return
	}
	c := exec.Command("swaymsg", "-s", socks[0], cmd)
	if out, err := c.CombinedOutput(); err != nil {
		fmt.Printf("FEHLER swaymsg %s: %v %s\n", cmd, err, out)
	}
	time.Sleep(500 * time.Millisecond)
}

// lock sperrt den Bildschirm von who für d und wartet nicht; Wait am Ergebnis wartet auf das Entsperren.
func lock(who string, d time.Duration) *exec.Cmd {
	exe, _ := os.Executable()
	c := exec.Command(filepath.Join(filepath.Dir(exe), "sperre"), d.String())
	c.Env = append(os.Environ(), "XDG_RUNTIME_DIR="+runtimeDir(who), "WAYLAND_DISPLAY=wayland-1")
	c.Stdout = os.Stdout
	if err := c.Start(); err != nil {
		fmt.Println("FEHLER Sperre:", err)
	}
	time.Sleep(500 * time.Millisecond)
	return c
}

func main() {
	if len(os.Args) < 2 {
		fmt.Println("Aufruf: besuch <szenario>")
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
			if eck {
				return map[input.Side]string{input.Bottom: "a"}
			}
			return map[input.Side]string{input.Left: "a"}
		}})
	r.ca = visit.New(visit.Config{Backend: r.a, Log: logf("A"), ReleaseKey: 119, ReleaseEsc: true,
		Neighbors: func() map[input.Side]string {
			if eck {
				return map[input.Side]string{input.Left: "b"}
			}
			return map[input.Side]string{input.Right: "b"}
		},
		SendKeymap: func(string) bool { return os.Getenv("OHNE_BELEGUNG") == "" },
		Dial: func(_ context.Context, _ string) (net.Conn, error) {
			c1, c2 := net.Pipe()
			go r.cb.Accept(ctx, "a", c2)
			return c1, nil
		}})
	go r.ca.Run(ctx)
	go r.cb.Run(ctx)
	time.Sleep(500 * time.Millisecond)
	if os.Getenv("VORHER") != "" { // Zeiger in die Mitte des linken Monitors, weg von jeder Kante
		r.drv.Warp(input.Left, 0.5)
		for i := 0; i < 50; i++ {
			r.drv.Inject(input.Event{Kind: input.Move, DX: 10})
		}
	}
	for _, c := range strings.Split(os.Getenv("VORHER"), "|") { // swaymsg-Befehle an swa, etwa Monitor abstecken
		if c != "" {
			swaymsg(c)
		}
	}
	if os.Getenv("VORHER") != "" {
		for _, o := range append(r.a.Outputs(), r.drv.Outputs()...) {
			fmt.Printf("Monitor %s %d,%d %d×%d\n", o.Name, o.X, o.Y, o.W, o.H)
		}
	}
	r.run(os.Args[1])
	r.ca.ReleaseAll("Ende")
	time.Sleep(300 * time.Millisecond)
	if r.fail {
		os.Exit(1)
	}
}

func (r *rig) run(scenario string) {
	if !r.cross() {
		r.check(false, "hinüber")
		return
	}
	switch scenario {
	case "tasten": // AltGr+Q, Shift+2, Z, Y – was ankommt, prüft kopflos.sh im Fenster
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
	case "halten": // Taste A 1,5 s halten: drüben wiederholt das Fenster selbst
		r.key(30, true)
		time.Sleep(1500 * time.Millisecond)
		r.key(30, false)
	case "esc": // Klick, Scrollen, Esc – nie dreimal Esc binnen einer Sekunde (Notbremse)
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
		r.check(r.over(), "Besuch läuft nach 30 Esc noch (keine falsche Notbremse)")
	case "hin-und-her":
		for i := 1; i <= 3; i++ {
			r.check(r.back(), fmt.Sprintf("Runde %d zurück", i))
			r.check(r.cross(), fmt.Sprintf("Runde %d wieder hinüber", i))
		}
	case "sperre-sender": // A sperrt während des Besuchs: Besuch endet, nach dem Entsperren geht es wieder
		l := lock("swa", 2*time.Second)
		r.check(!r.over(), "Sperre auf A beendet den Besuch")
		l.Wait()
		time.Sleep(300 * time.Millisecond)
		r.check(r.cross(), "nach dem Entsperren wieder hinüber")
		r.tap(31)
	case "sperre-empfaenger": // B sperrt: Tastatur tippt ins Sperrfeld, nach dem Entsperren geht es zurück
		l := lock("swb", 2*time.Second)
		r.tap(30)
		r.check(r.over(), "Besuch bleibt, während B gesperrt ist")
		l.Wait()
		time.Sleep(300 * time.Millisecond)
		r.check(r.back(), "nach dem Entsperren zurück")
	default:
		r.check(false, "Szenario "+scenario+" unbekannt")
	}
}
