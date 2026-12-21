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
	fs := newFlags("einrichten", "[--dienst]")
	writeUnit := fs.Bool("dienst", false, "systemd-User-Units (Dienst und Symbol) nach ~/.config/systemd/user/ schreiben")
	if _, err := parse(fs, args); err != nil {
		return err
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
	fmt.Println("  " + ui.Bold("Dienst"))
	exe, _ := os.Executable()
	unit := Unit(exe)
	if *writeUnit {
		dir, _ := os.UserConfigDir()
		p := filepath.Join(dir, "systemd", "user", "seamwalk.service")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(unit), 0o644); err != nil {
			return err
		}
		ui.OK(os.Stdout, "geschrieben: %s", p)
		tp := filepath.Join(dir, "systemd", "user", "seamwalk-tray.service")
		if err := os.WriteFile(tp, []byte(TrayUnit(exe)), 0o644); err != nil {
			return err
		}
		ui.OK(os.Stdout, "geschrieben: %s %s", tp, ui.Dim("(Symbol im Systemabschnitt; Oberfläche: seamwalk gui)"))
		apps, icon, err := writeLauncher(exe)
		if err != nil {
			return err
		}
		ui.OK(os.Stdout, "geschrieben: %s %s", apps, ui.Dim("(seamwalk im App-Starter)"))
		ui.OK(os.Stdout, "geschrieben: %s", icon)
		fmt.Println("  systemctl --user daemon-reload && systemctl --user enable --now seamwalk seamwalk-tray")
	} else {
		fmt.Println(ui.Dim("  Das Arch-Paket bringt die Unit mit; sonst schreibt `seamwalk einrichten --dienst` sie. Danach:"))
		fmt.Println("  systemctl --user enable --now seamwalk")
	}
	if !graphicalSessionRuns() {
		fmt.Println()
		ui.Warn(os.Stdout, "graphical-session.target läuft hier nicht (Sway, Hyprland ohne uwsm): die Dienste starten nach dem Anmelden nicht von selbst")
		fmt.Println(ui.Dim("  In die Sitzungs-Konfiguration (Hyprland: hyprland.conf, Sway: config):"))
		fmt.Println("  exec-once = " + autostartHint + "      # Sway: exec statt exec-once")
	}
	fmt.Println()
	edgeKey := edgeKeyName(e.cfg)
	fmt.Println("  " + ui.Bold("Tasten (Hyprland: hyprland.conf, bei Omarchy ~/.config/hypr/bindings.conf)"))
	for _, l := range []string{
		"bind  = SUPER, F12, exec, seamwalk diktat umschalten",
		"# " + brakeLine(e.cfg),
		"# Fehlt die Taste, in config.json \"notbremse_taste\" auf den evdev-Code einer vorhandenen setzen (`sudo evtest`, `wev`).",
		"# Freigabe-Taste, eine von beiden Varianten:",
		"bind  = , " + edgeKey + ", exec, seamwalk kante wechseln      # A: Taste schaltet um",
		"# bind  = , " + edgeKey + ", exec, seamwalk kante druecken    # B: Taste halten …",
		"# bindr = , " + edgeKey + ", exec, seamwalk kante loslassen   # … und loslassen",
	} {
		fmt.Println("  " + l)
	}
	fmt.Println(ui.Dim("  Die Diktat-Taste muss auf jedem Rechner gebunden sein."))
	fmt.Println()
	return nil
}

// probeClipWatch prüft, ob der Desktop Änderungen der Zwischenablage meldet: wl-paste --watch läuft dann weiter,
// sonst beendet es sich sofort mit Fehler. Gelesen wird nichts.
func probeClipWatch(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 700*time.Millisecond)
	defer cancel()
	var stderr strings.Builder
	cmd := exec.CommandContext(ctx, "wl-paste", "--watch", "true")
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil // lief bis zum Abbruch: Meldungen kommen an
	}
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		msg, _, _ = strings.Cut(msg, "\n")
		return errors.New(strings.TrimPrefix(msg, "error: "))
	}
	if err != nil {
		return err
	}
	return errors.New("wl-paste --watch endete sofort")
}

func lookPath(s string) bool { _, err := exec.LookPath(s); return err == nil }

