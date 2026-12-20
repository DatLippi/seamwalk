package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"time"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/ctl"
	"github.com/datlippi/seamwalk/internal/desktop"
	"github.com/datlippi/seamwalk/internal/dictation"
	"github.com/datlippi/seamwalk/internal/discovery"
	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/input/wayland"
	"github.com/datlippi/seamwalk/internal/netz"
	"github.com/datlippi/seamwalk/internal/node"
	"github.com/datlippi/seamwalk/internal/trust"
)

func cmdDaemon(ctx context.Context, args []string) error {
	fs := newFlags("dienst", "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	e, err := load()
	if err != nil {
		return err
	}
	lg := log.New(os.Stderr, "", log.LstdFlags)
	desk, err := desktop.Detect(e.cfg.Desktop, desktop.OSEnv())
	if err != nil {
		return err
	}
	if len(desk.Missing) > 0 {
		lg.Printf("Desktop %s: es fehlen %v", desk.Name, desk.Missing)
	}
	backend, backErr := dictation.New(dictation.Options{Kind: e.cfg.Dictation.Backend, Model: e.cfg.Dictation.Model, Lang: e.cfg.Dictation.Lang})
	if backErr != nil {
		lg.Printf("Diktat hier nicht möglich: %v", backErr)
	}
	var in input.Backend
	if e.cfg.Desktop == "fake" { // Selbsttests: kein echter Zeiger
		in = input.NewFake()
	} else if wayland.Available() {
		wb, err := wayland.Open()
		if err != nil {
			lg.Printf("Maus weitergeben nicht möglich: %v", err)
		} else {
			defer wb.Close()
			in = wb
		}
	} else {
		lg.Printf("Maus weitergeben: keine Wayland-Sitzung – dieser Rechner nimmt an Zwischenablage, Dateien und Diktat teil, die Maus kann er weder weitergeben noch empfangen")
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
		return fmt.Errorf("Port %d: %w", e.cfg.Port, err)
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
	lg.Printf("seamwalk %s läuft als %s (Desktop %s, Netz %s, Port %d, %s)", Version, e.cfg.Name, desk.Name, e.cfg.Net, e.cfg.Port, plural(len(e.store.List()), "Nachbar", "Nachbarn"))
	select {
	case <-ctx.Done():
		return nil
	case err := <-errc:
		return err
	}
}

// handler beantwortet die Befehle über den Steuer-Socket.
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
		case "folgen":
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
		case "neuladen":
			return n.Reload()
		case "senden":
			var out []node.SendResult
			for _, p := range req.Args {
				r, err := n.SendFile(ctx, p, req.To)
				if err != nil {
					return err
				}
				out = append(out, r)
			}
			return emit(out)
		case "diktat":
			r, err := n.ToggleDictation(ctx)
			if err != nil {
				return err
			}
			return emit(r)
		case "kante":
			if arg(1) != "" { // seamwalk kante MODUS --nachbar NAME
				return n.SetPeerEdge(arg(1), arg(0))
			}
			return n.EdgeCommand(arg(0))
		case "anordnen":
			side, err := trust.ParseSide(arg(1))
			if err != nil {
				return err
			}
			var there trust.Side
			if arg(2) != "" { // über Eck: Kante, an der dieser Rechner drüben steht
				if there, err = trust.ParseSide(arg(2)); err != nil {
					return err
				}
			}
			return n.Arrange(ctx, arg(0), side, there)
		case "karte": // neue Lage aller Rechner der Karte als JSON {"name": {"x":…, "y":…}}, dazu die bewegten als ["name"]
			var pos map[string]netz.Pos
			if err := json.Unmarshal([]byte(arg(0)), &pos); err != nil {
				return fmt.Errorf("ungültige Lage: %w", err)
			}
			var moved []string // Rechner, die der Zug bewegt hat; leer = alles so stellen wie die Karte
			if arg(1) != "" {
				if err := json.Unmarshal([]byte(arg(1)), &moved); err != nil {
					return fmt.Errorf("ungültige Liste bewegter Rechner: %w", err)
				}
			}
			res, err := n.ApplyLayout(ctx, pos, moved)
			if err != nil {
				return err
			}
			return emit(res)
		case "abweisen": // seamwalk abweisen [NAME] [--minuten N]
			minutes, err := strconv.Atoi(arg(1))
			if err != nil || minutes < 0 {
				return fmt.Errorf("ungültige Dauer %q", arg(1))
			}
			name, until, err := n.RefuseVisits(arg(0), time.Duration(minutes)*time.Minute)
			if err != nil {
				return err
			}
			out := map[string]string{"name": name}
			if !until.IsZero() {
				out["bis"] = until.Format(time.RFC3339)
			}
			return emit(out)
		case "sperren":
			locked, failed := n.LockOthers(ctx)
			return emit(map[string][]string{"gesperrt": locked, "fehlgeschlagen": failed})
		case "nachbarn":
			res := n.PingAll(ctx)
			ms := map[string]float64{}
			for k, v := range res {
				ms[k] = float64(v.Microseconds()) / 1000
			}
			return emit(ms)
		}
		return fmt.Errorf("unbekannter Befehl %q", req.Cmd)
	}
}

// callDaemon schickt einen Befehl an den laufenden Dienst.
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

var errNoDaemon = errors.New("dafür muss der Dienst laufen: systemctl --user enable --now seamwalk")

func ctlReq(cmd string, args ...string) ctl.Request { return ctl.Request{Cmd: cmd, Args: args} }
