// Interface: backend state, layout, unpairing and searching.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/ctl"
	"github.com/datlippi/seamwalk/internal/discovery"
	"github.com/datlippi/seamwalk/internal/gui"
	"github.com/datlippi/seamwalk/internal/mesh"
	"github.com/datlippi/seamwalk/internal/node"
	"github.com/datlippi/seamwalk/internal/trust"
)

// ---- Backend ----

type guiBackend struct {
	mu   sync.Mutex
	pair *pairRun
}

type pairRun struct {
	cancel context.CancelFunc
	done   chan struct{} // closed once the attempt is over (also after saving)
	mu     sync.Mutex
	v      gui.PairView
	ended  time.Time // when the attempt ended (paired, expired, error)
}

// pairShown is how long the page still shows the end of an attempt. After that it starts at "Show code" again, also
// when the window was closed instead of leaving through the page.
const pairShown = 2 * time.Minute

// pairStopWait limits how long "Cancel" waits for the end of the attempt. ServeCheck closes the running connection
// meanwhile; only an attempt that already succeeded and is saving right now takes longer.
const pairStopWait = 3 * time.Second

// stop cancels the attempt and waits until it is over: after that it pairs no more, and the answer already shows the
// final state.
func (p *pairRun) stop() {
	p.cancel()
	if p.done == nil {
		return
	}
	select {
	case <-p.done:
	case <-time.After(pairStopWait):
	}
}

func (p *pairRun) set(f func(v *gui.PairView)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f(&p.v)
	if p.v.State != "waiting" && p.ended.IsZero() {
		p.ended = time.Now()
	}
}

// stale says whether the end of the attempt lies more than pairShown back.
func (p *pairRun) stale(now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.ended.IsZero() && now.Sub(p.ended) > pairShown
}

func (p *pairRun) view() gui.PairView {
	p.mu.Lock()
	defer p.mu.Unlock()
	v := p.v
	v.Attempts = append([]string(nil), v.Attempts...)
	return v
}

// stateFrom builds the page's state from what the service reports (st, only when running) and from what is
// stored.
func stateFrom(st *node.Status) gui.State {
	out := gui.State{Version: Version, Now: time.Now().Unix(), Unit: unitState(), Neighbors: []gui.Neighbor{}}
	e, lerr := load()
	if lerr != nil {
		out.Problem = lerr.Error()
	} else {
		out.Name, out.Seat, out.Net, out.Edge, out.Mic = e.cfg.Name, e.cfg.Seat, e.cfg.Net, e.cfg.Edge, e.cfg.Dictation.Mic
		out.Brake, out.BrakeOn = BrakeText(e.cfg)
		out.ArrangeLocked = e.cfg.ArrangeLocked
	}
	peers := map[string]trust.Peer{}
	if e != nil {
		for _, p := range e.store.List() {
			peers[p.Name] = p
		}
	}
	if st == nil {
		var names []string
		for n := range peers {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			p := peers[n]
			out.Neighbors = append(out.Neighbors, gui.Neighbor{Name: p.Name, Side: string(p.Side), Seat: p.Seat, Addr: p.Addr, Port: p.Port, Edge: p.Edge, There: string(p.SideThere), Away: p.Away})
		}
		if out.Name != "" { // without the service: only this machine and its neighbors from peers.json
			own := mesh.Entry{Origin: out.Name, Seat: out.Seat, Links: []mesh.Link{}}
			for _, n := range names {
				p := peers[n]
				own.Links = append(own.Links, mesh.Link{Peer: p.Name, Side: p.Side, There: p.SideThere, Away: p.Away})
			}
			m := mesh.LayoutHinted(out.Name, []mesh.Entry{own}, loadMapHints())
			out.Map = &m
		}
		return out
	}
	out.Running = true
	out.Name, out.Desktop, out.Edge, out.EdgeOpen = st.Name, st.Desktop, st.Edge, st.EdgeOpen
	out.Active, out.Mic, out.Dictation = st.Active, st.Mic, st.Dictation
	out.ClipSent, out.ClipRecv = st.ClipSent, st.ClipRecv
	out.NoMouse, out.Consent = st.NoMouse, st.Consent
	if st.Consent != "" {
		out.Steps = consentSteps(st.Desktop)
	}
	if e != nil {
		out.Seat = e.cfg.Seat
	}
	for _, n := range st.Neighbors {
		p := peers[n.Name]
		out.Neighbors = append(out.Neighbors, gui.Neighbor{Name: n.Name, Side: n.Side, Online: n.Online, Seat: n.Seat, Addr: p.Addr, Port: p.Port, There: string(p.SideThere),
			Edge: n.Edge, Open: n.Open, Why: n.Why, Drift: n.Drift, Away: p.Away, NoMouse: n.NoMouse})
	}
	if len(st.Net) > 0 {
		m := mesh.LayoutHinted(st.Name, st.Net, loadMapHints())
		out.Map = &m
	}
	return out
}

