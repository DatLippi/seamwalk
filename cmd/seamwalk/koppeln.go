package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/ctl"
	"github.com/datlippi/seamwalk/internal/discovery"
	"github.com/datlippi/seamwalk/internal/node"
	"github.com/datlippi/seamwalk/internal/pairing"
	"github.com/datlippi/seamwalk/internal/trust"
	"github.com/datlippi/seamwalk/internal/ui"
)

func cmdPair(ctx context.Context, args []string) error {
	fs := newFlags("koppeln", "[ADRESSE] [--seite links|rechts|oben|unten]")
	sideFlag := fs.String("seite", "", "wo der andere Rechner von hier aus steht (nur mit ADRESSE)")
	code := fs.String("code", "", "entfallen: den Code in der Abfrage oder über die Standardeingabe eingeben")
	replace := fs.Bool("ersetzen", false, "einen gleichnamigen, früher gekoppelten Rechner ersetzen (etwa nach Neuinstallation)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *code != "" {
		return errCodeFlag
	}
	e, err := load()
	if err != nil {
		return err
	}
	self := pairing.Hello{Name: e.cfg.Name, Fingerprint: e.id.Fingerprint, Port: e.cfg.Port, Seat: e.cfg.Seat, Cert: &e.id.Cert}
	if len(pos) == 0 {
		if *sideFlag != "" {
			return errors.New("--seite gilt nur beim Beitreten (mit ADRESSE); der wartende Rechner übernimmt die Wahl des anderen")
		}
		return pairWait(ctx, e, self, *replace)
	}
	return pairJoin(ctx, e, self, pos[0], *sideFlag, *replace)
}

// errCodeFlag: Der Code gehört nicht in die Befehlszeile. Die steht in /proc/<pid>/cmdline, und jedes Konto auf
// diesem Rechner kann sie lesen und mit dem Code selbst zuerst koppeln. Die Abfrage liest von der Standardeingabe,
// auch ohne Terminal.
var errCodeFlag = errors.New("--code gibt es nicht mehr: Was in der Befehlszeile steht, kann jedes Konto auf diesem Rechner mitlesen. Den Code in der Abfrage eingeben oder über die Standardeingabe geben, etwa: echo CODE | seamwalk koppeln ADRESSE")

func pairWait(ctx context.Context, e *env, self pairing.Hello, replace bool) error {
	sess, err := pairing.NewSession(nil)
	if err != nil {
		return err
	}
	host, err := listenHost(e.cfg)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(e.cfg.PairPort)))
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return fmt.Errorf("Port %d ist belegt – läuft schon ein `seamwalk koppeln` (oder der Dienst nutzt ihn)? Anderen Port: `kopplungs_port` in config.json", e.cfg.PairPort)
		}
		return fmt.Errorf("Port %d gesperrt: %w", e.cfg.PairPort, err)
	}
	fmt.Println()
	fmt.Println("  " + ui.Bold("Kopplungs-Code für "+e.cfg.Name))
	fmt.Println()
	fmt.Print(ui.BigCode(sess.Code()))
	fmt.Println(ui.Dim("    " + sess.Code()[:3] + " " + sess.Code()[3:]))
	fmt.Println()
	addrs := localAddrs(e.cfg)
	target := e.cfg.Name
	if len(addrs) > 0 {
		target = addrs[0]
	}
	if e.cfg.PairPort != config.DefaultPairPort {
		target = net.JoinHostPort(target, strconv.Itoa(e.cfg.PairPort))
	}
	fmt.Println("  Auf dem anderen Rechner eingeben:  " + ui.Accent("seamwalk koppeln "+target))
	if len(addrs) > 1 {
		fmt.Println(ui.Dim("  andere Adressen dieses Rechners: " + strings.Join(addrs[1:], ", ")))
	}
	fmt.Println(ui.Dim(fmt.Sprintf("  gültig bis %s · höchstens %d Fehlversuche · Abbrechen mit Strg+C", sess.Expires().Format("15:04:05"), pairing.MaxFailures)))
	fmt.Println()
	res, err := pairing.ServeCheck(ctx, ln, sess, self, pairCheck(e, replace), func(remote string, err error) {
		var rj *pairing.Rejected
		if errors.As(err, &rj) {
			msg := rj.Reason
			if rj.By != "" {
				msg = err.Error()
			}
			if strings.Contains(msg, sideClashMark) {
				short, _, _ := strings.Cut(msg, " – "+sideClashMark)
				ui.Info(os.Stdout, "%s – der Beitretende probiert eine andere Seite · der Code gilt weiter", short)
				return
			}
			ui.Fail(os.Stdout, "nicht gekoppelt: %s · der Code gilt weiter", msg)
			return
		}
		ui.Fail(os.Stdout, "Versuch von %s: %s (%d/%d)", hostOnly(remote), attemptErr(err), sess.Failures(), pairing.MaxFailures)
	})
	if err != nil {
		if errors.Is(err, context.Canceled) {
			fmt.Println(ui.Dim("  abgebrochen"))
			return nil
		}
		return err
	}
	return finishPairing(e, node.PeerFromPairing(res.Peer, res.RemoteAddr, waitingSide(e, res.Peer)), replace)
}

