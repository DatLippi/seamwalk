// The whole network: every service reports in the ping (key "mesh") its own entry and the entries it heard from
// others (mesh.View). From that the interface shows all machines, also those this machine is not directly paired
// with.
//
// Arranging from the map: ApplyLayout works out the orders from a new layout (mesh.Plan) and runs them. An order for
// a transition this machine is not part of goes as "mesh-order" to one of its ends, over paired stations in between
// (at most orderTTL), and there through arrangeLink like an own `seamwalk arrange`. A machine with "arrange_locked"
// refuses such orders; every neighbor brakes orders per sender (orderBurst in orderWindow). An order never pairs or
// unpairs.

package node

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/mesh"
	"github.com/datlippi/seamwalk/internal/trust"
	"github.com/datlippi/seamwalk/internal/ui"
)

// Limits of the orders via the map.
const (
	orderTTL     = 6                // at most this many stations an order travels
	orderTimeout = 8 * time.Second  // deadline for an order including forwarding
	orderBurst   = 24               // this many orders a machine takes per sender in orderWindow
	orderWindow  = 10 * time.Second //
	planRounds   = 8                // this often ApplyLayout retries orders whose edge was still taken
)

// ownEntryLocked builds the own entry (n.mu held). bump moves the stamp on, as a report needs it.
// If an old peers.json has two neighbors on one edge, it reports only the first by name (like sidePeers).
func (n *Node) ownEntryLocked(bump bool) mesh.Entry {
	stamp := n.netStamp
	if bump {
		stamp = time.Now().UnixMilli()
		if stamp <= n.netStamp {
			stamp = n.netStamp + 1
		}
		n.netStamp = stamp
	}
	e := mesh.Entry{Origin: n.cfg.Name, Stamp: stamp, Seat: n.cfg.Seat, Links: []mesh.Link{}}
	used := map[trust.Side]bool{}
	for _, p := range n.store.List() {
		if used[p.Side] || len(e.Links) == mesh.MaxLinks {
			continue
		}
		used[p.Side] = true
		e.Links = append(e.Links, mesh.Link{Peer: p.Name, Side: p.Side, There: p.SideThere, Away: p.Away, Online: n.online[p.Name]})
	}
	return e
}

func (n *Node) ownEntry() mesh.Entry {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.ownEntryLocked(true)
}

// netReport is the report for the ping to to.
func (n *Node) netReport(to string) string { return n.net.Report(n.ownEntry(), to) }

// learnNet takes over the mesh report of a paired neighbor. An unreadable report changes nothing and is in the log at
// most once a minute per neighbor.
func (n *Node) learnNet(from, report string) {
	changed, err := n.net.MergeFrom(from, report)
	if err != nil {
		if n.brakes.allow("mesh-report", from, time.Minute) {
			n.log.Printf("mesh report from %s dropped: %v", from, err)
		}
		return
	}
	if changed {
		n.publish()
		n.kickNet()
	}
}

// NetEntries returns the own entry and all heard ones, for the map and the status.
func (n *Node) NetEntries() []mesh.Entry {
	own := n.ownEntry()
	return append([]mesh.Entry{own}, n.net.Entries()...)
}

// LayoutResult is the result of ApplyLayout.
type LayoutResult struct {
	Applied []mesh.Op `json:"applied,omitempty"` // the orders done, so that the map shows them at once
	Done    []string  `json:"done"`
	Notes   []string  `json:"notes,omitempty"`
	Failed  []string  `json:"errors,omitempty"`
}

// ApplyLayout sets the transitions so that the map with the layout pos is the setting. pos names every machine of the
// map. Orders whose edge is still taken (another order frees it first) it retries in further rounds. If they block
// each other (two neighbors swap sides), it puts one of them briefly on a free edge away (intermediate step) and then
// goes on.
func (n *Node) ApplyLayout(ctx context.Context, pos map[string]mesh.Pos, moved []string) (LayoutResult, error) {
	n.layoutMu.Lock() // a second drag plans only on the view after the first
	defer n.layoutMu.Unlock()
	res := LayoutResult{Done: []string{}}
	sim := n.NetEntries() // what this machine knows of the network, updated after every order done
	ops, err := mesh.Plan(sim, pos)
	if err != nil {
		return res, err
	}
	ops = mesh.Focus(sim, ops, moved) // a drag changes only what it touches
	pending := ops
	stashed := map[[2]string]bool{}
	for round := 1; round <= planRounds && len(pending) > 0; round++ {
		var again []mesh.Op
		var last []string
		for _, op := range pending {
			err := n.runOp(ctx, op)
			var nr *NotReached
			switch {
			case err == nil:
				res.Done = append(res.Done, opText(op))
				res.Applied = append(res.Applied, op)
				sim = mesh.Apply(sim, []mesh.Op{op})
			case errors.As(err, &nr):
				res.Done = append(res.Done, opText(op))
				res.Applied = append(res.Applied, op)
				res.Notes = append(res.Notes, err.Error())
				sim = mesh.Apply(sim, []mesh.Op{op})
			case sideTakenText(err) && round < planRounds:
				again = append(again, op)
				last = append(last, err.Error())
			default:
				res.Failed = append(res.Failed, ui.Clean(err.Error()))
			}
		}
		if len(again) > 0 && len(again) == len(pending) {
			// No progress: the orders keep each other's edges taken. Put one of them on free edges away; afterwards
			// its old edge is free.
			unblocked := false
			for _, op := range again {
				k := [2]string{op.A, op.B}
				if stashed[k] {
					continue
				}
				fa, okA := freeSide(sim, op.A, op.Side)
				fb, okB := freeSide(sim, op.B, op.There)
				if !okA || !okB {
					continue
				}
				tmp := mesh.Op{A: op.A, B: op.B, Side: fa, There: fb, Away: true}
				if err := n.runOp(ctx, tmp); err != nil {
					continue
				}
				stashed[k] = true
				sim = mesh.Apply(sim, []mesh.Op{tmp})
				unblocked = true
				break
			}
			if !unblocked {
				res.Failed = append(res.Failed, last...)
				break
			}
		}
		pending = again
	}
	if len(ops) > 0 {
		pctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		n.PingAll(pctx) // pass the new layout on at once
		cancel()
		n.publish()
	}
	return res, nil
}

