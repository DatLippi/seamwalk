package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/ctl"
	"github.com/datlippi/seamwalk/internal/dictation"
	"github.com/datlippi/seamwalk/internal/discovery"
	"github.com/datlippi/seamwalk/internal/node"
	"github.com/datlippi/seamwalk/internal/trust"
	"github.com/datlippi/seamwalk/internal/ui"
)

func cmdNeighbors(ctx context.Context, args []string) error {
	if _, err := parse(newFlags("neighbors", ""), args); err != nil {
		return err
	}
	e, err := load()
	if err != nil {
		return err
	}
	peers := e.store.List()
	if len(peers) == 0 {
		fmt.Println("  No machine paired yet. " + ui.Accent("seamwalk pair"))
		return nil
	}
	// Ping directly: that needs no service.
	cl := channel.NewClient(e.id, e.store)
	nameW := 16 // column as wide as the longest name, so long names do not shift the columns
	for _, p := range peers {
		if w := len([]rune(p.Name)) + 8; w > nameW {
			nameW = w
		}
	}
	for _, p := range peers {
		start := time.Now()
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		hdr, _, err := cl.Call(cctx, p, "ping", nil, nil, 0, 1<<10)
		cancel()
		seat := ""
		if p.Seat {
			seat = ui.Dim(" (seat)")
		}
		where := fmt.Sprintf("%-7s %s:%d", p.Side, p.Addr, p.Port)
		if p.Away {
			where = fmt.Sprintf("%-7s %s:%d", "away", p.Addr, p.Port) + ui.Dim(" (transition closed)")
		} else if p.Diagonal() {
			where += ui.Dim(" (across a corner, there " + string(p.There()) + ")")
		}
		if err != nil {
			ui.Fail(os.Stdout, "%s %s  %s", pad(p.Name+seat, nameW), where, ui.Dim(shortErr(err)))
		} else {
			ui.OK(os.Stdout, "%s %s  %s", pad(p.Name+seat, nameW), where, ui.Dim(fmt.Sprintf("%.1f ms", float64(time.Since(start).Microseconds())/1000)))
			if msg := node.SideMismatch(e.cfg.Name, p, peers, hdr.Meta["side_of_you"], hdr.Meta["side_at_you"]); msg != "" {
				ui.Warn(os.Stdout, "%s", msg)
			}
		}
	}
	return nil
}

func shortErr(err error) string { return node.Reason(err) }