func pairJoin(ctx context.Context, e *env, self pairing.Hello, target, sideFlag string, replace bool) error {
	addr, err := resolveTarget(ctx, e.cfg, target)
	if err != nil {
		return err
	}
	fmt.Println(ui.Dim("  verbinde mit " + addr + " …"))
	if err := pairing.Probe(ctx, addr); err != nil {
		return joinErr(ctx, err, target, addr)
	}
	in := bufio.NewReader(os.Stdin)
	side := freeSide(e.store.List(), "")
	chosen := false // hat der Mensch die Seite selbst gewählt? Dann wird sie nicht still geändert
	if sideFlag != "" {
		chosen = true
		if side, err = trust.ParseSide(sideFlag); err != nil {
			return err
		}
	} else if isTTY() {
		fmt.Printf("  Wo steht der andere Rechner (%s) von hier aus? %s ", target, ui.Dim("[links/rechts/oben/unten] ("+string(side)+")"))
		line, _ := in.ReadString('\n')
		if line = strings.TrimSpace(line); line != "" {
			chosen = true
			if side, err = trust.ParseSide(line); err != nil {
				return err
			}
		}
	}
	fmt.Printf("  Code von %s: ", target)
	code, _ := in.ReadString('\n')
	if !isTTY() {
		fmt.Println() // ohne Terminal gibt es kein Echo der Eingabe
	}
	if code, err = normalizeCode(code); err != nil {
		return err
	}
	res, side, err := joinWithSides(ctx, e, self, addr, code, side, chosen, replace, func(next, was trust.Side) {
		fmt.Println(ui.Dim(fmt.Sprintf("  drüben ist diese Kante schon belegt – nehme %s von hier statt %s", next, was)))
	})
	if err != nil {
		return joinErr(ctx, err, target, addr)
	}
	return finishPairing(e, node.PeerFromPairing(res.Peer, res.RemoteAddr, side), replace)
}

// joinWithSides tritt dem wartenden Rechner bei. Ist die vorgeschlagene Seite auf der wartenden Seite belegt (dritter
// Rechner an einem Nabel), probiert es die übrigen Seiten durch; eine Ablehnung kostet weder Code noch Versuch. Eine
// Seite, die der Mensch selbst gewählt hat (chosen), bleibt, wie sie ist. onNext meldet jeden Wechsel.
func joinWithSides(ctx context.Context, e *env, self pairing.Hello, addr, code string, side trust.Side, chosen, replace bool, onNext func(next, was trust.Side)) (*pairing.Result, trust.Side, error) {
	base := pairCheck(e, replace)
	joinCheck := func(h pairing.Hello) error {
		if err := base(h); err != nil {
			return err
		}
		if other := sideTaken(e.store.List(), side, h.Name); other != "" {
			hint := "alle vier Seiten sind belegt – erst einen Rechner entkoppeln (`seamwalk entkoppeln NAME`)"
			if fs := freeSides(e.store.List(), h.Name); len(fs) > 0 {
				hint = "mit --seite " + strings.Join(fs, " oder --seite ") + " koppeln"
			}
			return fmt.Errorf("auf %s liegt %s schon %s – "+sideClashMark+"; %s", e.cfg.Name, other, side, hint)
		}
		return nil
	}
	tried := map[trust.Side]bool{}
	for {
		tried[side] = true
		self.Side = string(side)
		res, err := pairing.JoinCheck(ctx, addr, code, self, joinCheck)
		var rj *pairing.Rejected
		if err == nil || chosen || !errors.As(err, &rj) || !strings.Contains(rj.Reason, sideClashMark) {
			return res, side, err
		}
		next := trust.Side("")
		for _, s := range []trust.Side{trust.Right, trust.Left, trust.Top, trust.Bottom} {
			if !tried[s] && sideTaken(e.store.List(), s, "") == "" {
				next = s
				break
			}
		}
		if next == "" {
			return res, side, err
		}
		onNext(next, side)
		side = next
	}
}

