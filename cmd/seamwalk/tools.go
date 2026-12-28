package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/demo"
	"github.com/datlippi/seamwalk/internal/desktop"
	"github.com/datlippi/seamwalk/internal/dictation"
	"github.com/datlippi/seamwalk/internal/gui"
	"github.com/datlippi/seamwalk/internal/input/wayland"
	"github.com/datlippi/seamwalk/internal/node"
	"github.com/datlippi/seamwalk/internal/ui"
)

func cmdSetup(ctx context.Context, args []string) error {
	fs := newFlags("setup", "[--service|--mouse]")
	writeUnit := fs.Bool("service", false, "write the systemd user units (service and tray icon) to ~/.config/systemd/user/")
	mouse := fs.Bool("mouse", false, "KDE and GNOME: let the desktop ask whether seamwalk may share mouse and keyboard")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if *mouse {
		return setupMouse(ctx, os.Stdin)
	}
	e, err := load()
	if err != nil {
		return err
	}
	fmt.Println()
	fmt.Println("  " + ui.Bold("Firewall"))
	for _, l := range FirewallHints(e.cfg, lookPath) {
		fmt.Println("  " + l)
	}
	fmt.Println()
	fmt.Println("  " + ui.Bold("Service"))
	exe, _ := os.Executable()
	unit := Unit(exe)
	if *writeUnit {
		dir, _ := userUnitDir()
		p := filepath.Join(dir, "seamwalk.service")
		_, statErr := os.Stat(p)
		existed := statErr == nil // a running service (perhaps 0.6) needs a restart, enable --now would leave it as it is
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(unit), 0o644); err != nil {
			return err
		}
		ui.OK(os.Stdout, "written: %s", p)
		tp := filepath.Join(dir, "seamwalk-tray.service")
		if err := os.WriteFile(tp, []byte(TrayUnit(exe)), 0o644); err != nil {
			return err
		}
		ui.OK(os.Stdout, "written: %s %s", tp, ui.Dim("(icon in the system tray; interface: seamwalk gui)"))
		apps, icon, err := writeLauncher(exe)
		if err != nil {
			return err
		}
		ui.OK(os.Stdout, "written: %s %s", apps, ui.Dim("(seamwalk in the app launcher)"))
		ui.OK(os.Stdout, "written: %s", icon)
		fmt.Println("  " + startUnitsLine(existed))
	} else {
		fmt.Println(ui.Dim("  The Arch package ships the unit; otherwise `seamwalk setup --service` writes it. Then:"))
		fmt.Println("  systemctl --user enable --now seamwalk")
	}
	if desk, _ := desktop.Detect(e.cfg.Desktop, desktop.OSEnv()); desk != nil && usePortal(desk.Name) {
		fmt.Println()
		fmt.Println("  " + ui.Bold("Mouse and keyboard"))
		for _, l := range consentSteps(desk.Name) {
			ui.Info(os.Stdout, "%s", l)
		}
		fmt.Println("  With the service running: " + askCommand)
	}
	if !graphicalSessionRuns() {
		fmt.Println()
		ui.Warn(os.Stdout, "graphical-session.target is not running here (Sway, Hyprland without uwsm): the services do not start by themselves after login")
		fmt.Println(ui.Dim("  Add to the session configuration (Hyprland: hyprland.conf, Sway: config):"))
		fmt.Println("  exec-once = " + autostartHint + "      # Sway: exec instead of exec-once")
	}
	fmt.Println()
	edgeKey := edgeKeyName(e.cfg)
	fmt.Println("  " + ui.Bold("Keys (Hyprland: hyprland.conf, on Omarchy ~/.config/hypr/bindings.conf)"))
	for _, l := range []string{
		"bind  = SUPER, F12, exec, seamwalk dictation toggle",
		"# " + brakeLine(e.cfg),
		"# If the keyboard lacks that key, set \"brake_key\" in config.json to the evdev code of one it has (`sudo evtest`, `wev`).",
		"# Edge key, one of the two variants:",
		"bind  = , " + edgeKey + ", exec, seamwalk edge switch       # A: the key toggles",
		"# bind  = , " + edgeKey + ", exec, seamwalk edge press      # B: hold the key …",
		"# bindr = , " + edgeKey + ", exec, seamwalk edge release    # … and let go",
		"# hypridle: lock the paired machines along with this one (hypridle.conf, general):",
		"#   lock_cmd = seamwalk lock",
	} {
		fmt.Println("  " + l)
	}
	fmt.Println(ui.Dim("  The dictation key must be bound on every machine."))
	fmt.Println()
	return nil
}

