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
	fs := newFlags("pair", "[ADDRESS] [--side left|right|top|bottom] [--replace]")
	sideFlag := fs.String("side", "", "side of the other machine as seen from here (only with ADDRESS)")
	code := fs.String("code", "", "removed: type the code at the prompt or give it on standard input")
	replace := fs.Bool("replace", false, "replace a machine of the same name paired earlier (after a reinstall, say)")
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
			return errors.New("--side applies only when joining (with ADDRESS); the waiting machine takes over the choice of the other one")
		}
		return pairWait(ctx, e, self, *replace)
	}
	return pairJoin(ctx, e, self, pos[0], *sideFlag, *replace)
}

// errCodeFlag: the code does not belong on the command line. That is in /proc/<pid>/cmdline, and every account on
// this machine can read it and pair with the code first. The prompt reads from standard input, also without a
// terminal.
var errCodeFlag = errors.New("--code no longer exists: every account on this machine can read the command line. Type the code at the prompt or give it on standard input, for example: echo CODE | seamwalk pair ADDRESS")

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
			return fmt.Errorf("port %d is in use – is a `seamwalk pair` already running (or does the service use it)? Another port: `pair_port` in config.json", e.cfg.PairPort)
		}
		return fmt.Errorf("port %d blocked: %w", e.cfg.PairPort, err)
	}
	fmt.Println()
	fmt.Println("  " + ui.Bold("Pairing code for "+e.cfg.Name))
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
	fmt.Println("  On the other machine, enter:  " + ui.Accent("seamwalk pair "+target))
	if len(addrs) > 1 {
		fmt.Println(ui.Dim("  other addresses of this machine: " + strings.Join(addrs[1:], ", ")))
	}
	fmt.Println(ui.Dim(fmt.Sprintf("  valid until %s · at most %d failed attempts · cancel with Ctrl+C", sess.Expires().Format("15:04:05"), pairing.MaxFailures)))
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
				ui.Info(os.Stdout, "%s – the joining machine tries another side · the code stays valid", short)
				return
			}
			ui.Fail(os.Stdout, "not paired: %s · the code stays valid", msg)
			return
		}
		ui.Fail(os.Stdout, "attempt from %s: %s (%d/%d)", hostOnly(remote), attemptErr(err), sess.Failures(), pairing.MaxFailures)
	})
	if err != nil {
		if errors.Is(err, context.Canceled) {
			fmt.Println(ui.Dim("  canceled"))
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
	fmt.Println(ui.Dim("  connecting to " + addr + " …"))
	if err := pairing.Probe(ctx, addr); err != nil {
		return joinErr(ctx, err, target, addr)
	}
	in := bufio.NewReader(os.Stdin)
	side := freeSide(e.store.List(), "")
	chosen := false // did the person choose the side? Then it is not changed quietly
	if sideFlag != "" {
		chosen = true
		if side, err = trust.ParseSide(sideFlag); err != nil {
			return err
		}
	} else if isTTY() {
		fmt.Printf("  Where is the other machine (%s) from here? %s ", target, ui.Dim("[left/right/top/bottom] ("+string(side)+")"))
		line, _ := in.ReadString('\n')
		if line = strings.TrimSpace(line); line != "" {
			chosen = true
			if side, err = trust.ParseSide(line); err != nil {
				return err
			}
		}
	}
	fmt.Printf("  Code from %s: ", target)
	code, _ := in.ReadString('\n')
	if !isTTY() {
		fmt.Println() // without a terminal there is no echo of the input
	}
	if code, err = normalizeCode(code); err != nil {
		return err
	}
	res, side, err := joinWithSides(ctx, e, self, addr, code, side, chosen, replace, func(next, was trust.Side) {
		fmt.Println(ui.Dim(fmt.Sprintf("  that edge is already taken over there – taking %s from here instead of %s", next, was)))
	})
	if err != nil {
		return joinErr(ctx, err, target, addr)
	}
	return finishPairing(e, node.PeerFromPairing(res.Peer, res.RemoteAddr, side), replace)
}

// joinWithSides joins the waiting machine. If the proposed side is taken on the waiting side (a third machine at a
// hub), it tries the other sides; a refusal costs neither the code nor an attempt. A side the person chose (chosen)
// stays as it is. onNext reports every change.
func joinWithSides(ctx context.Context, e *env, self pairing.Hello, addr, code string, side trust.Side, chosen, replace bool, onNext func(next, was trust.Side)) (*pairing.Result, trust.Side, error) {
	base := pairCheck(e, replace)
	joinCheck := func(h pairing.Hello) error {
		if err := base(h); err != nil {
			return err
		}
		if other := sideTaken(e.store.List(), side, h.Name); other != "" {
			hint := "all four sides are taken – unpair a machine first (`seamwalk unpair NAME`)"
			if fs := freeSides(e.store.List(), h.Name); len(fs) > 0 {
				hint = "pair with --side " + strings.Join(fs, " or --side ")
			}
			return fmt.Errorf("on %s, %s is already %s %s – "+sideClashMark+"; %s", e.cfg.Name, other, relation(side), e.cfg.Name, hint)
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

// sideClashMark is in every message about a taken side; the joining machine recognizes by it that it can try another
// side. It travels between machines in refusal reasons, so both sides must use the same text (0.7 and newer).
const sideClashMark = "only one machine fits at each edge"

// pairCheck checks the hello of the other side before either side stores anything.
func pairCheck(e *env, replace bool) func(pairing.Hello) error {
	return func(h pairing.Hello) error {
		if !trust.ValidName(h.Name) {
			return fmt.Errorf("invalid machine name %q", h.Name)
		}
		if h.Name == e.cfg.Name {
			return fmt.Errorf("both machines are named %q – change `name` in config.json on one of them", h.Name)
		}
		if q, ok := e.store.Get(h.Name); ok && q.Fingerprint != h.Fingerprint && !replace {
			how := "use `seamwalk pair --replace`"
			if e.gui {
				how = "show a new code with \"Replace\" in the interface"
			}
			return fmt.Errorf("on %s another machine named %q is already paired; newly installed? Then on %s, %s", e.cfg.Name, h.Name, e.cfg.Name, how)
		}
		// Waiting side: h.Side says where we are as seen from the joining machine; so it is on the opposite side.
		if hs, err := trust.ParseSide(h.Side); err == nil {
			if other := sideTaken(e.store.List(), hs.Opposite(), h.Name); other != "" {
				var free []string
				for _, s := range freeSides(e.store.List(), h.Name) {
					fs, _ := trust.ParseSide(s)
					free = append(free, "--side "+string(fs.Opposite()))
				}
				hint := "all four sides of " + e.cfg.Name + " are taken – unpair a machine there first"
				if len(free) > 0 {
					hint = "give " + strings.Join(free, " or ") + " when joining (so " + h.Name + " is on a free side of " + e.cfg.Name + ")"
				}
				return fmt.Errorf("on %s, %s is already %s %s – "+sideClashMark+"; %s", e.cfg.Name, other, relation(hs.Opposite()), e.cfg.Name, hint)
			}
		}
		return nil
	}
}

// freeSide returns want when that side is free, otherwise the first free one (right, left, top, bottom). If all are
// taken, it stays at want, or right.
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

// freeSides names every side on which there is no neighbor other than name.
func freeSides(ps []trust.Peer, name string) []string {
	var out []string
	for _, s := range []trust.Side{trust.Left, trust.Right, trust.Top, trust.Bottom} {
		if sideTaken(ps, s, name) == "" {
			out = append(out, string(s))
		}
	}
	return out
}

// sideTaken names the machine that is already on side (other than name itself).
func sideTaken(ps []trust.Peer, side trust.Side, name string) string {
	for _, p := range ps {
		if p.Side == side && p.Name != name {
			return p.Name
		}
	}
	return ""
}

// waitingSide is the side the waiting machine puts the joining one on: opposite the side the joining one chose for
// itself; if it names none (older version), the first free one from left.
func waitingSide(e *env, h pairing.Hello) trust.Side {
	if s, err := trust.ParseSide(h.Side); err == nil {
		return s.Opposite()
	}
	return freeSide(e.store.List(), trust.Left)
}

// storePeer enters the neighbor in the trust list (with replace it replaces one of the same name paired earlier).
func storePeer(e *env, p trust.Peer, replace bool) error {
	if replace {
		if q, ok := e.store.Get(p.Name); ok && q.Fingerprint != p.Fingerprint {
			if p.Edge == "" {
				p.Edge = q.Edge // newly installed, the same transition: its own mode stays
			}
			if err := e.store.Remove(p.Name); err != nil {
				return err
			}
		}
	}
	if err := e.store.Add(p); err != nil {
		if errors.Is(err, trust.ErrNameTaken) {
			return fmt.Errorf("%v – change `name` in %s on one of the two machines (or forget the old one with `seamwalk unpair %s`) and pair again", err, "config.json", p.Name)
		}
		var taken *trust.SideTakenError
		if errors.As(err, &taken) { // in the meantime another machine got the side (a second pairing, arrange)
			return fmt.Errorf("not stored: %v – clean up on %s with `seamwalk unpair %s` and pair again with a free --side", err, p.Name, e.cfg.Name)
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
	ui.OK(os.Stdout, "paired with %s %s", ui.Bold(p.Name), ui.Dim("("+p.Fingerprint[:11]+"…)"))
	// If the service runs, it takes over the neighbor and sets the edges.
	sock, _ := config.ControlSocket()
	if _, err := ctl.Call(sock, ctl.Request{Cmd: "reload"}, 5*time.Second); err == nil {
		ui.OK(os.Stdout, "the service took over %s", p.Name)
	} else if !errors.Is(err, ctl.ErrNotRunning) {
		ui.Warn(os.Stdout, "the service did not take over %s (%v) – it catches up at the next reload", p.Name, shortErr(err))
	} else {
		ui.Info(os.Stdout, "start the service: systemctl --user enable --now seamwalk")
	}
	fmt.Println()
	fmt.Print(ui.Map(e.cfg.Name, false, mapNeighbors(e.store.List(), nil)))
	fmt.Println()
	fmt.Println(ui.Dim("  change the layout: seamwalk arrange " + p.Name + " left|right|top|bottom"))
	return nil
}

func mapNeighbors(ps []trust.Peer, online map[string]bool) []ui.Neighbor {
	var ns []ui.Neighbor
	for _, p := range ps {
		on := true
		if online != nil {
			on = online[p.Name]
		}
		ns = append(ns, ui.Neighbor{Name: p.Name, Side: string(p.Side), There: string(p.SideThere), Online: on})
	}
	return ns
}

// resolveTarget turns NAME, ADDRESS or ADDRESS:PORT into the pairing address; unknown names are looked for on the
// network.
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
		return "", fmt.Errorf("%q not found (%v) – give the IP address the other machine shows", host, ferr)
	}
	return "", fmt.Errorf("%q not found – give the IP address the other machine shows", host)
}

// tailscaleIP asks Tailscale for the own tailnet address (replaced in tests).
var tailscaleIP = func() ([]byte, error) { return exec.Command("tailscale", "ip", "-4").Output() }

// listenHost: in Tailscale mode listen only on the tailnet address, otherwise on all interfaces (""). If Tailscale
// returns no address, that is an error: falling back to all interfaces would open the port on the home network,
// although the setting wants it only on the tailnet.
func listenHost(cfg config.Config) (string, error) {
	if cfg.Net != config.NetTailscale {
		return "", nil
	}
	out, err := tailscaleIP()
	ip := net.ParseIP(strings.TrimSpace(strings.Split(string(out), "\n")[0]))
	if err != nil || ip == nil || ip.To4() == nil {
		why := "no IPv4 address"
		if err != nil {
			why = err.Error()
		}
		return "", fmt.Errorf("Tailscale mode, but `tailscale ip -4` returns no address (%s) – start Tailscale or set the network to lan in the settings", why)
	}
	return ip.String(), nil
}

// localAddrs returns the IPv4 addresses at which others reach this machine.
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

// joinErr turns errors while joining into a next step.
func joinErr(ctx context.Context, err error, target, addr string) error {
	if ctx.Err() != nil {
		fmt.Println(ui.Dim("  canceled"))
		return nil
	}
	if errors.Is(err, pairing.ErrWrongCode) {
		return errors.New("wrong code – try again; after three failed attempts it takes a new code")
	}
	var rj *pairing.Rejected
	if errors.As(err, &rj) {
		return fmt.Errorf("not paired, stored on neither machine: %s", rj.Reason)
	}
	var ne net.Error
	if errors.As(err, &ne) || strings.Contains(err.Error(), "cannot reach") {
		return fmt.Errorf("%s does not answer – is `seamwalk pair` running there right now? Otherwise the firewall: open port %s/tcp (seamwalk setup)", target, portOf(addr))
	}
	return err
}

// attemptErr shortens the network error of a failed attempt to a plain sentence.
func attemptErr(err error) string {
	var ne net.Error
	switch {
	case errors.Is(err, pairing.ErrWrongCode):
		return "wrong code"
	case errors.As(err, &ne) && ne.Timeout():
		return "connection dropped (no answer)"
	case errors.As(err, &ne), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return "connection dropped"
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

// normalizeCode removes spaces and dashes and checks that exactly six digits remain.
func normalizeCode(code string) (string, error) {
	code = strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, code)
	if strings.Trim(code, "0123456789") != "" {
		return "", fmt.Errorf("the code is digits only (%d of them), the input was %q", pairing.CodeDigits, code)
	}
	if len(code) != pairing.CodeDigits {
		return "", fmt.Errorf("the code has %d digits, the input had %d", pairing.CodeDigits, len(code))
	}
	return code, nil
}
