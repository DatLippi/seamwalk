package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/ctl"
	"github.com/datlippi/seamwalk/internal/desktop"
	"github.com/datlippi/seamwalk/internal/dictation"
	"github.com/datlippi/seamwalk/internal/discovery"
	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/input/portal"
	"github.com/datlippi/seamwalk/internal/input/wayland"
	"github.com/datlippi/seamwalk/internal/mesh"
	"github.com/datlippi/seamwalk/internal/node"
	"github.com/datlippi/seamwalk/internal/trust"
)

func cmdDaemon(ctx context.Context, args []string) error {
	fs := newFlags("daemon", "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	e, err := load()
	if err != nil {
		return err
	}
	lg := log.New(os.Stderr, "", log.LstdFlags)
	desk, err := desktop.Detect(e.cfg.Desktop, desktop.OSEnv())
	if errors.Is(err, desktop.ErrNoSession) {
		return fmt.Errorf("%w – %s", err, desktop.NoSessionFix)
	}
	if err != nil {
		return err
	}
	if len(desk.Missing) > 0 {
		lg.Printf("desktop %s: missing %v", desk.Name, desk.Missing)
	}
	backend, backErr := dictation.New(dictation.Options{Kind: e.cfg.Dictation.Backend, Model: e.cfg.Dictation.Model, Lang: e.cfg.Dictation.Lang})
	if backErr != nil {
		lg.Printf("dictation not possible here: %v", backErr)
	}
	var in input.Backend
	if e.cfg.Desktop == "fake" { // self-tests: no real pointer
		in = input.NewFake()
	} else if usePortal(desk.Name) {
		pb := portal.Open(portal.Options{TokenFile: portalFile(e.dir), Log: lg.Printf})
		defer pb.Close()
		in = pb
	} else if wayland.Available() {
		wb, err := wayland.Open()
		if err != nil {
			lg.Printf("mouse sharing is not possible: %v", err)
		} else {
			defer wb.Close()
			in = wb
		}
	} else {
		lg.Printf("mouse sharing: no Wayland session – this machine takes part in clipboard, files and dictation, but can neither send the mouse nor receive it")
	}
	n, err := node.New(node.Options{
		Cfg: e.cfg, ID: e.id, Store: e.store, Desk: desk, Input: in, ReleaseKey: e.cfg.ReleaseKey, ReleaseEsc: e.cfg.ReleaseEsc,
		Backend: backend, BackendErr: backErr, Log: lg,
		Resolve: func(ctx context.Context) ([]discovery.Found, error) { return discovery.Browse(ctx, e.cfg.Net) },
	})
	if err != nil {
		return err
	}
	if sockPath, err := config.ControlSocket(); err == nil {
		if err := ctl.CheckPath(sockPath); err != nil {
			return err
		}
	}
	host, err := listenHost(e.cfg)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(e.cfg.Port)))
	if err != nil {
		return fmt.Errorf("port %d: %w", e.cfg.Port, err)
	}
	sock, err := config.ControlSocket()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errc := make(chan error, 2)
	go func() { errc <- ctl.Serve(ctx, sock, handler(n, e)) }()
	go func() { errc <- n.Run(ctx, ln) }()
	if e.cfg.Net == config.NetLAN && e.cfg.Announce {
		go func() {
			if err := discovery.Publish(ctx, e.cfg.Name, e.cfg.PairPort); err != nil && ctx.Err() == nil {
				lg.Printf("mDNS: %v", err)
			}
		}()
	}
	lg.Printf("seamwalk %s runs as %s (desktop %s, network %s, port %d, %s)", Version, e.cfg.Name, desk.Name, e.cfg.Net, e.cfg.Port, plural(len(e.store.List()), "neighbor", "neighbors"))
	select {
	case <-ctx.Done():
		return nil
	case err := <-errc:
		return err
	}
}

// portalFile keeps the user's agreement and the desktop's permission tokens.
func portalFile(dir string) string { return filepath.Join(dir, "portal.json") }

// usePortal says whether mouse and keyboard go through the desktop portals: on KDE and GNOME, where the compositor
// lacks the wlroots protocols. The desktop asks the user twice, but only after `seamwalk setup --mouse` or the page
// explained that (node.AskMouse).
func usePortal(desk string) bool {
	if desk != "kde" && desk != "gnome" || !wayland.Available() {
		return false
	}
	missing, err := wayland.Probe()
	return err != nil || len(missing) > 0
}