// probeClipWatch checks whether the desktop reports clipboard changes: wl-paste --watch then keeps running, otherwise
// it ends at once with an error. Nothing is read.
func probeClipWatch(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 700*time.Millisecond)
	defer cancel()
	var stderr strings.Builder
	cmd := exec.CommandContext(ctx, "wl-paste", "--watch", "true")
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil // ran until canceled: changes are reported
	}
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		msg, _, _ = strings.Cut(msg, "\n")
		return errors.New(strings.TrimPrefix(msg, "error: "))
	}
	if err != nil {
		return err
	}
	return errors.New("wl-paste --watch ended at once")
}

func lookPath(s string) bool { _, err := exec.LookPath(s); return err == nil }

// FirewallHints proposes firewall rules; seamwalk never sets them itself.
func FirewallHints(cfg config.Config, has func(string) bool) []string {
	tcp := fmt.Sprintf("%d,%d", cfg.Port, cfg.PairPort)
	switch {
	case has("ufw"):
		if cfg.Net == config.NetTailscale {
			return []string{
				"sudo ufw allow in on tailscale0 to any port " + tcp + " proto tcp",
			}
		}
		var out []string
		for _, net := range LocalSubnets() {
			out = append(out, "sudo ufw allow from "+net+" to any port "+tcp+" proto tcp")
		}
		if len(out) == 0 {
			out = []string{"sudo ufw allow " + tcp + "/tcp   # better: narrow it with \"from <home network>\""}
		}
		return out
	case has("firewall-cmd"):
		if cfg.Net == config.NetTailscale {
			return []string{
				"sudo firewall-cmd --permanent --zone=trusted --add-interface=tailscale0",
				"sudo firewall-cmd --reload",
			}
		}
		// The zone the network interface is in (mostly the default zone, often "public").
		return []string{
			fmt.Sprintf("sudo firewall-cmd --permanent --zone=$(firewall-cmd --get-default-zone) --add-port=%d/tcp --add-port=%d/tcp", cfg.Port, cfg.PairPort),
			"sudo firewall-cmd --reload",
		}
	}
	return []string{ui.Dim("no ufw/firewalld found – if a firewall runs: open ") + tcp + "/tcp on the home network"}
}

// Unit is the systemd user unit of the service. Equal to contrib/systemd/seamwalk.service (apart from comment lines,
// TestSystemdUnitsMatchContrib). The hardening works in user mode through seccomp and NoNewPrivileges; options with
// their own namespace (PrivateTmp, ProtectHostname, ProtectSystem) are left out on purpose, there they need
// unprivileged user namespaces (decision of 2026-12-21 on supply chain and unit hardening, in docs/entscheidungen/).
func Unit(exe string) string {
	return `[Unit]
Description=seamwalk – share mouse, keyboard, clipboard, files and dictation
After=graphical-session.target
PartOf=graphical-session.target

[Service]
ExecStart=` + exe + ` daemon
Restart=on-failure
RestartSec=3
UMask=0077
NoNewPrivileges=yes
LockPersonality=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
SystemCallArchitectures=native

[Install]
WantedBy=graphical-session.target
`
}

// DesktopEntry is the entry for the app launcher; it opens the interface.
func DesktopEntry(exe string) string {
	return `[Desktop Entry]
Type=Application
Name=seamwalk
GenericName=Share mouse, keyboard and files between machines
Comment=Layout, pairing, sending files and settings of seamwalk
Exec=` + exe + ` gui
Icon=seamwalk
Terminal=false
Categories=Utility;Network;
Keywords=mouse;keyboard;clipboard;files;dictation;machine;pair;
StartupNotify=false
`
}

// writeLauncher puts the app launcher entry and the icon into ~/.local/share – for installs without a package (the
// Arch package ships both under /usr/share).
func writeLauncher(exe string) (apps, icon string, err error) {
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", "", herr
		}
		data = filepath.Join(home, ".local", "share")
	}
	apps = filepath.Join(data, "applications", "seamwalk.desktop")
	icon = filepath.Join(data, "icons", "hicolor", "scalable", "apps", "seamwalk.svg")
	for _, f := range []struct {
		path string
		body []byte
	}{{apps, []byte(DesktopEntry(exe))}, {icon, gui.Icon()}} {
		if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
			return "", "", err
		}
		if err := os.WriteFile(f.path, f.body, 0o644); err != nil {
			return "", "", err
		}
	}
	return apps, icon, nil
}