func cmdArrange(ctx context.Context, args []string) error {
	fs := newFlags("arrange", "[NAME left|right|top|bottom [--there SIDE]]")
	thereFlag := fs.String("there", "", "across a corner: the edge of the other machine this machine is at (otherwise the opposite one)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	e, err := load()
	if err != nil {
		return err
	}
	if len(pos) == 0 && *thereFlag != "" {
		return errors.New("--there needs NAME and SIDE: seamwalk arrange NAME SIDE --there SIDE")
	}
	if len(pos) == 0 {
		var st node.Status
		online := map[string]bool{}
		active := ""
		if callDaemon(ctl.Request{Cmd: "status"}, 2*time.Second, &st) == nil {
			for _, n := range st.Neighbors {
				online[n.Name] = n.Online
			}
			active = st.Active
		} else {
			online = nil
		}
		ns := mapNeighbors(e.store.List(), online)
		for i := range ns {
			ns[i].Active = ns[i].Name == active
		}
		fmt.Println()
		fmt.Print(ui.Map(e.cfg.Name, active == e.cfg.Name, ns))
		fmt.Println()
		return nil
	}
	if len(pos) != 2 {
		return errors.New("usage: seamwalk arrange NAME left|right|top|bottom [--there SIDE]")
	}
	side, err := trust.ParseSide(pos[1])
	if err != nil {
		return err
	}
	there := side.Opposite()
	if *thereFlag != "" {
		if there, err = trust.ParseSide(*thereFlag); err != nil {
			return err
		}
	}
	note, err := arrangePeer(e, pos[0], side, there)
	if err != nil {
		return err
	}
	e.store.Reload()
	fmt.Println()
	fmt.Print(ui.Map(e.cfg.Name, false, mapNeighbors(e.store.List(), nil)))
	fmt.Println()
	if note != "" {
		ui.Warn(os.Stdout, "%s", note)
		return nil
	}
	ui.OK(os.Stdout, "%s is %s this machine – %s now has %s %s it", pos[0], relation(side), pos[0], e.cfg.Name, relation(there))
	return nil
}

// relation names where a machine is as seen from another: "left of", "right of", "above", "below".
func relation(side trust.Side) string {
	switch side {
	case trust.Top:
		return "above"
	case trust.Bottom:
		return "below"
	}
	return string(side) + " of"
}

// arrangePeer puts the neighbor name on side. An error means: nothing changed. note is a hint when the layout is only
// stored here (the service is not running) or the neighbor did not take it over.
//
// there is the edge of the other machine this machine is at; empty or the opposite side means facing, otherwise across a
// corner.
func arrangePeer(e *env, name string, side, there trust.Side) (note string, err error) {
	if there == "" {
		there = side.Opposite()
	}
	if _, ok := e.store.Get(name); !ok {
		if len(e.store.List()) == 0 {
			return "", errors.New("no machine paired yet – first `seamwalk pair`")
		}
		return "", fmt.Errorf("%q is not paired (paired: %s)", name, joinNames(e.store.List()))
	}
	if other := sideTaken(e.store.List(), side, name); other != "" {
		free := "all four sides are taken – unpair a machine first (`seamwalk unpair NAME`)"
		if fs := freeSides(e.store.List(), name); len(fs) > 0 {
			free = "free: " + strings.Join(fs, ", ")
		}
		return "", fmt.Errorf("%s is already %s this machine – %s (%s); nothing changed", other, relation(side), sideClashMark, free)
	}
	if daemonRunning() {
		args := []string{name, string(side)}
		if t := trust.ThereFor(side, there); t != "" {
			args = append(args, string(t))
		}
		if err := callDaemon(ctl.Request{Cmd: "arrange", Args: args}, 10*time.Second, nil); err != nil {
			if strings.Contains(err.Error(), "nothing changed") { // refused: nothing is recorded
				return "", err
			}
			return err.Error(), nil // recorded, the neighbor follows
		}
		return "", nil
	}
	if trust.ThereFor(side, there) != "" {
		return "", errors.New("across a corner works only with the service running: it asks the neighbor whether it knows corners – start `seamwalk daemon` first; nothing changed")
	}
	if err := e.store.SetSide(name, side, "", time.Now().UnixMilli()); err != nil {
		return "", err
	}
	return "Stored here. The service is not running; once it runs, " + name + " takes over the layout at the next ping.", nil
}

func cmdUnpair(ctx context.Context, args []string) error {
	pos, err := parse(newFlags("unpair", "NAME"), args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: seamwalk unpair NAME")
	}
	e, err := load()
	if err != nil {
		return err
	}
	p, ok := e.store.Get(pos[0])
	if !ok {
		return fmt.Errorf("%q is not paired", pos[0])
	}
	told, err := unpairPeer(ctx, e, p)
	var stale *staleService
	if err != nil && !errors.As(err, &stale) {
		return err
	}
	if told {
		ui.OK(os.Stdout, "%s was told and forgets us too", p.Name)
	} else {
		ui.Warn(os.Stdout, "%s could not be reached – there, still run: seamwalk unpair %s", p.Name, e.cfg.Name)
	}
	if stale != nil {
		return stale
	}
	ui.OK(os.Stdout, "%s forgotten – seamwalk no longer lets it in", p.Name)
	return nil
}

// staleService means: the neighbor is removed from peers.json, but whether the running service has the new list yet
// is not certain. The service rereads it itself at the next tick (node.PingEvery) at the latest.
type staleService struct {
	peer string
	why  error
}

func (e *staleService) Error() string {
	return fmt.Sprintf("%s is forgotten here, but the service did not take over the new list (%v); it rereads it itself within %v – at once: systemctl --user restart seamwalk",
		e.peer, e.why, node.PingEvery)
}

// reloadDaemon tells a running service to reread the trust list. If none runs, there is nothing to do; if it cannot be
// checked whether one runs, or it does not answer, that is an error.
func reloadDaemon() error {
	if _, err := config.ControlSocket(); err != nil {
		return fmt.Errorf("cannot check whether the service is running: %w", err)
	}
	if !daemonRunning() {
		return nil
	}
	return callDaemon(ctl.Request{Cmd: "reload"}, 5*time.Second, nil)
}

// unpairPeer forgets the neighbor p and tells it, so it forgets us too (otherwise it stays half paired); told says
// whether it was told. If the service runs, it takes over the new list; if that did not get through, err is a
// *staleService (the neighbor is forgotten anyway).
func unpairPeer(ctx context.Context, e *env, p trust.Peer) (told bool, err error) {
	fctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	_, _, ferr := channel.NewClient(e.id, e.store).Call(fctx, p, "farewell", nil, nil, 0, 1<<10)
	cancel()
	if err := e.store.Remove(p.Name); err != nil {
		return false, err
	}
	if err := reloadDaemon(); err != nil {
		return ferr == nil, &staleService{peer: p.Name, why: err}
	}
	return ferr == nil, nil
}

func cmdFind(ctx context.Context, args []string) error {
	if _, err := parse(newFlags("find", ""), args); err != nil {
		return err
	}
	e, err := load()
	if err != nil {
		return err
	}
	found, err := discovery.Browse(ctx, e.cfg.Net)
	if err != nil {
		return err
	}
	shown := 0
	for _, f := range discovery.BestPerName(found) {
		if f.Name == e.cfg.Name {
			continue
		}
		shown++
		note := ui.Dim("seamwalk pair " + f.Addr)
		if _, ok := e.store.Get(f.Name); ok {
			note = ui.Good("paired")
		}
		if !f.Online {
			note += ui.Dim(" · offline")
		}
		fmt.Printf("  %-18s %-16s %s\n", f.Name, f.Addr, note)
	}
	if shown == 0 {
		fmt.Println("  No other seamwalk machine found. The service must run on the other machine; otherwise give its address.")
	}
	return nil
}

func cmdSend(ctx context.Context, args []string) error {
	fs := newFlags("send", "FILE... [--to NAME]")
	to := fs.String("to", "", "target machine (otherwise: where the mouse is or last was)")
	files, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return errors.New("which file? seamwalk send FILE... [--to NAME]")
	}
	for i, f := range files {
		abs, err := filepath.Abs(f)
		if err != nil {
			return err
		}
		st, err := os.Stat(abs)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return fmt.Errorf("%s: file not found", f)
		case errors.Is(err, os.ErrPermission):
			return fmt.Errorf("%s: no permission to read", f)
		case err != nil:
			return fmt.Errorf("%s: %w", f, err)
		case st.IsDir():
			return fmt.Errorf("%s is a folder – pack folders first, for example tar czf folder.tgz %s", f, f)
		case !st.Mode().IsRegular():
			return fmt.Errorf("%s is not a regular file (pipe, device or socket) – only files can be sent", f)
		}
		if fh, err := os.Open(abs); err != nil {
			if errors.Is(err, os.ErrPermission) {
				return fmt.Errorf("%s: no permission to read", f)
			}
			return fmt.Errorf("%s: %w", f, err)
		} else {
			fh.Close()
		}
		files[i] = abs
	}
	if e, err := load(); err == nil && len(e.store.List()) == 0 {
		return errors.New("no machine paired yet – first `seamwalk pair`")
	}
	show := func(r node.SendResult) {
		mb := float64(r.Bytes) / (1 << 20)
		secs := r.Took.Seconds()
		speed := ""
		if secs > 0.05 {
			speed = fmt.Sprintf(", %.0f MB/s", mb/secs)
		}
		ui.OK(os.Stdout, "%s %s", sentWhere(r), ui.Dim(fmt.Sprintf("(%s in %d ms%s)", humanSize(r.Bytes), r.Took.Milliseconds(), speed)))
	}
	// Each file on its own: what arrived is reported at once, and an error does not stop the others.
	var send func(f string) (node.SendResult, error)
	if daemonRunning() {
		send = func(f string) (node.SendResult, error) {
			var res []node.SendResult
			if err := callDaemon(ctl.Request{Cmd: "send", Args: []string{f}, To: *to}, 0, &res); err != nil {
				return node.SendResult{}, err
			}
			if len(res) == 0 {
				return node.SendResult{}, errors.New("no answer from the service")
			}
			return res[0], nil
		}
	} else {
		e, err := load()
		if err != nil {
			return err
		}
		n, err := node.New(node.Options{Cfg: e.cfg, ID: e.id, Store: e.store})
		if err != nil {
			return err
		}
		send = func(f string) (node.SendResult, error) { return n.SendFile(ctx, f, *to) }
	}
	var failed []string
	lastWhy := ""
	for _, f := range files {
		r, err := send(f)
		if err != nil {
			if err.Error() == lastWhy {
				ui.Fail(os.Stdout, "%s: same reason", f) // the same reason as just now, not again
			} else {
				ui.Fail(os.Stdout, "%s: %v", f, err)
			}
			lastWhy = err.Error()
			failed = append(failed, f)
			continue
		}
		show(r)
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d of %s not sent", len(failed), plural(len(files), "file", "files"))
	}
	return nil
}