// freeSide looks for an edge at machine m that has no transition according to sim and is not want (the actual order
// needs that one next).
func freeSide(sim []mesh.Entry, m string, want trust.Side) (trust.Side, bool) {
	for _, e := range sim {
		if e.Origin != m {
			continue
		}
		used := map[trust.Side]bool{want: true}
		for _, l := range e.Links {
			used[l.Side] = true
		}
		for _, s := range []trust.Side{trust.Left, trust.Right, trust.Top, trust.Bottom} {
			if !used[s] {
				return s, true
			}
		}
		return "", false
	}
	// Without an entry (older seamwalk, off): do not guess an edge.
	return "", false
}

// sideTakenText recognizes from the message that an edge was still taken (here: trust.SideTakenError, at the neighbor:
// the refusal from handleArrange "on X, Y is already on side SIDE"). Over the network only the text arrives.
func sideTakenText(err error) bool {
	return strings.Contains(err.Error(), "already on side")
}

// opText says an order in words.
func opText(o mesh.Op) string {
	if o.Away {
		return o.A + " and " + o.B + " are away (transition closed)"
	}
	return wherePhrase(o.B, o.A, o.Side)
}

// runOp runs an order: itself if this machine is one end, otherwise via one end (first A, then B).
func (n *Node) runOp(ctx context.Context, op mesh.Op) error {
	switch n.cfg.Name {
	case op.A:
		return n.arrangeLink(ctx, op.B, op.Side, op.There, op.Away, true)
	case op.B:
		s := op.Swap()
		return n.arrangeLink(ctx, s.B, s.Side, s.There, s.Away, true)
	}
	err := n.sendOrder(ctx, op, orderTTL, "", n.cfg.Name)
	var nr *NotReached
	if err == nil || errors.As(err, &nr) || sideTakenText(err) || strings.Contains(err.Error(), arrangeOff) {
		return err
	}
	// The first end could not be reached: via the other one. If it records the order although the first end is off
	// (NotReached), its yellow note applies, not the first error.
	err2 := n.sendOrder(ctx, op.Swap(), orderTTL, "", n.cfg.Name)
	if err2 == nil || errors.As(err2, &nr) {
		return err2
	}
	return err
}

// sendOrder sends the order op to op.A, via the next paired machine on the way there (not via exclude, which it came
// from). origin is the machine on which someone rearranged the map; it travels along so that the executing machine
// can brake it and write it to the log (claim of the station in between, not certified).
func (n *Node) sendOrder(ctx context.Context, op mesh.Op, ttl int, exclude, origin string) error {
	hop, ok := n.nextHop(op.A, exclude)
	if !ok {
		return fmt.Errorf("%s is not reachable from %s", op.A, n.cfg.Name)
	}
	p, ok := n.store.Get(hop)
	if !ok {
		return fmt.Errorf("%s is not paired", hop)
	}
	meta := map[string]string{"target": op.A, "with": op.B, "side": string(op.Side), "there": string(op.There), "ttl": strconv.Itoa(ttl), "origin": origin}
	if op.Away {
		meta["away"] = "yes"
	}
	cctx, cancel := context.WithTimeout(ctx, orderTimeout)
	defer cancel()
	hdr, _, err := n.client.Call(cctx, p, "mesh-order", meta, nil, 0, 1<<10)
	if err == nil && trust.ValidName(hdr.Meta["not_reached"]) && trust.ValidName(hdr.Meta["recorded"]) {
		// Done, but the other end was off: it adopts it at the next ping (as with seamwalk arrange).
		return &NotReached{Peer: hdr.Meta["not_reached"], Why: ui.Clean(hdr.Meta["reason"]), At: hdr.Meta["recorded"]}
	}
	var re *channel.RemoteError
	if errors.As(err, &re) {
		return errors.New(ui.Clean(re.Msg)) // the message of the machine that refused, without a chain in front
	}
	if err != nil {
		n.setReachable(hop, err)
		why := Reason(err)
		if strings.HasPrefix(why, hop) {
			return errors.New(why) // names the machine already
		}
		return fmt.Errorf("%s: %s", hop, why)
	}
	return nil
}

