// Becoming active, layout (also across a corner) and farewell.

package node

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/trust"
)

// ---- Becoming active and layout ----

// announceActive tells everyone except from that this machine is active now.
func (n *Node) announceActive(ctx context.Context, from string) {
	for _, p := range n.store.List() {
		if p.Name == from {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		n.mu.Lock()
		seq := n.activeSeq
		n.mu.Unlock()
		n.client.Call(cctx, p, "active", map[string]string{"name": n.cfg.Name, "active_seq": strconv.FormatUint(seq, 10)}, nil, 0, 1<<10)
		cancel()
	}
}

func (n *Node) handleActive(_ context.Context, r *channel.Request) channel.Response {
	name := r.Meta["name"]
	if name != r.From.Name { // each may report only itself as active
		return channel.Response{Err: errors.New("only the machine itself reports as active")}
	}
	n.raiseSeq(r.Meta["active_seq"])
	n.setActive(name)
	return channel.Response{}
}

// Arrange sets the side of a neighbor and tells the neighbor where this machine stands at its place. there is the edge
// over there; empty or the opposite side means: opposite as usual. Across a corner (say left here, bottom there) works
// only toward a neighbor that reports „corner=yes“ in the ping, otherwise it would turn the layout back at the next match.
func (n *Node) Arrange(ctx context.Context, name string, side, there trust.Side) error {
	return n.arrangeLink(ctx, name, side, there, false, false)
}

// arrangeLink is Arrange with the switch away: the transition stays paired but closed, because the two machines are
// not next to each other on the map. The neighbor gets the switch in the „arrange“ request. A transition that is away
// carries no mouse, so even across a corner it needs no „corner“ from the neighbor.
// viaMap: the change comes from the map (ApplyLayout or an order); a neighbor with „arrange_locked“ then refuses it.
func (n *Node) arrangeLink(ctx context.Context, name string, side, there trust.Side, away, viaMap bool) error {
	there = trust.ThereFor(side, there)
	if there != "" && !away && !n.takesCorner(name) {
		return fmt.Errorf("%s reports no transitions across a corner (older seamwalk or unreachable right now) – %s", name, nothingChanged)
	}
	before, ok := n.store.Get(name)
	if !ok {
		return fmt.Errorf("%q is not paired", name)
	}
	now := time.Now().UnixMilli()
	if err := n.store.SetLink(name, side, there, now, away, viaMap); err != nil {
		var taken *trust.SideTakenError
		if errors.As(err, &taken) {
			return fmt.Errorf("%v; %s", err, nothingChanged)
		}
		return err
	}
	p, _ := n.store.Get(name)
	n.refreshEdges()
	// Report only after the answer: a refused change should not show briefly as „now stands …“ in the history.
	meta := map[string]string{"side": string(p.There()), "time": strconv.FormatInt(now, 10)}
	if there != "" {
		meta["there"] = string(side)
	}
	if away {
		meta["away"] = "yes"
	}
	if viaMap {
		meta["map"] = "yes"
	}
	_, _, err := n.client.Call(ctx, p, "arrange", meta, nil, 0, 1<<10)
	var refused *channel.RemoteError
	if errors.As(err, &refused) { // the neighbor refused (say: someone stands there already): take it back here
		n.store.Update(name, func(x *trust.Peer) {
			x.Side, x.SideThere, x.SideSet, x.Away, x.SideByMap = before.Side, before.SideThere, before.SideSet, before.Away, before.SideByMap
		})
		n.refreshEdges()
		n.publish()
		return fmt.Errorf("%v – %s", err, nothingChanged)
	}
	if err != nil {
		n.setReachable(name, err)
		n.publish()
		return &NotReached{Peer: name, Why: Reason(err)}
	}
	n.mu.Lock()
	delete(n.drift, name) // both see it the same way now: the note no longer applies
	n.mu.Unlock()
	n.publish()
	n.kickNet()
	return nil
}

// nothingChanged ends the error of an arrange that changed nothing (refused or impossible); `seamwalk arrange` and the
// interface find it with strings.Contains and show an error instead of a note.
const nothingChanged = "nothing changed"

// arrangeOff is the refusal of a machine with „arrange_locked“; runOp finds it with strings.Contains.
const arrangeOff = "arranging from the map is turned off"

// NotReached means: recorded here, but the neighbor was not there. It adopts the layout at the next ping.
type NotReached struct{ Peer, Why, At string } // At: who recorded it, if not this machine (order via the map)

func (e *NotReached) Error() string {
	where := "Recorded here. "
	if e.At != "" {
		where = "Recorded on " + e.At + ". "
	}
	return where + e.Peer + " is unreachable right now (" + e.Why + ") and adopts it as soon as it is back."
}

// handleFarewell: a paired neighbor forgot us and says so. We forget it too, instead of staying half paired for good.
// The call comes only over the checked channel, so from the neighbor itself.
func (n *Node) handleFarewell(_ context.Context, r *channel.Request) channel.Response {
	p, ok := n.store.Get(r.From.Name)
	if !ok {
		return channel.Response{}
	}
	if err := n.store.Remove(p.Name); err != nil {
		return channel.Response{Err: err}
	}
	n.log.Printf("%s unpaired us – forgotten here as well", p.Name)
	if n.desk != nil {
		n.desk.Notify("seamwalk", p.Name+" ended the pairing")
	}
	n.forget(p, "ended the pairing")
	n.refreshEdges()
	n.publish()
	n.kickNet() // report the new layout to the rest of the network at once
	return channel.Response{}
}

func (n *Node) handleArrange(_ context.Context, r *channel.Request) channel.Response {
	side, err := trust.ParseSide(r.Meta["side"])
	if err != nil {
		return channel.Response{Err: err}
	}
	there := side.Opposite()
	if d := r.Meta["there"]; d != "" {
		if there, err = trust.ParseSide(d); err != nil {
			return channel.Response{Err: err}
		}
	}
	at, err := strconv.ParseInt(r.Meta["time"], 10, 64)
	if err != nil || at <= 0 {
		at = time.Now().UnixMilli()
	}
	// Only one machine stands at an edge: a neighbor may not push another one off its edge here. SetLink checks that
	// under the same lock under which it writes; two neighbors that want the same edge at once never both end up
	// there. „away=yes“ closes the transition; without the key (also from older versions) it is open.
	if !n.stillPaired(r) {
		return channel.Response{Err: errors.New("not paired (any more)")}
	}
	if r.Meta["map"] == "yes" && n.cfg.ArrangeLocked {
		return channel.Response{Err: fmt.Errorf("on %s, %s (setting „arrange_locked“)", n.cfg.Name, arrangeOff)}
	}
	if err := n.store.SetLink(r.From.Name, side, there, at, r.Meta["away"] == "yes", r.Meta["map"] == "yes"); err != nil {
		var taken *trust.SideTakenError
		if errors.As(err, &taken) {
			err = fmt.Errorf("on %s, %s is already on side %s; across a corner the mouse can arrive there at another edge", n.cfg.Name, taken.Holder, side)
		}
		return channel.Response{Err: err}
	}
	n.refreshEdges()
	n.publish()
	n.kickNet() // report the new layout to the rest of the network at once
	return channel.Response{}
}