func cmdDictation(ctx context.Context, args []string) error {
	pos, err := parse(newFlags("dictation", "toggle"), args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || pos[0] != "toggle" {
		return errors.New("usage: seamwalk dictation toggle (once: recording on, again: off and paste)")
	}
	if !daemonRunning() {
		return errNoDaemon
	}
	var r node.DictationResult
	if err := callDaemon(ctl.Request{Cmd: "dictation"}, 2*dictation.Timeout+time.Minute, &r); err != nil {
		return err
	}
	switch r.Phase {
	case node.DictRecording:
		ui.OK(os.Stdout, "recording (mic: %s) – toggle again to stop", micWord(r.Mic))
	default:
		if r.Note != "" {
			ui.Warn(os.Stdout, "%s", r.Note)
		}
		if r.Text != "" {
			ui.OK(os.Stdout, "%s: %q %s", dictatedWord(r), r.Text, ui.Dim("(transcribed on "+r.Server+")"))
		}
	}
	return nil
}

// peerEdgeWord describes the own mode of a transition for people (without the key state).
func peerEdgeWord(kind string) string {
	switch kind {
	case config.EdgeLocked, config.EdgeSeamless:
		return kind
	}
	return "key only (" + kind + ")"
}

func cmdEdge(ctx context.Context, args []string) error {
	fs := newFlags("edge", "MODE|KEY [--neighbor NAME]\n  Mode: seamless, hold, toggle\n  Key: press, release, switch\n  With --neighbor the mode applies only to the transition to that machine: seamless, hold, toggle,\n  locked or default (like all again)")
	peer := fs.String("neighbor", "", "only the transition from here to this machine")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: seamwalk edge MODE|KEY [--neighbor NAME] – mode: seamless, hold, toggle · key: press, release, switch")
	}
	what := pos[0]
	if *peer != "" {
		return setPeerEdge(*peer, what)
	}
	switch what {
	case config.EdgeSeamless, config.EdgeHold, config.EdgeToggle:
		// The mode survives a restart.
		e, err := load()
		if err != nil {
			return err
		}
		e.cfg.Edge = what
		if err := config.Save(e.dir, e.cfg); err != nil {
			return err
		}
	case "press", "release", "switch":
	case config.EdgeLocked:
		return errors.New("locked exists only for one transition: seamwalk edge locked --neighbor NAME")
	default:
		return fmt.Errorf("unknown: %q – mode: seamless, hold, toggle · key: press, release, switch", what)
	}
	if !daemonRunning() {
		if what == "press" || what == "release" || what == "switch" {
			return errNoDaemon
		}
		ui.OK(os.Stdout, "edge mode %s saved; it applies at the next start of the service", what)
		return nil
	}
	if err := callDaemon(ctl.Request{Cmd: "edge", Args: []string{what}}, 5*time.Second, nil); err != nil {
		return err
	}
	if what != "press" && what != "release" {
		var st node.Status
		callDaemon(ctl.Request{Cmd: "status"}, 2*time.Second, &st)
		if e, err := load(); err == nil && st.Edge != "" && e.cfg.Edge != st.Edge {
			e.cfg.Edge = st.Edge // "switch" from seamless turns to toggle; that survives the restart
			config.Save(e.dir, e.cfg)
		}
		state := "open"
		if !st.EdgeOpen {
			state = "locked"
		}
		ui.OK(os.Stdout, "edge: %s (%s)", st.Edge, state)
	}
	return nil
}

