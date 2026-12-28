// Edge strips, visits, edge mode and refusing a neighbor.
//
// The target of a visit and the release of the edge come from the same entry (sidePeer): if an old peers.json has
// two neighbors on one edge, the first by name applies to both, and SideConflict names the conflict.

package node

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/trust"
	"github.com/datlippi/seamwalk/internal/visit"
)

// ---- Input and edges ----

// toInput turns the layout into a screen edge; without a valid side there is none.
func toInput(s trust.Side) (input.Side, bool) {
	switch s {
	case trust.Left:
		return input.Left, true
	case trust.Right:
		return input.Right, true
	case trust.Top:
		return input.Top, true
	case trust.Bottom:
		return input.Bottom, true
	}
	return 0, false
}

// sidePeers assigns each edge its neighbor: per edge the first by name.
func sidePeers(ps []trust.Peer) map[input.Side]trust.Peer {
	m := map[input.Side]trust.Peer{}
	for _, p := range ps { // sorted by name
		side, ok := toInput(p.Side)
		if _, taken := m[side]; ok && !taken {
			m[side] = p
		}
	}
	return m
}

// neighborSides says who is at which edge.
func (n *Node) neighborSides() map[input.Side]string {
	m := map[input.Side]string{}
	for side, p := range sidePeers(n.store.List()) {
		m[side] = p.Name
	}
	return m
}

// SideConflict names edges with more than one neighbor (from a peers.json of older versions or changed by hand), and
// who gets the mouse there. "" = every edge has at most one.
func SideConflict(peers []trust.Peer) string {
	first := sidePeers(peers)
	var out []string
	for _, p := range peers {
		side, ok := toInput(p.Side)
		if ok && first[side].Name != p.Name {
			out = append(out, fmt.Sprintf("%s is on side %s like %s – the mouse goes only to %s there; change it with: seamwalk arrange %s SIDE",
				p.Name, p.Side, first[side].Name, first[side].Name, p.Name))
		}
	}
	return strings.Join(out, " · ")
}

// sideOpen says whether edge side is open by the edge mode.
// An edge to a neighbor that did not answer the last ping stays closed: otherwise every touch catches the mouse and
// gives it back only after the connection attempt.
// The way back of the running visit is kept open by visit.Controller itself (EdgeWatch at the entry edge); visPrev
// lags behind the controller (Notify comes after Refresh), so sideOpen asks without a visit.
// It checks the same neighbor a visit over this edge goes to (sidePeers).
func (n *Node) sideOpen(side input.Side) bool {
	p, ok := sidePeers(n.store.List())[side]
	if !ok {
		return false
	}
	n.mu.Lock()
	up := n.online[p.Name] && n.canInput[p.Name]
	n.mu.Unlock()
	return up && n.edge.Allowed(p, "")
}

// dialInput opens the input stream to a neighbor.
func (n *Node) dialInput(ctx context.Context, name string) (net.Conn, error) {
	p, ok := n.store.Get(name)
	if !ok {
		return nil, fmt.Errorf("%q is not paired", name)
	}
	conn, err := n.client.Stream(ctx, p, "input", nil)
	if err != nil {
		n.setOnline(name, false) // closes the edge until the next good ping
	}
	return conn, err
}

// refreshEdges sets the edge strips anew from neighbors and edge mode.
func (n *Node) refreshEdges() {
	if n.vis == nil {
		return
	}
	if err := n.vis.Refresh(); err != nil {
		n.log.Printf("setting edges: %v", err)
	}
}

// inputReady says whether the mouse can cross here right now; otherwise why not.
func (n *Node) inputReady() (bool, string) {
	switch {
	case n.vis == nil:
		return false, "no mouse sharing on this desktop"
	case n.readier == nil:
		return true, ""
	}
	return n.readier.Ready()
}

// consent says whether the desktop still wants a yes from the user (input.Asker).
func (n *Node) consent() input.Consent {
	if a, ok := n.readier.(input.Asker); ok {
		return a.Consent()
	}
	return input.ConsentNone
}

// AskMouse lets the desktop ask the user whether seamwalk may share mouse and keyboard; Status says how it goes on.
func (n *Node) AskMouse() error {
	a, ok := n.readier.(input.Asker)
	if !ok {
		return errors.New("mouse sharing needs no permission on this desktop")
	}
	a.Ask()
	return nil
}

// watchReady follows a backend whose access comes and goes (input.Readier): when it is gone, every visit ends, and the
// neighbors hear each change with a ping at once, so they open or close their edge to here.
func (n *Node) watchReady(ctx context.Context) {
	if n.readier == nil {
		return
	}
	said, was, asked := "", true, input.ConsentNone
	for {
		ok, why := n.readier.Ready()
		need := n.consent()
		if !ok {
			n.vis.ReleaseAll(why)
		}
		if ok != was || why != said {
			if ok {
				n.log.Printf("mouse sharing: ready")
			} else {
				hint := ""
				if need == input.ConsentNeeded {
					hint = " – to allow it: seamwalk setup --mouse"
				}
				n.log.Printf("mouse sharing is off: %s%s", why, hint)
			}
		}
		if ok != was || why != said {
			n.kickNet() // the reason too: the neighbors show it
		}
		if ok != was || why != said || need != asked {
			n.publish()
		}
		said, was, asked = why, ok, need
		select {
		case <-ctx.Done():
			return
		case <-n.readier.ReadyChanged():
		}
	}
}