// TrayUnit is the systemd user unit for the icon in the system tray. It has no hardening beyond UMask: the icon starts
// the browser and the file manager, which as children would inherit every restriction (NoNewPrivileges breaks snap
// programs, SystemCallArchitectures=native breaks 32-bit programs started from there).
func TrayUnit(exe string) string {
	return `[Unit]
Description=seamwalk – icon in the system tray
After=graphical-session.target seamwalk.service
PartOf=graphical-session.target

[Service]
ExecStart=` + exe + ` tray
Restart=on-failure
RestartSec=3
UMask=0077

[Install]
WantedBy=graphical-session.target
`
}

// graphicalSessionRuns says whether systemd --user started graphical-session.target. uwsm, KDE and GNOME do; Sway and
// Hyprland without uwsm do not – there the services do not start by themselves after login.
func graphicalSessionRuns() bool {
	out, err := exec.Command("systemctl", "--user", "is-active", "graphical-session.target").Output()
	state := strings.TrimSpace(string(out))
	if err != nil && state == "" {
		return true // systemd not reachable (no user bus, ssh): claim nothing
	}
	return state == "active"
}

// userUnitDir is the folder of the systemd user units, ~/.config/systemd/user (replaced in tests).
var userUnitDir = func() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "systemd", "user"), nil
}

// oldUnit is a unit written by `setup --service` of 0.6.0 or older: the old command its ExecStart calls and the
// current name of that command.
type oldUnit struct {
	Name, Old, New string
}

// oldUnits names the units in dir written by `setup --service` of 0.6.0 or older: their ExecStart still calls an old
// command name ("seamwalk dienst"). 0.7 still understands it through renamedCommands; 0.8.0 will not. // german-ok: old 0.6 command
func oldUnits(dir string) []oldUnit {
	var out []oldUnit
	for _, name := range []string{"seamwalk.service", "seamwalk-tray.service"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n") {
			v, ok := strings.CutPrefix(strings.TrimSpace(l), "ExecStart=")
			if !ok {
				continue
			}
			if f := strings.Fields(v); len(f) > 1 && renamedCommands[f[1]] != "" {
				out = append(out, oldUnit{Name: name, Old: f[1], New: renamedCommands[f[1]]})
				break
			}
		}
	}
	return out
}

// autostartHint is the line for the session configuration when graphical-session.target is not running.
const autostartHint = "systemctl --user import-environment WAYLAND_DISPLAY HYPRLAND_INSTANCE_SIGNATURE SWAYSOCK XDG_CURRENT_DESKTOP DISPLAY && systemctl --user start seamwalk"