// setPeerEdge gives the transition to name its own mode and says so.
func setPeerEdge(name, what string) error {
	if err := setPeerEdgeQuiet(name, what); err != nil {
		return err
	}
	if what == node.PeerEdgeDefault || what == "" {
		ui.OK(os.Stdout, "transition to %s: like all edges", name)
		return nil
	}
	ui.OK(os.Stdout, "transition to %s: %s", name, peerEdgeWord(what))
	return nil
}

// setPeerEdgeQuiet gives the transition to name its own mode: through the service, otherwise directly in peers.json.
func setPeerEdgeQuiet(name, what string) error {
	kind := what
	if kind == node.PeerEdgeDefault {
		kind = ""
	}
	if !config.ValidPeerEdge(kind) {
		return fmt.Errorf("unknown: %q – for one transition: seamless, hold, toggle, locked, %s", what, node.PeerEdgeDefault)
	}
	if daemonRunning() {
		if err := callDaemon(ctl.Request{Cmd: "edge", Args: []string{what, name}}, 5*time.Second, nil); err != nil {
			return err
		}
	} else {
		e, err := load()
		if err != nil {
			return err
		}
		if err := e.store.Update(name, func(p *trust.Peer) { p.Edge = kind }); err != nil {
			return err
		}
	}
	return nil
}