// onVisit keeps "who has the mouse" current. When the pointer goes from here to a neighbor, that one is active. When
// it comes back or this machine is being controlled, it is this machine, and it tells all the others (each reports
// only itself). If a visit here ends without the pointer coming back (the sender disappeared), the state stays until
// the next ping or `resetActiveIfLost` corrects it.
func (n *Node) onVisit(st visit.State) {
	n.mu.Lock()
	prev := n.visPrev
	n.visPrev = st
	n.mu.Unlock()
	switch {
	case st.SendingTo != "":
		n.setActive(st.SendingTo)
		n.edge.Release()
	case st.ReceivingFrom != "":
		// This machine is being controlled. The sender knows it itself; the other neighbors learn it from here, and only
		// while the visit runs: a late report must not overwrite the way back.
		n.setActive(n.cfg.Name)
		n.edge.Release()
		if prev.ReceivingFrom == "" {
			from := st.ReceivingFrom
			go func() {
				n.mu.Lock()
				still := n.visPrev.ReceivingFrom == from
				n.mu.Unlock()
				if still {
					n.announceActive(context.Background(), from)
				}
			}()
		}
	case prev.SendingTo != "":
		n.setActive(n.cfg.Name) // the mouse is back; the keyboard too: a held key no longer counts
		n.edge.Release()
		go n.announceActive(context.Background(), "")
	}
	n.publish()
}

// ---- Edge mode ----

// EdgeCommand handles `seamwalk edge …`.
func (n *Node) EdgeCommand(what string) error {
	switch what {
	case config.EdgeSeamless, config.EdgeHold, config.EdgeToggle:
		if err := n.edge.Set(what); err != nil {
			return err
		}
	case "press":
		n.edge.Press()
	case "release":
		n.edge.Release()
	case "switch":
		if n.edge.Kind() == config.EdgeSeamless && !n.anyOwnToggle() {
			// In seamless mode "switch" means: lock (toggle, closed). A second press opens again.
			// If a single transition has "toggle", the key applies only to it; the others stay seamless.
			n.edge.Set(config.EdgeToggle)
		} else {
			n.edge.Toggle()
		}
	default:
		return fmt.Errorf("unknown mode or key %q (modes: seamless, hold, toggle; keys: press, release, switch)", what)
	}
	n.refreshEdges()
	n.publish()
	return nil
}

// anyOwnToggle says whether a transition has its own mode "toggle".
func (n *Node) anyOwnToggle() bool {
	for _, p := range n.store.List() {
		if p.Edge == config.EdgeToggle {
			return true
		}
	}
	return false
}

// SetPeerEdge gives the transition to name its own mode (seamless, hold, toggle, locked) or takes it back with
// "default" or "" (then the general one applies). It is in peers.json and applies only on this machine.
func (n *Node) SetPeerEdge(name, kind string) error {
	if kind == PeerEdgeDefault {
		kind = ""
	}
	if !config.ValidPeerEdge(kind) {
		return fmt.Errorf("unknown edge mode %q (seamless, hold, toggle, locked, %s)", kind, PeerEdgeDefault)
	}
	if err := n.store.Update(name, func(p *trust.Peer) { p.Edge = kind }); err != nil {
		return err
	}
	n.refreshEdges()
	n.publish()
	return nil
}

// PeerEdgeDefault takes back a transition's own edge mode.
const PeerEdgeDefault = "default"

// ---- Refusing ----

// RefuseVisits ends the visit of name and refuses it for d; d <= 0 lifts the refusal. Without name it applies to the
// neighbor that is controlling this machine right now. The neighbor learns it at once through the ping ("input=no")
// and closes its edge to here; Accept refuses it anyway. Returns the name and the end of the refusal.
func (n *Node) RefuseVisits(name string, d time.Duration) (string, time.Time, error) {
	if n.vis == nil {
		return "", time.Time{}, fmt.Errorf("this machine does not receive a mouse")
	}
	if name == "" {
		if name = n.vis.State().ReceivingFrom; name == "" {
			return "", time.Time{}, fmt.Errorf("nobody is controlling this machine right now – give a name: seamwalk refuse NAME")
		}
	}
	p, ok := n.store.Get(name)
	if !ok {
		return "", time.Time{}, fmt.Errorf("%q is not paired", name)
	}
	var until time.Time
	if d > 0 {
		until = time.Now().Add(d)
		n.log.Printf("visits from %s refused until %s", name, until.Format("15:04:05"))
		time.AfterFunc(d, func() { n.tellInput(p) }) // afterwards the neighbor opens its edge again
	} else {
		n.log.Printf("visits from %s accepted again", name)
	}
	n.vis.Refuse(name, until)
	go n.tellInput(p)
	n.publish()
	return name, until, nil
}

// tellInput pings p so that it learns at once whether this machine takes its mouse.
func (n *Node) tellInput(p trust.Peer) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	n.pingPeer(ctx, p)
}