func cmdCheck(ctx context.Context, args []string) error {
	if _, err := parse(newFlags("check", ""), args); err != nil {
		return err
	}
	bad, warns := 0, 0
	warn := func(f string, a ...any) { warns++; ui.Warn(os.Stdout, f, a...) }
	fail := func(f string, a ...any) { bad++; ui.Fail(os.Stdout, f, a...) }
	fix := func(f string, a ...any) { ui.Fix(os.Stdout, f, a...) }
	fmt.Println()
	e, err := load()
	if err != nil {
		fail("settings: %v", err)
		return errQuiet
	}
	ui.OK(os.Stdout, "machine %s, %s, edge %s%s", ui.Bold(e.cfg.Name), netWord(e.cfg.Net), e.cfg.Edge, map[bool]string{true: ", seat machine"}[e.cfg.Seat])
	ui.OK(os.Stdout, "certificate %s", ui.Dim(e.id.Fingerprint[:23]+"…"))
	if msg := node.SeatConflict(e.cfg.Name, e.cfg.Seat, e.store.List()); msg != "" {
		warn("%s", msg)
	}
	if msg := node.SideConflict(e.store.List()); msg != "" {
		warn("%s", msg)
	}

	// Input: capturing and injecting
	if e.cfg.Desktop == "fake" {
		ui.OK(os.Stdout, "mouse sharing: test desktop (desktop: fake) – the real mouse and keyboard stay untouched")
	} else if desk, _ := desktop.Detect(e.cfg.Desktop, desktop.OSEnv()); desk != nil && usePortal(desk.Name) {
		for _, l := range checkPortal(lookAtPortal(ctx, e, desk.Name)) {
			map[byte]func(string, ...any){'o': func(f string, a ...any) { ui.OK(os.Stdout, f, a...) }, 'w': warn, 'f': fail}[l.kind]("%s", l.text)
			if l.fix != "" {
				fix("%s", l.fix)
			}
		}
	} else if wayland.Available() {
		missing, err := wayland.Probe()
		switch {
		case err != nil:
			if strings.Contains(err.Error(), "108") || strings.Contains(err.Error(), "invalid argument") {
				fail("mouse sharing: Wayland socket not reachable – is the path of XDG_RUNTIME_DIR longer than 100 characters? Choose a shorter folder (%v)", err)
			} else {
				fail("mouse sharing: Wayland not reachable: %v", err)
			}
		case len(missing) > 0:
			fail("mouse sharing does not work here: the compositor lacks %s (it takes wlroots protocols as in Hyprland or Sway)", strings.Join(missing, ", "))
		default:
			ui.OK(os.Stdout, "passing mouse and keyboard on: all Wayland protocols present")
			if n, placed, err := wayland.Monitors(); err == nil && n > 1 {
				if placed {
					ui.OK(os.Stdout, "%d monitors: each edge is on the outermost monitor of its side", n)
				} else {
					warn("%d monitors, but the compositor does not report their positions (xdg-output missing): the edge may lie on the wrong monitor and block the way to one of your own monitors", n)
				}
			}
			if ok, _ := wayland.HasShortcutsInhibit(); !ok {
				warn("desktop shortcuts (SUPER+…, say) cannot be held back while passing on: this compositor does not offer %s", wayland.ShortcutsInhibit)
			}
			if !wayland.CanCheckKeymap() {
				warn("xkbcli (libxkbcommon) is missing: visitors type here with this machine's keymap, not with theirs – foreign keymaps are taken only after a trial compile")
			}
		}
	} else {
		warn("mouse sharing: no Wayland session – this machine takes part in clipboard, files and dictation, but can neither send the mouse nor receive it (X11 will follow)")
	}

	// Desktop
	desk, derr := desktop.Detect(e.cfg.Desktop, desktop.OSEnv())
	if errors.Is(derr, desktop.ErrNoSession) {
		fail("%v", derr)
		fix("%s", desktop.NoSessionFix)
	} else if derr != nil {
		fail("desktop: %v", derr)
	} else if len(desk.Missing) > 0 {
		fail("desktop %s: missing %s", desk.Name, strings.Join(desk.Missing, ", "))
	} else {
		ui.OK(os.Stdout, "desktop %s: clipboard, pasting, recording present", desk.Name)
		if desk.Name == "kde" || desk.Name == "gnome" {
			warn("dictation types through ydotool here: characters arrive as US key codes – with another keymap, letters can be swapped (y/z on a German one) and non-ASCII characters go into the clipboard instead")
		}
		switch desk.Name {
		case "hyprland", "wlroots", "kde", "gnome":
			if err := probeClipWatch(ctx); err != nil {
				hint := ""
				if desk.Name == "gnome" {
					hint = " – GNOME does not offer the data-control protocol for it"
				}
				fail("the clipboard reports no changes (%v)%s; copying then does not go across by itself", err, hint)
			}
		}
		if (desk.Name == "kde" || desk.Name == "gnome") && exec.Command("pgrep", "-x", "ydotoold").Run() != nil {
			fail("ydotoold is not running – without it dictation pastes nothing (systemctl --user enable --now ydotool)")
		}
	}

	// Dictation
	if srv := e.cfg.Dictation.Server; srv != "" && srv != e.cfg.Name {
		ui.OK(os.Stdout, "dictation: transcribed on %s, mic %s", srv, micWord(e.cfg.Dictation.Mic))
	}
	if _, err := dictation.New(dictation.Options{Kind: e.cfg.Dictation.Backend, Model: e.cfg.Dictation.Model, Lang: e.cfg.Dictation.Lang}); err != nil {
		warn("dictation here: %v", err)
	} else {
		ui.OK(os.Stdout, "dictation here: %s ready", e.cfg.Dictation.Backend)
	}

	// Service and neighbors
	if !graphicalSessionRuns() {
		warn("graphical-session.target is not running – after the next login the services do not start by themselves (seamwalk setup shows the line for the session)")
	}
	if daemonRunning() {
		ui.OK(os.Stdout, "service running")
	} else {
		fail("service not running – systemctl --user enable --now seamwalk")
	}
	if dir, err := userUnitDir(); err == nil {
		for _, u := range oldUnits(dir) {
			warn("%s still runs the old command \"seamwalk %s\" (now \"seamwalk %s\")", u.Name, u.Old, u.New)
			fix("run seamwalk setup --service")
		}
	}
	peers := e.store.List()
	if len(peers) == 0 {
		warn("no machine paired yet – seamwalk pair")
	}
	cl := channel.NewClient(e.id, e.store)
	for _, p := range peers {
		start := time.Now()
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		hdr, _, err := cl.Call(cctx, p, "ping", nil, nil, 0, 1<<10)
		cancel()
		if err != nil {
			fail("%s (%s): %s", p.Name, p.Addr, shortErr(err))
		} else {
			ms := fmt.Sprintf("%.1f", float64(time.Since(start).Microseconds())/1000)
			where := string(p.Side)
			if p.Away {
				where = "away, edge closed"
			} else if p.Diagonal() {
				where += ", across a corner: there " + string(p.There())
			}
			ui.OK(os.Stdout, "%s (%s, %s): %s ms", p.Name, p.Addr, where, ms)
			if msg := node.SideMismatch(e.cfg.Name, p, peers, hdr.Meta["side_of_you"], hdr.Meta["side_at_you"]); msg != "" {
				warn("%s", msg)
			}
		}
	}

	fmt.Println()
	if text, ok := BrakeText(e.cfg); ok {
		ui.Info(os.Stdout, "%s", text)
	} else {
		warn("%s", text)
	}
	if usesEdgeKey(e) {
		ui.Info(os.Stdout, "edge key: the edge opens with a key you bind once (proposal: %s) – \"seamwalk setup\" shows the line for the key binding", edgeKeyName(e.cfg))
	}
	fmt.Println()
	fmt.Println("  " + ui.Bold("Limits"))
	for _, l := range Limits {
		ui.Info(os.Stdout, "%s", l)
	}
	fmt.Println()
	if bad > 0 {
		fmt.Printf("  %s\n\n", ui.Bad(map[bool]string{true: "1 item open", false: fmt.Sprintf("%d items open", bad)}[bad == 1]))
		return errQuiet
	}
	if warns > 0 {
		fmt.Printf("  %s\n\n", ui.Accent("ready, but "+plural(warns, "note above still waits", "notes above still wait")))
		return nil
	}
	fmt.Printf("  %s\n\n", ui.Good("all ready"))
	return nil
}