// nextHop looks for the shortest way to target over paired machines (breadth-first search over the mesh view) and
// returns the first step: a reachable own neighbor other than exclude. Only a machine with an own entry can forward
// (it runs and knows the network map).
func (n *Node) nextHop(target, exclude string) (string, bool) {
	es := n.net.Entries()
	adj := map[string][]string{}
	hasEntry := map[string]bool{}
	for _, e := range es {
		hasEntry[e.Origin] = true
		for _, l := range e.Links {
			adj[e.Origin] = append(adj[e.Origin], l.Peer)
			adj[l.Peer] = append(adj[l.Peer], e.Origin)
		}
	}
	first := map[string]string{}
	var queue []string
	n.mu.Lock()
	for _, p := range n.store.List() {
		if p.Name != exclude && n.online[p.Name] {
			first[p.Name] = p.Name
			queue = append(queue, p.Name)
		}
	}
	n.mu.Unlock()
	for len(queue) > 0 {
		m := queue[0]
		queue = queue[1:]
		if m == target {
			return first[m], true
		}
		if !hasEntry[m] {
			continue
		}
		for _, o := range adj[m] {
			if _, seen := first[o]; !seen && o != n.cfg.Name && o != exclude {
				first[o] = first[m]
				queue = append(queue, o)
			}
		}
	}
	return "", false
}

// handleOrder takes an order via the map: run it for this machine itself, otherwise forward it.
func (n *Node) handleOrder(ctx context.Context, r *channel.Request) channel.Response {
	if !n.brakes.allowN("mesh-order", r.From.Name, orderBurst, orderWindow) {
		return channel.Response{Err: fmt.Errorf("too many orders from %s – try again later", r.From.Name)}
	}
	target, with := r.Meta["target"], r.Meta["with"]
	if !trust.ValidName(target) || !trust.ValidName(with) || target == with {
		return channel.Response{Err: errors.New("invalid order")}
	}
	side, err := trust.ParseSide(r.Meta["side"])
	if err != nil {
		return channel.Response{Err: err}
	}
	there, err := trust.ParseSide(r.Meta["there"])
	if err != nil {
		return channel.Response{Err: err}
	}
	ttl, err := strconv.Atoi(r.Meta["ttl"])
	if err != nil || ttl < 1 || ttl > orderTTL {
		return channel.Response{Err: errors.New("invalid number of stations")}
	}
	away := r.Meta["away"] == "yes"
	origin := r.Meta["origin"]
	if origin == "" {
		origin = r.From.Name // older version without "origin"
	}
	if !trust.ValidName(origin) {
		return channel.Response{Err: errors.New("invalid order")}
	}
	if !n.stillPaired(r) {
		return channel.Response{Err: errors.New("not paired (any more)")}
	}
	if target != n.cfg.Name {
		if ttl <= 1 {
			return channel.Response{Err: fmt.Errorf("order for %s: too many stations", target)}
		}
		err := n.sendOrder(ctx, mesh.Op{A: target, B: with, Side: side, There: there, Away: away}, ttl-1, r.From.Name, origin)
		var nr *NotReached
		if errors.As(err, &nr) {
			return notReachedAnswer(nr)
		}
		if err != nil {
			return channel.Response{Err: err}
		}
		return channel.Response{}
	}
	// Executing brakes in addition per origin, counted per station and origin: "origin" is only the station's claim,
	// so a station that names a foreign origin uses up only its own share, never that of the origin.
	if origin != r.From.Name && !n.brakes.allowN("mesh-order-origin", r.From.Name+"\x00"+origin, orderBurst, orderWindow) {
		return channel.Response{Err: fmt.Errorf("too many orders from %s – try again later", origin)}
	}
	if n.cfg.ArrangeLocked {
		return channel.Response{Err: fmt.Errorf("on %s, %s (setting \"arrange_locked\")", n.cfg.Name, arrangeOff)}
	}
	if _, ok := n.store.Get(with); !ok {
		return channel.Response{Err: fmt.Errorf("%s is not paired with %s", n.cfg.Name, with)}
	}
	cctx, cancel := context.WithTimeout(ctx, orderTimeout)
	defer cancel()
	err = n.arrangeLink(cctx, with, side, there, away, true)
	var nr *NotReached
	if err != nil && !errors.As(err, &nr) {
		return channel.Response{Err: err}
	}
	n.log.Printf("arranged from the map (order from %s via %s): %s", origin, r.From.Name, opText(mesh.Op{A: n.cfg.Name, B: with, Side: side, There: there, Away: away}))
	if nr != nil {
		nr.At = n.cfg.Name
		return notReachedAnswer(nr)
	}
	return channel.Response{}
}

// notReachedAnswer tells the one who gave the order: recorded here, the other end was off.
func notReachedAnswer(nr *NotReached) channel.Response {
	return channel.Response{Meta: map[string]string{"not_reached": nr.Peer, "reason": nr.Why, "recorded": nr.At}}
}
