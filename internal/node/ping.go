// Ping, "who is active" (a counter without end, serial-number arithmetic) and matching the layout with the
// neighbors; the service stores details from the ping throttled (learnFromPing). Plus helpers of the handlers (readAll,
// stillPaired).

package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/trust"
)

// ---- Requests ----

func (n *Node) handlePing(_ context.Context, r *channel.Request) channel.Response {
	n.setReachable(r.From.Name, nil) // it reported: reachable, an old reason no longer applies
	// A service always sends "input". If it is missing, a command (`seamwalk check`, `neighbors`) only asks: then
	// everything the service there reported last stays – otherwise the edges to it would close here.
	if _, service := r.Meta["input"]; service {
		n.learnFromPing(r.From.Name, r.RemoteHost, r.Meta["port"], r.Meta["seat"])
		n.learnActive(r.Meta["active"], r.Meta["active_seq"])
		n.setCanInput(r.From.Name, r.Meta["input"] == "yes", r.Meta["input_reason"])
		n.setCanKeymap(r.From.Name, r.Meta["keymap"] == "yes")
		n.setCanCorner(r.From.Name, r.Meta["corner"] == "yes")
		n.learnNet(r.From.Name, r.Meta["mesh"])
	}
	meta := n.pingMeta(r.From.Name)
	meta["name"] = n.cfg.Name
	n.mu.Lock()
	if strings.Contains(n.drift[r.From.Name], notAdopted) {
		meta["side_refused"] = "yes" // the asker should know that its newer layout does not apply here
	}
	n.mu.Unlock()
	// Where I see the asker: it matches that with its own layout.
	if p, ok := n.store.Get(r.From.Name); ok {
		meta["side_of_you"] = string(p.Side)
		meta["side_at_you"] = string(p.There()) // where I see myself at your place (across a corner not the opposite side)
		meta["side_time"] = strconv.FormatInt(p.SideSet, 10)
		if p.SideByMap {
			meta["side_by_map"] = "yes" // the side came from a map: a locked machine does not adopt it
		}
		if p.Away {
			meta["away_at_you"] = "yes" // the transition is away (not adjacent on the map)
		}
	}
	return channel.Response{Meta: meta}
}

// pingMeta are the details in the ping to to and in the answer to to. "input=no" says that to should close its edge
// to here: it is refused, or the desktop does not let the mouse in right now (inputReady). "proto=3" names the protocol of seamwalk 0.7.
func (n *Node) pingMeta(to string) map[string]string {
	n.mu.Lock()
	active, seq := n.active, n.activeSeq
	n.mu.Unlock()
	ready, why := n.inputReady()
	takes := ready && n.vis.RefusedUntil(to).IsZero() // does this machine take the mouse from to?
	m := map[string]string{
		"proto":      "3",
		"active":     active,
		"active_seq": strconv.FormatUint(seq, 10),
		"seat":       strconv.FormatBool(n.cfg.Seat),
		"port":       strconv.Itoa(n.cfg.Port),
		"input":      map[bool]string{true: "yes", false: "no"}[takes],
		"corner":     "yes", // knows transitions across a corner (side_at_you, arrange there)
	}
	if !ready {
		m["input_reason"] = why
	}
	if n.keymaps && n.vis != nil {
		m["keymap"] = "yes" // takes the sender's keymap (wire.TKeymap)
	}
	if r := n.netReport(to); r != "" {
		m["mesh"] = r // own entry and the heard ones: the whole network (meshmap.go)
	}
	return m
}

// The counter for "who is active" has no end: it wraps, and "newer" means less than seqAhead ahead (serial-number
// arithmetic as in RFC 1982). So a neighbor cannot push it to a ceiling beyond which no change wins any more; a value
// further ahead counts as older. Exactly seqAhead apart, which RFC 1982 leaves open, neither is newer; the next real
// change counts on and resolves that.
const seqAhead = 1 << 63

// parseSeq reads a reported counter.
func parseSeq(s string) (uint64, bool) {
	seq, err := strconv.ParseUint(s, 10, 64)
	return seq, err == nil
}

// newerSeq says whether counter a is newer than b.
func newerSeq(a, b uint64) bool {
	d := a - b // wraps on purpose
	return d != 0 && d < seqAhead
}