// sideClashMark steht in jeder Meldung über eine belegte Seite; der Beitretende erkennt daran, dass er eine andere
// Seite versuchen kann.
const sideClashMark = "an einer Kante steht nur ein Rechner"

// pairCheck prüft das Hello der Gegenstelle, bevor eine der beiden Seiten speichert.
func pairCheck(e *env, replace bool) func(pairing.Hello) error {
	return func(h pairing.Hello) error {
		if !trust.ValidName(h.Name) {
			return fmt.Errorf("ungültiger Rechnername %q", h.Name)
		}
		if h.Name == e.cfg.Name {
			return fmt.Errorf("beide Rechner heißen %q – auf einem der beiden `name` in config.json ändern", h.Name)
		}
		if q, ok := e.store.Get(h.Name); ok && q.Fingerprint != h.Fingerprint && !replace {
			how := "`seamwalk koppeln --ersetzen` nehmen"
			if e.gui {
				how = "in der Oberfläche einen neuen Code mit „Ersetzen“ anzeigen"
			}
			return fmt.Errorf("auf %s ist schon ein anderer Rechner namens %q gekoppelt; neu installiert? Dann auf %s %s", e.cfg.Name, h.Name, e.cfg.Name, how)
		}
		// Wartende Seite: h.Side sagt, wo wir aus Sicht des Beitretenden stehen; er steht also auf der Gegenseite.
		if hs, err := trust.ParseSide(h.Side); err == nil {
			if other := sideTaken(e.store.List(), hs.Opposite(), h.Name); other != "" {
				var free []string
				for _, s := range freeSides(e.store.List(), h.Name) {
					fs, _ := trust.ParseSide(s)
					free = append(free, "--seite "+string(fs.Opposite()))
				}
				hint := "alle vier Seiten von " + e.cfg.Name + " sind belegt – dort erst einen Rechner entkoppeln"
				if len(free) > 0 {
					hint = "beim Beitreten " + strings.Join(free, " oder ") + " angeben (so steht " + h.Name + " auf einer freien Seite von " + e.cfg.Name + ")"
				}
				return fmt.Errorf("auf %s liegt %s schon %s – "+sideClashMark+"; %s", e.cfg.Name, other, hs.Opposite(), hint)
			}
		}
		return nil
	}
}

// freeSide liefert want, wenn diese Seite frei ist, sonst die erste freie (rechts, links, oben, unten). Sind alle
// belegt, bleibt es bei want bzw. rechts.
func freeSide(ps []trust.Peer, want trust.Side) trust.Side {
	used := map[trust.Side]bool{}
	for _, p := range ps {
		used[p.Side] = true
	}
	if want != "" && !used[want] {
		return want
	}
	for _, s := range []trust.Side{trust.Right, trust.Left, trust.Top, trust.Bottom} {
		if !used[s] {
			return s
		}
	}
	if want != "" {
		return want
	}
	return trust.Right
}

// freeSides nennt alle Seiten, auf denen kein anderer Nachbar als name steht.
func freeSides(ps []trust.Peer, name string) []string {
	var out []string
	for _, s := range []trust.Side{trust.Left, trust.Right, trust.Top, trust.Bottom} {
		if sideTaken(ps, s, name) == "" {
			out = append(out, string(s))
		}
	}
	return out
}

// sideTaken nennt den Rechner, der schon auf side steht (außer name selbst).
func sideTaken(ps []trust.Peer, side trust.Side, name string) string {
	for _, p := range ps {
		if p.Side == side && p.Name != name {
			return p.Name
		}
	}
	return ""
}

// waitingSide ist die Seite, an die die wartende Seite den Beitretenden stellt: gegenüber der Seite, die er für sich
// gewählt hat; nennt er keine (ältere Version), die erste freie ab links.
func waitingSide(e *env, h pairing.Hello) trust.Side {
	if s, err := trust.ParseSide(h.Side); err == nil {
		return s.Opposite()
	}
	return freeSide(e.store.List(), trust.Left)
}