// edgeKeyName proposes an edge key that is not also the brake key.
func edgeKeyName(cfg config.Config) string {
	if cfg.ReleaseKey == 70 {
		return "Menu"
	}
	return "Scroll_Lock"
}

// usesEdgeKey: if an edge is on "hold" or "toggle" (in general or for one transition), it needs the key.
func usesEdgeKey(e *env) bool {
	if e.cfg.Edge == config.EdgeHold || e.cfg.Edge == config.EdgeToggle {
		return true
	}
	for _, p := range e.store.List() {
		if p.Edge == config.EdgeHold || p.Edge == config.EdgeToggle {
			return true
		}
	}
	return false
}

// Limits are the honest limits; the same ones are in the README.
var Limits = []string{
	"Passing mouse and keyboard on and receiving them works under Wayland: Hyprland and Sway, and new on KDE Plasma and GNOME, so far tested only in virtual machines (Plasma 6.8, GNOME 51). X11 takes part in clipboard, files and dictation, but not in the mouse.",
	"KDE and GNOME: a visitor types with the layout of the machine visited, a window cannot be dragged across the edge, and a locked machine takes no visitor.",
	"Several monitors: each edge is on the outermost monitor of its side, as long as the compositor reports the positions, and moves along when monitors are plugged in or out; checked on headless Sway desktops, not yet on a real multi-monitor setup.",
	"At an edge with a neighbor, seamwalk watches an invisible band 8 pixels wide: scroll bars, hot corners and the outermost pixels of a bar there cannot be reached (locking that edge helps).",
	"Key repeat happens on the machine over there: if the network stalls longer than the repeat delay, it repeats a held key until the release arrives.",
	"Your keyboard layout travels along; a machine without xkbcli (libxkbcommon) keeps its own, and AltGr characters (@, €, {) can be missing there. If the machine you sit at locks, the visit ends; if the other one locks, you type into its lock screen.",
	"Under Wayland you cannot drag files across the edge – send them with seamwalk send.",
	"Paired means full trust: a paired neighbor may type and click on your machine.",
	"seamwalk does not bind dictation keys itself; seamwalk setup shows the lines.",
}