// raiseSeq raises the counter to the sender's value if that is newer, so that the next change counts higher than
// anything it knew already.
func (n *Node) raiseSeq(seqStr string) {
	if seq, ok := parseSeq(seqStr); ok {
		n.mu.Lock()
		if newerSeq(seq, n.activeSeq) {
			n.activeSeq = seq
		}
		n.mu.Unlock()
	}
}

// learnActive takes over who is active according to a neighbor if its counter is higher than the own one. That way a
// machine that is not directly paired with the new machine (b in b–a–c) also learns where the mouse is.
func (n *Node) learnActive(name, seqStr string) {
	seq, ok := parseSeq(seqStr)
	if !ok || !trust.ValidName(name) {
		return
	}
	n.mu.Lock()
	if !newerSeq(seq, n.activeSeq) && (seq != n.activeSeq || name <= n.active) {
		n.mu.Unlock()
		return // equal counter: the larger name wins, so both sides agree
	}
	if n.cfg.Seat && name != n.cfg.Name && n.visPrev.SendingTo == "" && n.visPrev.ReceivingFrom == "" {
		// At the seat machine without a running visit the mouse is here, whatever a neighbor still believes (say after
		// unpairing and pairing again). The counter moves past the own value, so that it learns it too.
		changed := n.active != n.cfg.Name
		n.active, n.activeSeq = n.cfg.Name, seq+1
		n.mu.Unlock()
		if changed {
			n.publish()
			n.refreshEdges()
		}
		return
	}
	changed := n.active != name
	n.active, n.activeSeq = name, seq
	if name != n.cfg.Name {
		n.lastVisited = name
	}
	n.mu.Unlock()
	if changed {
		n.publish()
		if name == n.cfg.Name {
			n.refreshEdges() // the mouse is back here: a neighbor reports it with a higher counter
		}
	}
}

// learnEndpoint keeps a neighbor's address and ports current: a paired machine that reports with a valid certificate
// is reachable at its sender IP and the ports from its ping – even if the router gave it a new address.
func (n *Node) learnEndpoint(name, host, port string) {
	p, ok := n.store.Get(name)
	if !ok {
		return
	}
	q := withEndpoint(p, host, port)
	if q.Addr == p.Addr && q.Port == p.Port {
		return
	}
	if err := n.store.Update(name, func(x *trust.Peer) { x.Addr, x.Port = q.Addr, q.Port }); err != nil {
		n.log.Printf("storing the new address of %s: %v", name, err)
		return
	}
	n.log.Printf("%s is now reachable at %s", name, net.JoinHostPort(q.Addr, strconv.Itoa(q.Port)))
}

// withEndpoint returns p with sender IP host and port port, as far as both are valid.
func withEndpoint(p trust.Peer, host, port string) trust.Peer {
	if ip := net.ParseIP(host); ip != nil && !ip.IsUnspecified() {
		p.Addr = host
	}
	if v, err := strconv.Atoi(port); err == nil && v > 0 && v < 65536 {
		p.Port = v
	}
	return p
}

// learnFromPing takes over address, port and seat claim from a neighbor's ping in one write, and at most once per
// PingLearnEvery per neighbor: a neighbor that sends different details in every ping does not rewrite peers.json on
// every ping. A throttled change comes with its next ping.
func (n *Node) learnFromPing(name, host, port, seatStr string) {
	p, ok := n.store.Get(name)
	if !ok {
		return
	}
	q := withEndpoint(p, host, port)
	if seat, err := strconv.ParseBool(seatStr); err == nil {
		q.Seat = seat
	}
	if q.Addr == p.Addr && q.Port == p.Port && q.Seat == p.Seat {
		return
	}
	if !n.brakes.allow("ping", name, PingLearnEvery) {
		return
	}
	if err := n.store.Update(name, func(x *trust.Peer) { x.Addr, x.Port, x.Seat = q.Addr, q.Port, q.Seat }); err != nil {
		n.log.Printf("storing the details of %s: %v", name, err)
		return
	}
	if q.Addr != p.Addr || q.Port != p.Port {
		n.log.Printf("%s is now reachable at %s", name, net.JoinHostPort(q.Addr, strconv.Itoa(q.Port)))
	}
	if q.Seat != p.Seat {
		if msg := SeatConflict(n.cfg.Name, n.cfg.Seat, n.store.List()); q.Seat && msg != "" {
			n.log.Print(msg)
		}
		n.publish()
	}
}