// unitState asks systemd whether the service unit runs.
func unitState() string {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return "unknown"
	}
	out, _ := exec.Command("systemctl", "--user", "is-active", "seamwalk.service").Output()
	switch strings.TrimSpace(string(out)) {
	case "active", "activating":
		return "active"
	case "inactive", "failed", "deactivating":
		return "inactive"
	}
	return "unknown"
}

func (b *guiBackend) State(ctx context.Context) gui.State {
	var st node.Status
	if err := callDaemon(ctl.Request{Cmd: "status"}, 3*time.Second, &st); err != nil {
		return stateFrom(nil)
	}
	return stateFrom(&st)
}

func (b *guiBackend) Follow(ctx context.Context, emit func(gui.State)) {
	sock, err := config.ControlSocket()
	if err != nil {
		emit(stateFrom(nil))
		return
	}
	down := false
	for ctx.Err() == nil {
		err := ctl.Stream(ctx, sock, ctl.Request{Cmd: "follow"}, 0, func(d json.RawMessage) bool {
			var st node.Status
			if json.Unmarshal(d, &st) == nil {
				down = false
				emit(stateFrom(&st))
			}
			return true
		})
		if ctx.Err() != nil {
			return
		}
		if !down || err != nil {
			emit(stateFrom(nil)) // service gone: report once, then keep trying quietly
			down = true
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (b *guiBackend) Ping(ctx context.Context) map[string]float64 {
	ms := map[string]float64{}
	callDaemon(ctl.Request{Cmd: "neighbors"}, 6*time.Second, &ms)
	return ms
}

func (b *guiBackend) Arrange(ctx context.Context, name, side, there string) (string, error) {
	s, err := trust.ParseSide(side)
	if err != nil {
		return "", err
	}
	var t trust.Side
	if there != "" {
		if t, err = trust.ParseSide(there); err != nil {
			return "", err
		}
	}
	e, err := load()
	if err != nil {
		return "", err
	}
	return arrangePeer(e, name, s, t)
}

func (b *guiBackend) ApplyLayout(ctx context.Context, pos map[string]mesh.Pos, moved []string) (gui.LayoutResult, error) {
	if !daemonRunning() {
		return gui.LayoutResult{}, errors.New("changing the layout on the map needs the running service – start the service first")
	}
	arg, err := json.Marshal(pos)
	if err != nil {
		return gui.LayoutResult{}, err
	}
	mv, err := json.Marshal(moved)
	if err != nil {
		return gui.LayoutResult{}, err
	}
	var res gui.LayoutResult
	if err := callDaemon(ctl.Request{Cmd: "map", Args: []string{string(arg), string(mv)}}, 55*time.Second, &res); err != nil {
		return gui.LayoutResult{}, err
	}
	if e, err := load(); err == nil {
		saveMapHints(e.cfg.Name, pos) // next time the map puts loose machines there
	}
	return res, nil
}

func (b *guiBackend) Unpair(ctx context.Context, name string) (gui.Unpaired, error) {
	e, err := load()
	if err != nil {
		return gui.Unpaired{}, err
	}
	p, ok := e.store.Get(name)
	if !ok {
		return gui.Unpaired{}, fmt.Errorf("%q is not paired", name)
	}
	told, err := unpairPeer(ctx, e, p)
	return gui.Unpaired{Told: told}, err
}

func (b *guiBackend) Find(ctx context.Context) ([]gui.Found, error) {
	e, err := load()
	if err != nil {
		return nil, err
	}
	found, err := discovery.Browse(ctx, e.cfg.Net)
	if err != nil {
		return nil, err
	}
	var out []gui.Found
	for _, f := range discovery.BestPerName(found) {
		if f.Name == e.cfg.Name {
			continue
		}
		_, paired := e.store.Get(f.Name)
		out = append(out, gui.Found{Name: f.Name, Addr: f.Addr, Online: f.Online, Paired: paired, PairPort: f.PairPort})
	}
	return out, nil
}
