// Interface: pairing (show code, enter code).

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/gui"
	"github.com/datlippi/seamwalk/internal/node"
	"github.com/datlippi/seamwalk/internal/pairing"
	"github.com/datlippi/seamwalk/internal/trust"
)

// ---- Pairing ----

// maxAttemptLines limits the list of attempts on the pairing card; older lines drop out.
const maxAttemptLines = 20

func (b *guiBackend) PairWaitStart(ctx context.Context, replace bool) (gui.PairView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pair != nil && b.pair.view().State == "waiting" {
		if b.pair.view().Replace == replace {
			return b.pair.view(), nil
		}
		b.pair.stop() // "Replace" toggled: a new code with the new setting
	}
	e, err := load()
	if err != nil {
		return gui.PairView{}, err
	}
	e.gui = true
	sess, err := pairing.NewSession(nil)
	if err != nil {
		return gui.PairView{}, err
	}
	host, err := listenHost(e.cfg)
	if err != nil {
		return gui.PairView{}, err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(e.cfg.PairPort)))
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return gui.PairView{}, fmt.Errorf("port %d is in use: is a terminal window with \"seamwalk pair\" already waiting? Cancel it there, then try again. Otherwise choose another \"Pairing port\" in the settings", e.cfg.PairPort)
		}
		return gui.PairView{}, fmt.Errorf("port %d blocked: %w", e.cfg.PairPort, err)
	}
	var targets []string
	for _, a := range localAddrs(e.cfg) {
		if e.cfg.PairPort != config.DefaultPairPort {
			a = net.JoinHostPort(a, strconv.Itoa(e.cfg.PairPort))
		}
		targets = append(targets, a)
	}
	if len(targets) == 0 {
		targets = []string{e.cfg.Name}
	}
	run := &pairRun{done: make(chan struct{}), v: gui.PairView{State: "waiting", Code: sess.Code(), Targets: targets, Expires: sess.Expires().Unix(), Replace: replace}}
	pctx, cancel := context.WithCancel(context.Background())
	run.cancel = cancel
	b.pair = run
	self := pairing.Hello{Name: e.cfg.Name, Fingerprint: e.id.Fingerprint, Port: e.cfg.Port, Seat: e.cfg.Seat, Cert: &e.id.Cert}
	go func() {
		defer close(run.done)
		defer cancel()
		res, err := pairing.ServeCheck(pctx, ln, sess, self, pairCheck(e, replace), func(remote string, err error) {
			msg := attemptErr(err)
			var rj *pairing.Rejected
			if errors.As(err, &rj) {
				msg = rj.Reason
				if rj.By != "" {
					msg = err.Error()
				}
				if strings.Contains(msg, sideClashMark) {
					short, _, _ := strings.Cut(msg, " – "+sideClashMark)
					msg = short + " – the joining machine tries another side"
				} else {
					msg = "not paired: " + msg
				}
			} else {
				msg = fmt.Sprintf("attempt from %s: %s (%d/%d)", hostOnly(remote), msg, sess.Failures(), pairing.MaxFailures)
			}
			run.set(func(v *gui.PairView) {
				v.Attempts = append(v.Attempts, msg)
				if len(v.Attempts) > maxAttemptLines {
					v.Attempts = v.Attempts[len(v.Attempts)-maxAttemptLines:] // show only the last ones
				}
			})
		})
		if err != nil {
			run.set(func(v *gui.PairView) {
				switch {
				case errors.Is(err, context.Canceled):
					v.State = "cancelled"
				case errors.Is(err, pairing.ErrExpired):
					v.State = "expired" // a normal end, not an error: the page offers a new code
				default:
					v.State, v.Err = "error", err.Error()
				}
			})
			return
		}
		p := node.PeerFromPairing(res.Peer, res.RemoteAddr, waitingSide(e, res.Peer))
		if err := storePeer(e, p, replace); err != nil {
			run.set(func(v *gui.PairView) { v.State, v.Err = "error", err.Error() })
			return
		}
		callDaemon(ctlReq("reload"), 5*time.Second, nil)
		run.set(func(v *gui.PairView) { v.State, v.Peer = "paired", p.Name })
	}()
	return run.view(), nil
}

func (b *guiBackend) PairWaitView() gui.PairView {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pair == nil || b.pair.stale(time.Now()) {
		b.pair = nil
		return gui.PairView{}
	}
	return b.pair.view()
}

func (b *guiBackend) PairWaitCancel() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pair != nil && b.pair.view().State == "waiting" {
		b.pair.stop()
		return
	}
	b.pair = nil // a finished attempt (paired, expired, error) is forgotten; the page shows the start again
}

func (b *guiBackend) PairJoin(ctx context.Context, r gui.JoinReq) (gui.Joined, error) {
	e, err := load()
	if err != nil {
		return gui.Joined{}, err
	}
	e.gui = true
	target := strings.TrimSpace(r.Target)
	if target == "" {
		return gui.Joined{}, errors.New("which machine? Enter the address or name of the waiting machine")
	}
	code, err := normalizeCode(r.Code)
	if err != nil {
		return gui.Joined{}, err
	}
	addr, err := resolveTarget(ctx, e.cfg, target)
	if err != nil {
		return gui.Joined{}, err
	}
	if err := pairing.Probe(ctx, addr); err != nil {
		return gui.Joined{}, guiJoinErr(ctx, err, target, addr)
	}
	side, chosen := freeSide(e.store.List(), ""), false
	if r.Side != "" {
		chosen = true
		if side, err = trust.ParseSide(r.Side); err != nil {
			return gui.Joined{}, err
		}
	}
	self := pairing.Hello{Name: e.cfg.Name, Fingerprint: e.id.Fingerprint, Port: e.cfg.Port, Seat: e.cfg.Seat, Cert: &e.id.Cert}
	res, side, err := joinWithSides(ctx, e, self, addr, code, side, chosen, r.Replace, func(next, was trust.Side) {})
	if err != nil {
		return gui.Joined{}, guiJoinErr(ctx, err, target, addr)
	}
	p := node.PeerFromPairing(res.Peer, res.RemoteAddr, side)
	if err := storePeer(e, p, r.Replace); err != nil {
		return gui.Joined{}, err
	}
	callDaemon(ctlReq("reload"), 5*time.Second, nil)
	return gui.Joined{Peer: p.Name, Side: string(side)}, nil
}

// guiJoinErr is joinErr in the words of the interface: whoever joins in the GUI finds the code on the other machine
// under Pair → "Show code", not in the terminal.
func guiJoinErr(ctx context.Context, err error, target, addr string) error {
	var ne net.Error
	if ctx.Err() == nil && (errors.As(err, &ne) || strings.Contains(err.Error(), "cannot reach")) {
		return fmt.Errorf("%s does not answer. Choose \"Show code\" under Pair there and enter the code here. If it still does not answer, open port %s/tcp in the firewall (seamwalk setup)", target, portOf(addr))
	}
	return joinErr(ctx, err, target, addr)
}