// SideMismatch says in words when neighbor p sees the layout differently than this machine (self). theirView is the
// side on which p sees this machine (matching: p.There()); theirThere the side on which p sees itself here (matching:
// p.Side; empty for older versions that only know the opposite side). "" = agrees or unknown.
// peers are the neighbors here: if the side the proposal would put p on is already taken, the note names the command
// for p that takes over the view from here there.
func SideMismatch(self string, p trust.Peer, peers []trust.Peer, theirView, theirThere string) string {
	their, err := trust.ParseSide(theirView)
	if err != nil {
		return ""
	}
	mine := their.Opposite()
	if t, err := trust.ParseSide(theirThere); err == nil {
		mine = t
	}
	if their == p.There() && mine == p.Side {
		return ""
	}
	what := fmt.Sprintf("%s sees the layout differently: there %s, here %s", p.Name, sidePhrase(self, p.Name, their), sidePhrase(p.Name, self, p.Side))
	for _, q := range peers {
		if q.Name != p.Name && q.Side == mine { // taken here: p takes over the view from here
			cmd := fmt.Sprintf("seamwalk arrange %s %s", self, p.There())
			if p.There().Opposite() != p.Side {
				cmd += " --there " + string(p.Side)
			}
			return fmt.Sprintf("%s – here %s is already on side %s; match it on %s with `%s`", what, q.Name, mine, p.Name, cmd)
		}
	}
	cmd := fmt.Sprintf("seamwalk arrange %s %s", p.Name, mine)
	if mine.Opposite() != their {
		cmd += " --there " + string(their)
	}
	return fmt.Sprintf("%s – match it with `%s`", what, cmd)
}

// sidePhrase says where who is as seen from other: "a is left of b", "a is above b".
func sidePhrase(who, other string, side trust.Side) string {
	switch side {
	case trust.Top:
		return fmt.Sprintf("%s is above %s", who, other)
	case trust.Bottom:
		return fmt.Sprintf("%s is below %s", who, other)
	}
	return fmt.Sprintf("%s is %s of %s", who, side, other)
}

// wherePhrase says it as a sentence with the machine first: "a is above b".
func wherePhrase(who, other string, side trust.Side) string {
	return sidePhrase(who, other, side)
}