// storePeer trägt den Nachbarn in die Vertrauensliste ein (bei replace ersetzt es einen gleichnamigen, früher
// gekoppelten).
func storePeer(e *env, p trust.Peer, replace bool) error {
	if replace {
		if q, ok := e.store.Get(p.Name); ok && q.Fingerprint != p.Fingerprint {
			if p.Edge == "" {
				p.Edge = q.Edge // neu installiert, derselbe Übergang: sein eigener Modus bleibt
			}
			if err := e.store.Remove(p.Name); err != nil {
				return err
			}
		}
	}
	if err := e.store.Add(p); err != nil {
		if errors.Is(err, trust.ErrNameTaken) {
			return fmt.Errorf("%v – auf einem der beiden Rechner `name` in %s ändern (oder den alten mit `seamwalk entkoppeln %s` vergessen) und neu koppeln", err, "config.json", p.Name)
		}
		var taken *trust.SideTakenError
		if errors.As(err, &taken) { // in der Zwischenzeit hat ein anderer die Seite bekommen (zweite Kopplung, anordnen)
			return fmt.Errorf("nicht gespeichert: %v – auf %s mit `seamwalk entkoppeln %s` aufräumen und mit einer freien --seite neu koppeln", err, p.Name, e.cfg.Name)
		}
		return err
	}
	return nil
}

func finishPairing(e *env, p trust.Peer, replace bool) error {
	if err := storePeer(e, p, replace); err != nil {
		return err
	}
	fmt.Println()
	ui.OK(os.Stdout, "gekoppelt mit %s %s", ui.Bold(p.Name), ui.Dim("("+p.Fingerprint[:11]+"…)"))
	// Läuft der Dienst, übernimmt er den Nachbarn und setzt die Kanten.
	sock, _ := config.ControlSocket()
	if _, err := ctl.Call(sock, ctl.Request{Cmd: "neuladen"}, 5*time.Second); err == nil {
		ui.OK(os.Stdout, "Dienst hat %s übernommen", p.Name)
	} else if !errors.Is(err, ctl.ErrNotRunning) {
		ui.Warn(os.Stdout, "Dienst hat %s nicht übernommen (%v) – er holt es beim nächsten Neuladen nach", p.Name, shortErr(err))
	} else {
		ui.Info(os.Stdout, "Dienst starten: systemctl --user enable --now seamwalk")
	}
	fmt.Println()
	fmt.Print(ui.Map(e.cfg.Name, false, mapNeighbours(e.store.List(), nil)))
	fmt.Println()
	fmt.Println(ui.Dim("  Anordnung ändern: seamwalk anordnen " + p.Name + " links|rechts|oben|unten"))
	return nil
}

func mapNeighbours(ps []trust.Peer, online map[string]bool) []ui.Neighbour {
	var ns []ui.Neighbour
	for _, p := range ps {
		on := true
		if online != nil {
			on = online[p.Name]
		}
		ns = append(ns, ui.Neighbour{Name: p.Name, Side: string(p.Side), There: string(p.SideThere), Online: on})
	}
	return ns
}

// resolveTarget macht aus NAME, ADRESSE oder ADRESSE:PORT die Kopplungs-Adresse; unbekannte Namen werden im
// Netz gesucht.
func resolveTarget(ctx context.Context, cfg config.Config, target string) (string, error) {
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		host, port = target, strconv.Itoa(config.DefaultPairPort)
	}
	if net.ParseIP(host) != nil {
		return net.JoinHostPort(host, port), nil
	}
	if _, err := net.DefaultResolver.LookupHost(ctx, host); err == nil {
		return net.JoinHostPort(host, port), nil
	}
	found, ferr := discovery.Browse(ctx, cfg.Net)
	for _, f := range found {
		if f.Name == host {
			p := port
			if f.PairPort != 0 {
				p = strconv.Itoa(f.PairPort)
			}
			return net.JoinHostPort(f.Addr, p), nil
		}
	}
	if ferr != nil {
		return "", fmt.Errorf("%q nicht gefunden (%v) – die IP-Adresse angeben, die der andere Rechner zeigt", host, ferr)
	}
	return "", fmt.Errorf("%q nicht gefunden – die IP-Adresse angeben, die der andere Rechner zeigt", host)
}

