// Oberfläche: Koppeln (Code zeigen, Code eingeben).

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

	"github.com/lippistudio/seamwalk/internal/config"
	"github.com/lippistudio/seamwalk/internal/gui"
	"github.com/lippistudio/seamwalk/internal/node"
	"github.com/lippistudio/seamwalk/internal/pairing"
	"github.com/lippistudio/seamwalk/internal/trust"
)

// ---- Koppeln ----

func (b *guiBackend) PairWaitStart(ctx context.Context, replace bool) (gui.PairView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pair != nil && b.pair.view().State == "wartet" {
		if b.pair.view().Replace == replace {
			return b.pair.view(), nil
		}
		b.pair.cancel() // „Ersetzen“ umgeschaltet: neuer Code mit der neuen Einstellung
		for i := 0; i < 20 && b.pair.view().State == "wartet"; i++ {
			time.Sleep(50 * time.Millisecond)
		}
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
			return gui.PairView{}, fmt.Errorf("Port %d ist belegt: Wartet schon ein Terminal-Fenster mit „seamwalk koppeln“? Dort abbrechen, dann noch einmal. Sonst in den Einstellungen einen anderen „Port zum Koppeln“ wählen", e.cfg.PairPort)
		}
		return gui.PairView{}, fmt.Errorf("Port %d gesperrt: %w", e.cfg.PairPort, err)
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
	run := &pairRun{v: gui.PairView{State: "wartet", Code: sess.Code(), Targets: targets, Expires: sess.Expires().Unix(), Replace: replace}}
	pctx, cancel := context.WithCancel(context.Background())
	run.cancel = cancel
	b.pair = run
	self := pairing.Hello{Name: e.cfg.Name, Fingerprint: e.id.Fingerprint, Port: e.cfg.Port, Seat: e.cfg.Seat}
	go func() {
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
					msg = short + " – der Beitretende probiert eine andere Seite"
				} else {
					msg = "nicht gekoppelt: " + msg
				}
			} else {
				msg = fmt.Sprintf("Versuch von %s: %s (%d/%d)", hostOnly(remote), msg, sess.Failures(), pairing.MaxFailures)
			}
			run.set(func(v *gui.PairView) { v.Attempts = append(v.Attempts, msg) })
		})
		if err != nil {
			run.set(func(v *gui.PairView) {
				switch {
				case errors.Is(err, context.Canceled):
					v.State = "abgebrochen"
				case errors.Is(err, pairing.ErrExpired):
					v.State = "abgelaufen" // normaler Ausgang, kein Fehler: die Seite bietet einen neuen Code an
				default:
					v.State, v.Err = "fehler", err.Error()
				}
			})
			return
		}
		side := trust.Left
		if s, err := trust.ParseSide(res.Peer.Side); err == nil {
			side = s.Opposite()
		}
		p := node.PeerFromPairing(res.Peer, res.RemoteAddr, side)
		if err := storePeer(e, p, replace); err != nil {
			run.set(func(v *gui.PairView) { v.State, v.Err = "fehler", err.Error() })
			return
		}
		callDaemon(ctlReq("neuladen"), 5*time.Second, nil)
		run.set(func(v *gui.PairView) { v.State, v.Peer = "gekoppelt", p.Name })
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
	if b.pair != nil && b.pair.view().State == "wartet" {
		b.pair.cancel()
		// Der Hörer meldet „abgebrochen“ selbst; kurz warten, damit die Antwort schon den Endzustand zeigt.
		for i := 0; i < 20 && b.pair.view().State == "wartet"; i++ {
			time.Sleep(50 * time.Millisecond)
		}
		return
	}
	b.pair = nil // ein beendeter Versuch (gekoppelt, abgelaufen, Fehler) ist vergessen; die Seite zeigt wieder den Start
}

func (b *guiBackend) PairJoin(ctx context.Context, r gui.JoinReq) (gui.Joined, error) {
	e, err := load()
	if err != nil {
		return gui.Joined{}, err
	}
	e.gui = true
	target := strings.TrimSpace(r.Target)
	if target == "" {
		return gui.Joined{}, errors.New("welcher Rechner? Adresse oder Name des wartenden Rechners eintragen")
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
	self := pairing.Hello{Name: e.cfg.Name, Fingerprint: e.id.Fingerprint, Port: e.cfg.Port, Seat: e.cfg.Seat}
	res, side, err := joinWithSides(ctx, e, self, addr, code, side, chosen, r.Replace, func(next, was trust.Side) {})
	if err != nil {
		return gui.Joined{}, guiJoinErr(ctx, err, target, addr)
	}
	p := node.PeerFromPairing(res.Peer, res.RemoteAddr, side)
	if err := storePeer(e, p, r.Replace); err != nil {
		return gui.Joined{}, err
	}
	callDaemon(ctlReq("neuladen"), 5*time.Second, nil)
	return gui.Joined{Peer: p.Name, Side: string(side)}, nil
}

// guiJoinErr ist joinErr in Worten der Oberfläche: Wer in der GUI beitritt, findet den Code auf dem anderen Rechner
// unter Koppeln → „Code zeigen“, nicht im Terminal.
func guiJoinErr(ctx context.Context, err error, target, addr string) error {
	var ne net.Error
	if ctx.Err() == nil && (errors.As(err, &ne) || strings.Contains(err.Error(), "nicht erreichbar")) {
		return fmt.Errorf("%s antwortet nicht. Dort unter Koppeln „Code anzeigen“ wählen und den Code hier eintragen. Antwortet er dann noch nicht, Port %s/tcp in der Firewall freigeben (seamwalk einrichten)", target, portOf(addr))
	}
	return joinErr(ctx, err, target, addr)
}