// handler answers the commands over the control socket.
func handler(n *node.Node, e *env) ctl.Handler {
	return func(ctx context.Context, req ctl.Request, emit func(any) error) error {
		arg := func(i int) string {
			if i < len(req.Args) {
				return req.Args[i]
			}
			return ""
		}
		switch req.Cmd {
		case "status":
			return emit(n.Status())
		case "follow":
			ch, cancel := n.Subscribe()
			defer cancel()
			for {
				select {
				case <-ctx.Done():
					return nil
				case st := <-ch:
					if err := emit(st); err != nil {
						return nil
					}
				}
			}
		case "reload":
			return n.Reload()
		case "send":
			var out []node.SendResult
			for _, p := range req.Args {
				r, err := n.SendFile(ctx, p, req.To)
				if err != nil {
					return err
				}
				out = append(out, r)
			}
			return emit(out)
		case "dictation":
			r, err := n.ToggleDictation(ctx)
			if err != nil {
				return err
			}
			return emit(r)
		case "edge":
			if arg(1) != "" { // seamwalk edge MODE --neighbor NAME
				return n.SetPeerEdge(arg(1), arg(0))
			}
			return n.EdgeCommand(arg(0))
		case "arrange":
			side, err := trust.ParseSide(arg(1))
			if err != nil {
				return err
			}
			var there trust.Side
			if arg(2) != "" { // across a corner: the edge of the other machine this machine is at
				if there, err = trust.ParseSide(arg(2)); err != nil {
					return err
				}
			}
			return n.Arrange(ctx, arg(0), side, there)
		case "map": // new position of every machine on the map as JSON {"name": {"x":…, "y":…}}, plus the moved ones as ["name"]
			var pos map[string]mesh.Pos
			if err := json.Unmarshal([]byte(arg(0)), &pos); err != nil {
				return fmt.Errorf("invalid layout: %w", err)
			}
			var moved []string // machines the drag moved; empty = set everything as the map shows
			if arg(1) != "" {
				if err := json.Unmarshal([]byte(arg(1)), &moved); err != nil {
					return fmt.Errorf("invalid list of moved machines: %w", err)
				}
			}
			res, err := n.ApplyLayout(ctx, pos, moved)
			if err != nil {
				return err
			}
			return emit(res)
		case "refuse": // seamwalk refuse [NAME] [--minutes N]
			minutes, err := strconv.Atoi(arg(1))
			if err != nil || minutes < 0 {
				return fmt.Errorf("invalid duration %q", arg(1))
			}
			name, until, err := n.RefuseVisits(arg(0), time.Duration(minutes)*time.Minute)
			if err != nil {
				return err
			}
			out := map[string]string{"name": name}
			if !until.IsZero() {
				out["until"] = until.Format(time.RFC3339)
			}
			return emit(out)
		case "lock":
			locked, failed := n.LockOthers(ctx)
			return emit(map[string][]string{"locked": locked, "failed": failed})
		case "mouse": // seamwalk setup --mouse: let the desktop ask for mouse and keyboard
			return n.AskMouse()
		case "neighbors":
			res := n.PingAll(ctx)
			ms := map[string]float64{}
			for k, v := range res {
				ms[k] = float64(v.Microseconds()) / 1000
			}
			return emit(ms)
		}
		return fmt.Errorf("unknown command %q", req.Cmd)
	}
}

// callDaemon sends a command to the running service.
func callDaemon(req ctl.Request, timeout time.Duration, out any) error {
	sock, err := config.ControlSocket()
	if err != nil {
		return err
	}
	data, err := ctl.Call(sock, req, timeout)
	if err != nil {
		return err
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

func daemonRunning() bool {
	sock, err := config.ControlSocket()
	if err != nil {
		return false
	}
	c, err := net.DialTimeout("unix", sock, 300*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

var errNoDaemon = errors.New("the service must be running for this: systemctl --user enable --now seamwalk")

func ctlReq(cmd string, args ...string) ctl.Request { return ctl.Request{Cmd: cmd, Args: args} }