// tailscaleIP fragt Tailscale nach der eigenen Tailnet-Adresse (in Tests ersetzt).
var tailscaleIP = func() ([]byte, error) { return exec.Command("tailscale", "ip", "-4").Output() }

// listenHost: im Tailscale-Modus nur auf der Tailnet-Adresse lauschen, sonst auf allen Schnittstellen (""). Liefert
// Tailscale keine Adresse, ist das ein Fehler: Auf alle Schnittstellen auszuweichen, öffnete den Port im Heimnetz,
// obwohl die Einstellung ihn nur im Tailnet will.
func listenHost(cfg config.Config) (string, error) {
	if cfg.Net != config.NetTailscale {
		return "", nil
	}
	out, err := tailscaleIP()
	ip := net.ParseIP(strings.TrimSpace(strings.Split(string(out), "\n")[0]))
	if err != nil || ip == nil || ip.To4() == nil {
		why := "keine IPv4-Adresse"
		if err != nil {
			why = err.Error()
		}
		return "", fmt.Errorf("Tailscale-Modus, aber `tailscale ip -4` liefert keine Adresse (%s) – Tailscale starten oder in den Einstellungen das Netz auf lan stellen", why)
	}
	return ip.String(), nil
}

// localAddrs liefert die IPv4-Adressen, unter denen andere diesen Rechner erreichen.
func localAddrs(cfg config.Config) []string {
	if cfg.Net == config.NetTailscale {
		if h, err := listenHost(cfg); err == nil {
			return []string{h}
		}
		return nil
	}
	ifs, _ := net.Interfaces()
	var out []string
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || strings.HasPrefix(i.Name, "docker") || strings.HasPrefix(i.Name, "br-") || strings.HasPrefix(i.Name, "veth") {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
				out = append(out, ipn.IP.String())
			}
		}
	}
	return out
}

func hostOnly(addr string) string {
	h, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return h
}

func isTTY() bool {
	st, err := os.Stdin.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// joinErr übersetzt Fehler beim Beitreten in einen nächsten Schritt.
func joinErr(ctx context.Context, err error, target, addr string) error {
	if ctx.Err() != nil {
		fmt.Println(ui.Dim("  abgebrochen"))
		return nil
	}
	if errors.Is(err, pairing.ErrWrongCode) {
		return errors.New("falscher Code – noch einmal versuchen; nach drei Fehlversuchen braucht es einen neuen Code")
	}
	var rj *pairing.Rejected
	if errors.As(err, &rj) {
		return fmt.Errorf("nicht gekoppelt, auf keinem der beiden Rechner gespeichert: %s", rj.Reason)
	}
	var ne net.Error
	if errors.As(err, &ne) || strings.Contains(err.Error(), "nicht erreichbar") {
		return fmt.Errorf("%s antwortet nicht – läuft dort gerade `seamwalk koppeln`? Sonst Firewall: Port %s/tcp freigeben (seamwalk einrichten)", target, portOf(addr))
	}
	return err
}

// attemptErr kürzt Netzfehler eines Fehlversuchs auf einen deutschen Satz.
func attemptErr(err error) string {
	var ne net.Error
	switch {
	case errors.Is(err, pairing.ErrWrongCode):
		return "falscher Code"
	case errors.As(err, &ne) && ne.Timeout():
		return "Verbindung abgebrochen (keine Antwort)"
	case errors.As(err, &ne), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return "Verbindung abgebrochen"
	}
	return err.Error()
}

func portOf(addr string) string {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return strconv.Itoa(config.DefaultPairPort)
	}
	return p
}

// normalizeCode entfernt Leerzeichen und Bindestriche und prüft, ob genau sechs Ziffern bleiben.
func normalizeCode(code string) (string, error) {
	code = strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, code)
	if strings.Trim(code, "0123456789") != "" {
		return "", fmt.Errorf("der Code besteht nur aus Ziffern (%d Stück), eingegeben war %q", pairing.CodeDigits, code)
	}
	if len(code) != pairing.CodeDigits {
		return "", fmt.Errorf("der Code hat %d Ziffern, eingegeben waren %d", pairing.CodeDigits, len(code))
	}
	return code, nil
}