// noteSideDrift matches the layout with a neighbor that sees it differently (say because it was off during the
// change): the newer setting applies. If the neighbor's is newer, this machine adopts it; if the own one is newer, the
// neighbor adopts it at its next ping. Without a time (older version) it stays a note.
// refused is "yes" when the neighbor could not adopt the newer layout from here (side taken there).
// byMap: the neighbor's setting came from a map. With "arrange_locked" this machine does not adopt it, otherwise a map
// change that a third machine made while this machine was off would get around the lock.
func (n *Node) noteSideDrift(p trust.Peer, theirView, theirThere, theirTime, refused string, theirAway, byMap bool) {
	msg := SideMismatch(n.cfg.Name, p, n.store.List(), theirView, theirThere)
	at, _ := strconv.ParseInt(theirTime, 10, 64)
	locked := byMap && n.cfg.ArrangeLocked && at > p.SideSet
	lockedNote := " (" + notAdopted + ": it came from a map, and arranging from other maps is locked here)"
	if msg == "" && theirView != "" && theirAway != p.Away && at > p.SideSet {
		// Same sides, but only one sees the transition away: the newer setting applies.
		if locked {
			msg = fmt.Sprintf("%s sees the edge %s", p.Name, map[bool]string{true: "away", false: "open"}[theirAway]) + lockedNote
		} else if err := n.store.Update(p.Name, func(x *trust.Peer) { x.Away, x.SideSet, x.SideByMap = theirAway, at, byMap }); err == nil {
			n.refreshEdges()
			n.publish()
		}
	} else if msg == "" && theirView != "" && theirAway != p.Away && refused == "yes" {
		msg = fmt.Sprintf("%s could not adopt the layout from here (arranging from maps is locked there): here the edge is %s", p.Name, map[bool]string{true: "away", false: "open"}[p.Away])
	} else if locked && msg != "" {
		msg += lockedNote
	} else if msg != "" {
		their, _ := trust.ParseSide(theirView)
		mine := their.Opposite()
		if t, err := trust.ParseSide(theirThere); err == nil {
			mine = t
		}
		if at > p.SideSet {
			// SetLink checks under the file lock that no other machine is on this side here.
			err := n.store.SetLink(p.Name, mine, their, at, theirAway, byMap)
			var taken *trust.SideTakenError
			switch {
			case err == nil:
				q, _ := n.store.Get(p.Name)
				n.refreshEdges()
				n.publish()
				n.log.Printf("%s changed the layout – adopted: %s", p.Name, wherePhrase(p.Name, n.cfg.Name, q.Side))
				if n.desk != nil {
					n.desk.Notify("Layout adopted", wherePhrase(p.Name, n.cfg.Name, q.Side))
				}
				msg = ""
			case errors.As(err, &taken):
				msg += fmt.Sprintf(" (%s: here %s is already on side %s)", notAdopted, taken.Holder, mine)
			}
		} else if at != 0 && at < p.SideSet && refused != "yes" {
			msg = "" // the neighbor catches up at the next ping
		} else if refused == "yes" {
			msg = p.Name + " could not adopt the layout from here (the side is taken there or arranging from maps is locked). " + msg
		}
	}
	n.mu.Lock()
	changed := n.drift[p.Name] != msg
	if msg == "" {
		delete(n.drift, p.Name)
	} else {
		n.drift[p.Name] = msg
	}
	n.mu.Unlock()
	if changed && msg != "" {
		n.log.Print(msg)
	}
}

// learnSeat takes over whether a neighbor reports as the seat machine; the setting can change after pairing.
// That is its own claim: it opens no edge and gets it no microphone (micNode, edge.Allowed), it is only shown. If
// several report as the seat machine, it is in the log (and in `seamwalk check`).
func (n *Node) learnSeat(name, v string) {
	seat, err := strconv.ParseBool(v)
	if err != nil {
		return
	}
	p, ok := n.store.Get(name)
	if !ok || p.Seat == seat {
		return
	}
	if n.store.Update(name, func(q *trust.Peer) { q.Seat = seat }) == nil {
		if msg := SeatConflict(n.cfg.Name, n.cfg.Seat, n.store.List()); seat && msg != "" {
			n.log.Print(msg)
		}
		n.publish()
	}
}

// SeatConflict reports when more than one machine calls itself the seat machine (this one included): there is one
// seat machine. Then a setting is wrong, or a neighbor claims it. "" = no conflict.
func SeatConflict(selfName string, selfSeat bool, peers []trust.Peer) string {
	var names []string
	if selfSeat {
		names = append(names, selfName+" (this machine)")
	}
	for _, p := range peers {
		if p.Seat {
			names = append(names, p.Name)
		}
	}
	if len(names) < 2 {
		return ""
	}
	return fmt.Sprintf("several machines report as the seat machine: %s – \"seat: true\" belongs only on the machine you sit at; the microphone \"seat machine\" records only on the one that is controlling this machine right now",
		strings.Join(names, ", "))
}

// notAdopted marks a drift note whose newer layout this machine could not adopt; handlePing finds it with
// strings.Contains and then answers side_refused=yes.
const notAdopted = "not adopted"

// errNotPaired is the answer to a sender that was unpaired while its payload arrived.
var errNotPaired = errors.New("no longer paired")

// stillPaired says whether the sender of r is still paired. Handlers ask that right before their effect (setting the
// clipboard, keeping a file): once the payload is complete, DropPeer no longer closes the request.
func (n *Node) stillPaired(r *channel.Request) bool {
	p, ok := n.store.ByFingerprint(r.From.Fingerprint)
	return ok && p.Name == r.From.Name
}

func readAll(r *channel.Request, max int64) ([]byte, error) {
	if r.Length > max {
		return nil, fmt.Errorf("too large: %d bytes (limit %d)", r.Length, max)
	}
	return io.ReadAll(io.LimitReader(r.Body, max))
}