func cmdDemo(ctx context.Context, args []string) error {
	fs := newFlags("demo", "")
	keep := fs.Bool("keep", false, "do not delete the folders of the two nodes")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "seamwalk-demo-")
	if err != nil {
		return err
	}
	if !*keep {
		defer os.RemoveAll(dir)
	}
	fmt.Println()
	fmt.Println("  " + ui.Bold("seamwalk demo") + ui.Dim(" – two machines on this computer; mouse, keyboard, mic and clipboard stay untouched"))
	fmt.Println()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rep, _, err := demo.Run(ctx, dir, os.Stdout)
	if *keep {
		fmt.Println(ui.Dim("  folder: " + dir))
	}
	fmt.Println()
	if err != nil {
		return err
	}
	if rep.Failed() > 0 {
		return errQuiet
	}
	return nil
}

var reloadReq = ctlReq("reload")

// LocalSubnets returns the IPv4 networks of this machine (without loopback, Docker, bridges) as CIDR. Replaceable for tests.
var LocalSubnets = func() []string {
	ifs, _ := net.Interfaces()
	var out []string
	seen := map[string]bool{}
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || strings.HasPrefix(i.Name, "docker") || strings.HasPrefix(i.Name, "br-") || strings.HasPrefix(i.Name, "veth") || strings.HasPrefix(i.Name, "tailscale") {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
				n := (&net.IPNet{IP: ipn.IP.Mask(ipn.Mask), Mask: ipn.Mask}).String()
				if !seen[n] {
					seen[n] = true
					out = append(out, n)
				}
			}
		}
	}
	return out
}

// keyName names a brake key for people: known names, otherwise the evdev code with a hint how to find it.
func keyName(code uint32) string {
	switch code {
	case 119:
		return "Pause"
	case 70:
		return "Scroll Lock"
	}
	return fmt.Sprintf("key with evdev code %d", code)
}

// BrakeText describes the emergency brake in one sentence (the same in `check`, `setup` and the README). ok is false
// when there is none at all.
func BrakeText(c config.Config) (string, bool) {
	var ways []string
	if c.ReleaseKey != 0 {
		ways = append(ways, keyName(c.ReleaseKey))
	}
	if c.ReleaseEsc {
		ways = append(ways, "Esc three times within a second")
	}
	if len(ways) == 0 {
		return "No emergency brake set: if the lock screen is active over there or a program holds the pointer, the mouse does not come back (set brake_key or brake_esc)", false
	}
	return "Emergency brake during a visit: " + strings.Join(ways, " or ") + " brings the mouse back at once", true
}

func brakeLine(c config.Config) string {
	t, _ := BrakeText(c)
	return t
}

// netWord names the network setting the way the interface shows it.
func netWord(n string) string {
	switch n {
	case "lan", "":
		return "home network"
	case "tailscale":
		return "Tailscale"
	}
	return n
}

// dictatedWord says where a dictation went: typed, or into the clipboard because the tool could not type it.
func dictatedWord(r node.DictationResult) string {
	if r.Clipboard {
		return "put into the clipboard"
	}
	return "pasted"
}

// micWord names the mic setting in words instead of by its key (target, seat).
func micWord(m string) string {
	switch m {
	case config.MicTarget, "":
		return "machine with the mouse"
	case config.MicSeat:
		return "seat machine"
	}
	return m
}

// startUnitsLine is the command setup --service prints after writing the units. If a unit existed before, a service
// (perhaps still 0.6) may be running, and enable --now would leave it running as it is, so the line restarts it.
func startUnitsLine(existed bool) string {
	if existed {
		return "systemctl --user daemon-reload && systemctl --user restart seamwalk seamwalk-tray"
	}
	return "systemctl --user daemon-reload && systemctl --user enable --now seamwalk seamwalk-tray"
}