func cmdLock(ctx context.Context, args []string) error {
	if _, err := parse(newFlags("lock", ""), args); err != nil {
		return err
	}
	if !daemonRunning() {
		return errNoDaemon
	}
	var r map[string][]string
	if err := callDaemon(ctl.Request{Cmd: "lock"}, 10*time.Second, &r); err != nil {
		return err
	}
	if len(r["locked"]) > 0 {
		ui.OK(os.Stdout, "locked too: %s", strings.Join(r["locked"], ", "))
	}
	if len(r["failed"]) > 0 {
		ui.Warn(os.Stdout, "not locked (off, unreachable or switched off there): %s", strings.Join(r["failed"], ", "))
		return errQuiet
	}
	return nil
}

// maxRefuseMinutes is the longest refusal; for longer, only unpairing or `edge locked` on the neighbor helps.
const maxRefuseMinutes = 24 * 60

// cmdRefuse is the emergency brake on the receiving side: the visit of NAME ends at once, and the service accepts no
// new one until the time is up. The refusal lives only in the service and ends with its restart.
func cmdRefuse(ctx context.Context, args []string) error {
	fs := newFlags("refuse", "[NAME] [--minutes N]\n  Ends the visit of NAME (without NAME: of the neighbor controlling this machine right now)\n  and keeps it out for that long. --minutes 0 lifts the refusal.")
	minutes := fs.Int("minutes", 5, "refuse for this long (0 lifts it)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return errors.New("usage: seamwalk refuse [NAME] [--minutes N]")
	}
	if *minutes < 0 || *minutes > maxRefuseMinutes {
		return fmt.Errorf("--minutes %d: allowed are 0 to %d", *minutes, maxRefuseMinutes)
	}
	name := ""
	if len(pos) == 1 {
		name = pos[0]
	}
	if !daemonRunning() {
		return errNoDaemon
	}
	var r map[string]string
	if err := callDaemon(ctl.Request{Cmd: "refuse", Args: []string{name, strconv.Itoa(*minutes)}}, 5*time.Second, &r); err != nil {
		return err
	}
	if until, err := time.Parse(time.RFC3339, r["until"]); err == nil {
		ui.OK(os.Stdout, "%s refused until %s · lift it: seamwalk refuse %s --minutes 0", r["name"], until.Local().Format("15:04"), r["name"])
		return nil
	}
	ui.OK(os.Stdout, "%s may come in again", r["name"])
	return nil
}

// plural picks singular or plural: plural(1, "neighbor", "neighbors") = "1 neighbor".
func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// humanSize: bytes, KB or MB, whichever reads well.
func humanSize(n int64) string {
	switch {
	case n == 1:
		return "1 byte"
	case n < 1<<10:
		return fmt.Sprintf("%d bytes", n)
	case n < 1<<20/10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// pad fills s up to n visible characters (color codes do not count).
func pad(s string, n int) string {
	if w := len([]rune(ui.Plain(s))); w < n {
		return s + strings.Repeat(" ", n-w)
	}
	return s
}

// sentWhere names what went where. Both names go through ui.Clean: the own file name can carry control characters,
// the path over there is chosen by the other machine.
func sentWhere(r node.SendResult) string {
	return ui.Clean(filepath.Base(r.File)) + " → " + r.To + ":" + ui.Clean(r.Remote)
}