// FirewallHints schlägt Freigaben vor; seamwalk setzt sie nie selbst.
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
			out = []string{"sudo ufw allow " + tcp + "/tcp   # besser: mit „from <Heimnetz>“ eingrenzen"}
		}
		return out
	case has("firewall-cmd"):
		if cfg.Net == config.NetTailscale {
			return []string{
				"sudo firewall-cmd --permanent --zone=trusted --add-interface=tailscale0",
				"sudo firewall-cmd --reload",
			}
		}
		// Die Zone, in der die Netzwerkschnittstelle steckt (meist die Standardzone, oft „public“).
		return []string{
			fmt.Sprintf("sudo firewall-cmd --permanent --zone=$(firewall-cmd --get-default-zone) --add-port=%d/tcp --add-port=%d/tcp", cfg.Port, cfg.PairPort),
			"sudo firewall-cmd --reload",
		}
	}
	return []string{ui.Dim("keine ufw/firewalld gefunden – wenn eine Firewall läuft: ") + tcp + "/tcp im Heimnetz freigeben"}
}

// Unit ist die systemd-User-Unit des Dienstes. Gleich mit contrib/systemd/seamwalk.service (ohne Kommentarzeilen,
// TestSystemdUnitsMatchContrib). Die Härtung wirkt im Benutzermodus per seccomp und NoNewPrivileges; Optionen mit
// eigenem Namensraum (PrivateTmp, ProtectHostname, ProtectSystem) fehlen bewusst, sie brauchen dort unprivilegierte
// User-Namespaces (docs/entscheidungen/2026-12-21-lieferkette-und-unit-haertung.md).
func Unit(exe string) string {
	return `[Unit]
Description=seamwalk – Maus, Tastatur, Zwischenablage, Dateien und Diktat teilen
After=graphical-session.target
PartOf=graphical-session.target

[Service]
ExecStart=` + exe + ` dienst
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

// DesktopEntry ist der Eintrag für den App-Starter; er öffnet die Oberfläche.
func DesktopEntry(exe string) string {
	return `[Desktop Entry]
Type=Application
Name=seamwalk
GenericName=Maus, Tastatur und Dateien zwischen Rechnern teilen
Comment=Anordnung, Koppeln, Dateien senden und Einstellungen von seamwalk
Exec=` + exe + ` gui
Icon=seamwalk
Terminal=false
Categories=Utility;Network;
Keywords=Maus;Tastatur;Zwischenablage;Dateien;Diktat;Rechner;koppeln;
StartupNotify=false
`
}

// writeLauncher legt App-Starter-Eintrag und Symbol nach ~/.local/share – für Installationen ohne Paket
// (das Arch-Paket bringt beides unter /usr/share mit).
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

// TrayUnit ist die systemd-User-Unit für das Symbol im Systemabschnitt. Sie bleibt ohne Härtung über UMask hinaus: Das
// Symbol startet Browser und Dateimanager, die als Kinder jede Einschränkung erben würden (NoNewPrivileges bricht
// Snap-Programme, SystemCallArchitectures=native 32-Bit-Programme, die man von dort aus startet).
func TrayUnit(exe string) string {
	return `[Unit]
Description=seamwalk – Symbol im Systemabschnitt der Leiste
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

// graphicalSessionRuns sagt, ob systemd --user graphical-session.target gestartet hat. Das tun uwsm, KDE und GNOME;
// Sway und Hyprland ohne uwsm nicht – dort starten die Dienste nach dem Anmelden nicht von selbst.
func graphicalSessionRuns() bool {
	out, err := exec.Command("systemctl", "--user", "is-active", "graphical-session.target").Output()
	state := strings.TrimSpace(string(out))
	if err != nil && state == "" {
		return true // systemd nicht erreichbar (kein Benutzer-Bus, ssh): nichts behaupten
	}
	return state == "active"
}

// autostartHint ist die Zeile für die Sitzungs-Konfiguration, wenn graphical-session.target nicht läuft.
const autostartHint = "systemctl --user import-environment WAYLAND_DISPLAY HYPRLAND_INSTANCE_SIGNATURE SWAYSOCK XDG_CURRENT_DESKTOP DISPLAY && systemctl --user start seamwalk"

func cmdCheck(ctx context.Context, args []string) error {
	if _, err := parse(newFlags("pruefen", ""), args); err != nil {
		return err
	}
	bad, warns := 0, 0
	warn := func(f string, a ...any) { warns++; ui.Warn(os.Stdout, f, a...) }
	fail := func(f string, a ...any) { bad++; ui.Fail(os.Stdout, f, a...) }
	fmt.Println()
	e, err := load()
	if err != nil {
		fail("Einstellungen: %v", err)
		return errQuiet
	}
	ui.OK(os.Stdout, "Rechner %s, Netz %s, Kante %s%s", ui.Bold(e.cfg.Name), netWord(e.cfg.Net), e.cfg.Edge, map[bool]string{true: ", Platz-Rechner"}[e.cfg.Seat])
	ui.OK(os.Stdout, "Zertifikat %s", ui.Dim(e.id.Fingerprint[:23]+"…"))
	if msg := node.SeatConflict(e.cfg.Name, e.cfg.Seat, e.store.List()); msg != "" {
		warn("%s", msg)
	}
	if msg := node.SideConflict(e.store.List()); msg != "" {
		warn("%s", msg)
	}

	// Eingabe: Abfangen und Einspielen
	if e.cfg.Desktop == "fake" {
		ui.OK(os.Stdout, "Maus weitergeben: Test-Desktop (desktop: fake) – echte Maus und Tastatur bleiben unberührt")
	} else if wayland.Available() {
		missing, err := wayland.Probe()
		switch {
		case err != nil:
			if strings.Contains(err.Error(), "108") || strings.Contains(err.Error(), "invalid argument") {
				fail("Maus weitergeben: Wayland-Socket nicht erreichbar – ist der Pfad von XDG_RUNTIME_DIR länger als 100 Zeichen? Einen kürzeren Ordner wählen (%v)", err)
			} else {
				fail("Maus weitergeben: Wayland nicht erreichbar: %v", err)
			}
		case len(missing) > 0:
			fail("Maus weitergeben geht hier nicht: dem Compositor fehlen %s (nötig sind wlroots-Protokolle wie bei Hyprland oder Sway)", strings.Join(missing, ", "))
		default:
			ui.OK(os.Stdout, "Maus und Tastatur weitergeben: alle Wayland-Protokolle da")
			if n, placed, err := wayland.Monitors(); err == nil && n > 1 {
				if placed {
					ui.OK(os.Stdout, "%d Monitore: jede Kante liegt am äußersten Monitor ihrer Seite", n)
				} else {
					warn("%d Monitore, aber der Compositor nennt ihre Lage nicht (xdg-output fehlt): der Randstreifen kann am falschen Monitor liegen und den Weg zu einem eigenen Monitor versperren", n)
				}
			}
			if ok, _ := wayland.HasShortcutsInhibit(); !ok {
				warn("Tastenkürzel des Desktops (z. B. SUPER+…) lassen sich beim Weitergeben nicht unterdrücken: Dieser Compositor bietet %s nicht an", wayland.ShortcutsInhibit)
			}
			if !wayland.CanCheckKeymap() {
				warn("xkbcli (libxkbcommon) fehlt: Besucher tippen hier mit der eigenen Belegung, nicht mit ihrer – fremde Belegungen werden nur nach einer Probeübersetzung übernommen")
			}
		}
	} else {
		warn("Maus weitergeben: keine Wayland-Sitzung – dieser Rechner nimmt an Zwischenablage, Dateien und Diktat teil, die Maus kann er weder weitergeben noch empfangen (X11, KDE und GNOME folgen)")
	}

	// Desktop
	desk, derr := desktop.Detect(e.cfg.Desktop, desktop.OSEnv())
	if derr != nil {
		fail("Desktop: %v", derr)
	} else if len(desk.Missing) > 0 {
		fail("Desktop %s: es fehlt %s", desk.Name, strings.Join(desk.Missing, ", "))
	} else {
		ui.OK(os.Stdout, "Desktop %s: Zwischenablage, Einfügen, Aufnahme da", desk.Name)
		if desk.Name == "kde" || desk.Name == "gnome" {
			warn("Diktat tippt hier über ydotool: Zeichen kommen als US-Tastencodes an – mit deutscher Belegung können y/z vertauscht sein und Umlaute fehlen")
		}
		switch desk.Name {
		case "hyprland", "wlroots", "kde", "gnome":
			if err := probeClipWatch(ctx); err != nil {
				hint := ""
				if desk.Name == "gnome" {
					hint = " – GNOME bietet dafür das Protokoll data-control nicht an"
				}
				fail("Zwischenablage meldet keine Änderungen (%v)%s; Kopieren geht dann nicht von selbst hinüber", err, hint)
			}
		}
		if (desk.Name == "kde" || desk.Name == "gnome") && exec.Command("pgrep", "-x", "ydotoold").Run() != nil {
			fail("ydotoold läuft nicht – ohne ihn fügt das Diktat nichts ein (systemctl --user enable --now ydotool)")
		}
	}

	// Diktat
	if srv := e.cfg.Dictation.Server; srv != "" && srv != e.cfg.Name {
		ui.OK(os.Stdout, "Diktat: transkribiert auf %s, Mikrofon %s", srv, micWord(e.cfg.Dictation.Mic))
	}
	if _, err := dictation.New(dictation.Options{Kind: e.cfg.Dictation.Backend, Model: e.cfg.Dictation.Model, Lang: e.cfg.Dictation.Lang}); err != nil {
		warn("Diktat hier: %v", err)
	} else {
		ui.OK(os.Stdout, "Diktat hier: %s bereit", e.cfg.Dictation.Backend)
	}

	// Dienst und Nachbarn
	if !graphicalSessionRuns() {
		warn("graphical-session.target läuft nicht – nach dem nächsten Anmelden starten die Dienste nicht von selbst (seamwalk einrichten zeigt die Zeile für die Sitzung)")
	}
	if daemonRunning() {
		ui.OK(os.Stdout, "Dienst läuft")
	} else {
		fail("Dienst läuft nicht – systemctl --user enable --now seamwalk")
	}
	peers := e.store.List()
	if len(peers) == 0 {
		warn("noch kein Rechner gekoppelt – seamwalk koppeln")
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
			ms := strings.Replace(fmt.Sprintf("%.1f", float64(time.Since(start).Microseconds())/1000), ".", ",", 1) // deutsch wie die Oberfläche
			where := string(p.Side)
			if p.Away {
				where = "abseits, Übergang zu"
			} else if p.Diagonal() {
				where += ", über Eck: drüben " + string(p.There())
			}
			ui.OK(os.Stdout, "%s (%s, %s): %s ms", p.Name, p.Addr, where, ms)
			if msg := node.SideMismatch(e.cfg.Name, p, peers, hdr.Meta["seite_von_dir"], hdr.Meta["seite_bei_dir"]); msg != "" {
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
		ui.Info(os.Stdout, "Kanten-Taste: Die Kante öffnet eine Taste, die du einmal belegst (Vorschlag: %s) – die Zeile für die Tastenbelegung zeigt „seamwalk einrichten“", edgeKeyName(e.cfg))
	}
	fmt.Println()
	fmt.Println("  " + ui.Bold("Grenzen"))
	for _, l := range Limits {
		ui.Info(os.Stdout, "%s", l)
	}
	fmt.Println()
	if bad > 0 {
		fmt.Printf("  %s\n\n", ui.Bad(map[bool]string{true: "1 Punkt offen", false: fmt.Sprintf("%d Punkte offen", bad)}[bad == 1]))
		return errQuiet
	}
	if warns > 0 {
		fmt.Printf("  %s\n\n", ui.Accent("bereit, aber "+plural(warns, "Hinweis", "Hinweise")+" oben warten noch"))
		return nil
	}
	fmt.Printf("  %s\n\n", ui.Good("alles bereit"))
	return nil
}

// edgeKeyName schlägt eine Kanten-Taste vor, die nicht zugleich die Notbremse ist.
func edgeKeyName(cfg config.Config) string {
	if cfg.ReleaseKey == 70 {
		return "Menu"
	}
	return "Scroll_Lock"
}

// usesEdgeKey: Steht eine Kante auf „halten“ oder „umschalten“ (allgemein oder für einen Übergang), braucht sie die Taste.
func usesEdgeKey(e *env) bool {
	if e.cfg.Edge == config.EdgeHold || e.cfg.Edge == config.EdgeToggle {
		return true
	}
	for _, p := range e.store.List() {
		if p.Edge == "halten" || p.Edge == "umschalten" {
			return true
		}
	}
	return false
}

// Limits sind die ehrlichen Grenzen; dieselben stehen in der README.
var Limits = []string{
	"Maus und Tastatur weitergeben und empfangen geht heute nur unter Hyprland und Sway (wlroots-Protokolle). X11, KDE und GNOME nehmen an Zwischenablage, Dateien und Diktat teil, aber nicht an der Maus.",
	"Mehrere Monitore: die Kante liegt am äußersten Monitor ihrer Seite, sofern der Compositor die Lage nennt, und wandert beim An- und Abstecken mit; geprüft auf unsichtbaren Sway-Desktops, am echten Mehrmonitor-Aufbau noch nicht.",
	"Der Randstreifen ist 8 Pixel breit und unsichtbar: Bildlaufleisten, heiße Ecken und der äußerste Rand einer Leiste sind an Kanten mit Nachbar nicht erreichbar (dagegen hilft, diesen Übergang zu sperren).",
	"Die Tastenwiederholung macht der Rechner drüben: Stockt das Netz länger als die Wiederholverzögerung, wiederholt er eine gehaltene Taste, bis das Loslassen ankommt.",
	"Deine Tastaturbelegung reist mit; ein Rechner mit seamwalk 0.1.0 behält seine eigene, dort können AltGr-Zeichen (@, €, {) fehlen. Sperrt sich der Rechner, an dem du sitzt, endet der Besuch; sperrt sich der andere, tippst du in sein Sperrfeld.",
	"Ziehen über die Kante gibt es unter Wayland nicht – Dateien mit seamwalk senden.",
	"Gekoppelt heißt volles Vertrauen: Ein gekoppelter Nachbar darf bei dir tippen und klicken.",
	"Diktat-Tasten bindet seamwalk nicht selbst; seamwalk einrichten zeigt die Zeilen.",
}

func cmdDemo(ctx context.Context, args []string) error {
	fs := newFlags("vorfuehren", "")
	keep := fs.Bool("behalten", false, "Ordner der beiden Knoten nicht löschen")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "seamwalk-vorfuehrung-")
	if err != nil {
		return err
	}
	if !*keep {
		defer os.RemoveAll(dir)
	}
	fmt.Println()
	fmt.Println("  " + ui.Bold("seamwalk vorführen") + ui.Dim(" – zwei Rechner auf diesem Gerät, Maus, Tastatur, Mikrofon und Zwischenablage bleiben unberührt"))
	fmt.Println()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rep, _, err := demo.Run(ctx, dir, os.Stdout)
	if *keep {
		fmt.Println(ui.Dim("  Ordner: " + dir))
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

var reloadReq = ctlReq("neuladen")

// LocalSubnets liefert die IPv4-Netze dieses Rechners (ohne Loopback, Docker, Bridges) als CIDR. Für Tests ersetzbar.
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

// keyName nennt eine Notbremse-Taste für Menschen: bekannte Namen, sonst den evdev-Code samt Hinweis, wie man ihn findet.
func keyName(code uint32) string {
	switch code {
	case 119:
		return "Pause"
	case 70:
		return "Rollen (Scroll Lock)"
	}
	return fmt.Sprintf("Taste mit dem evdev-Code %d", code)
}

// BrakeText beschreibt die Notbremse in einem Satz (derselbe in `pruefen`, `einrichten` und der README). ok ist falsch,
// wenn es gar keine gibt.
func BrakeText(c config.Config) (string, bool) {
	var ways []string
	if c.ReleaseKey != 0 {
		ways = append(ways, keyName(c.ReleaseKey))
	}
	if c.ReleaseEsc {
		ways = append(ways, "dreimal Esc binnen einer Sekunde")
	}
	if len(ways) == 0 {
		return "Keine Notbremse eingestellt: Ist drüben der Sperrbildschirm aktiv oder hält ein Programm den Zeiger fest, kommt die Maus nicht zurück (notbremse_taste oder notbremse_esc setzen)", false
	}
	return "Notbremse beim Weitergeben: " + strings.Join(ways, " oder ") + " holt die Maus sofort zurück", true
}

func brakeLine(c config.Config) string {
	t, _ := BrakeText(c)
	return t
}

// netWord nennt die Netz-Einstellung so, wie die Oberfläche sie zeigt.
func netWord(n string) string {
	switch n {
	case "lan", "":
		return "Heimnetz"
	case "tailscale":
		return "Tailscale"
	}
	return n
}

// dictatedWord sagt, wohin ein Diktat ging: getippt, oder in die Zwischenablage, weil das Werkzeug es nicht tippen konnte.
func dictatedWord(r node.DictationResult) string {
	if r.Clipboard {
		return "in die Zwischenablage gelegt"
	}
	return "eingefügt"
}

// micWord nennt die Mikrofon-Einstellung in Worten statt mit ihrem Schlüssel (ziel, platz).
func micWord(m string) string {
	switch m {
	case "ziel", "":
		return "Rechner mit der Maus"
	case "platz":
		return "Platz-Rechner"
	}
	return m
}
