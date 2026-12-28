// Package node is the service of one machine (`seamwalk daemon`): it takes requests from paired machines over its
// own channel, watches the clipboard, runs dictation, sets the edge strips for the mouse and reports the state to
// the display and the commands.
//
// Who is "active" right now (has the mouse) the service learns from the visit controller (internal/visit): when the
// pointer crosses an edge, the neighbor is active; the receiver tells the other neighbors, and when the mouse comes
// back, the sender tells everyone.
package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/clip"
	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/desktop"
	"github.com/datlippi/seamwalk/internal/dictation"
	"github.com/datlippi/seamwalk/internal/discovery"
	"github.com/datlippi/seamwalk/internal/edge"
	"github.com/datlippi/seamwalk/internal/identity"
	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/mesh"
	"github.com/datlippi/seamwalk/internal/trust"
	"github.com/datlippi/seamwalk/internal/ui"
	"github.com/datlippi/seamwalk/internal/visit"
)

// Options build a node.
type Options struct {
	Cfg   config.Config
	ID    *identity.Identity
	Store *trust.Store
	Desk  *desktop.Desktop
	// Input captures mouse and keyboard and injects them; nil = this machine is only controlled (or has no supported
	// desktop) and cannot pass the mouse on.
	Input input.Backend
	// ReleaseKey is the brake key (evdev code), 0 = none.
	ReleaseKey uint32
	ReleaseEsc bool // three Esc as a second emergency brake
	// Backend for dictation on this machine; nil = none (BackendErr says why).
	Backend    dictation.Backend
	BackendErr error
	Log        *log.Logger
	TempDir    string
	// Resolve looks for paired machines on the network (mDNS or Tailscale) when a neighbor does not answer after
	// several pings. nil = no new search.
	Resolve func(context.Context) ([]discovery.Found, error)
}

// Node is a running service.
type Node struct {
	// firstPing is closed by pingLoop after the first round; tests wait for it so that this round does not run later
	// beside their own PingAll calls.
	firstPing chan struct{}
	cfg       config.Config
	id        *identity.Identity
	store     *trust.Store
	desk      *desktop.Desktop
	vis       *visit.Controller
	keymaps   bool          // the input backend can take the sender's keymap
	readier   input.Readier // nil: the input backend is always ready
	backend   dictation.Backend
	backErr   error
	log       *log.Logger
	tmp       string

	resolve     func(context.Context) ([]discovery.Found, error)
	visPrev     visit.State       // last reported visit state
	activeSeq   uint64            // counter for "who is active": the higher one wins, regardless of clocks
	lastVisited string            // the neighbor the mouse was at last (target for `send` without --to)
	misses      map[string]int    // missed pings in a row per neighbor
	drift       map[string]string // neighbor → note when it sees the layout differently

	maxRecord time.Duration // recording limit, 0 = dictation.MaxRecording (tests set less)
	pingEvery time.Duration // pace of pingLoop (PingEvery; tests set it shorter before Run)
	brakes    *brakes       // rate limits per neighbor and throttled log lines (brakes.go)
	layoutMu  sync.Mutex    // one map after the other: two drags at once planned on the same old view
	net       *mesh.View    // the whole network: entries that other machines report in the ping (meshmap.go)
	netStamp  int64         // last stamp of the own entry (Unix milliseconds, always rising)
	netKick   chan struct{} // a visible change in the network: pingLoop pings at once (at most every netKickEvery)

	client *channel.Client
	server *channel.Server
	clip   *clip.Sync
	edge   *edge.Mode

	mu         sync.Mutex
	active     string
	dict       dictState
	online     map[string]bool
	why        map[string]string // reason why a neighbor is unreachable
	canInput   map[string]bool   // neighbor reports in the ping that it can receive the mouse
	noMouse    map[string]string // otherwise why not, in its words
	canKeymap  map[string]bool   // neighbor reports in the ping that it takes the sender's keymap
	canCorner  map[string]bool   // neighbor reports in the ping that it knows transitions across a corner (corner=yes)
	subs       map[chan Status]struct{}
	recordings map[string]*recording
	recMu      sync.Mutex // makes checking, starting and recording a neighbor's recording one step

	transcribeIn  chan struct{}   // places for transcriptions from neighbors: one runs, TranscribeQueue wait
	transcribeRun chan struct{}   // one transcription at a time, own ones and those of neighbors
	transcribeMu  sync.Mutex      // makes checking and taking a place in transcribeIn one step
	transcribeBy  map[string]bool // neighbors that hold a place in transcribeIn right now (at most one per neighbor)

	diskMu   sync.Mutex             // makes checking and reserving an incoming file one step
	incoming map[*incomingFile]bool // running file transfers to here
	clipSent int
	clipRecv int
}

// privateTempDir is the folder for recordings: readable only by this user (0700), not the shared /tmp.
// Recording programs create their file with their own permissions; the folder still keeps it private. Leftovers of an
// aborted run are deleted at start, and so are the cache folders seamwalk 0.6 used for recordings and uploads
// (oldCacheDirs).
func privateTempDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("folder for recordings: %w", err)
	}
	for _, old := range oldCacheDirs {
		os.RemoveAll(filepath.Join(base, "seamwalk", old))
	}
	d := filepath.Join(base, "seamwalk", "recordings")
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(d, 0o700); err != nil {
		return "", err
	}
	old, _ := filepath.Glob(filepath.Join(d, "seamwalk-*.wav"))
	for _, f := range old {
		os.Remove(f)
	}
	return d, nil
}

// oldCacheDirs are the folders in ~/.cache/seamwalk of seamwalk 0.6 and older; their content is never used again.
var oldCacheDirs = []string{
	"aufnahme",    // german-ok: 0.6 cache folder names
	"hochgeladen", // german-ok: 0.6 cache folder names
}

type recording struct {
	path string
	stop func() error
}

type dictState struct {
	phase    string // ready, recording, transcribing
	micNode  string
	stopSelf func() error
	path     string
}

// Dictation phases.
const (
	DictReady        = "ready"
	DictRecording    = "recording"
	DictTranscribing = "transcribing"
)

// New builds a node and registers all requests.
func New(o Options) (*Node, error) {
	if o.Log == nil {
		o.Log = log.New(io.Discard, "", 0)
	}
	if o.TempDir == "" {
		d, err := privateTempDir()
		if err != nil {
			return nil, err
		}
		o.TempDir = d
	}
	m, err := edge.NewMode(o.Cfg.Edge)
	if err != nil {
		return nil, err
	}
	n := &Node{
		firstPing: make(chan struct{}),
		cfg:       o.Cfg, id: o.ID, store: o.Store, desk: o.Desk,
		backend: o.Backend, backErr: o.BackendErr, log: o.Log, tmp: o.TempDir,
		client:  channel.NewClient(o.ID, o.Store),
		server:  channel.NewServer(o.ID, o.Store),
		clip:    clip.New(o.Cfg.ClipMaxBytes, nil),
		edge:    m,
		active:  o.Cfg.Name,
		dict:    dictState{phase: DictReady},
		resolve: o.Resolve, misses: map[string]int{}, drift: map[string]string{},
		online: map[string]bool{}, why: map[string]string{}, canInput: map[string]bool{}, noMouse: map[string]string{}, canKeymap: map[string]bool{}, canCorner: map[string]bool{}, subs: map[chan Status]struct{}{}, recordings: map[string]*recording{},
		transcribeIn: make(chan struct{}, 1+TranscribeQueue), transcribeRun: make(chan struct{}, 1), transcribeBy: map[string]bool{},
		incoming:  map[*incomingFile]bool{},
		pingEvery: PingEvery, brakes: newBrakes(),
		net:     mesh.NewView(o.Cfg.Name),
		netKick: make(chan struct{}, 1),
	}
	n.net.SetDirect(func(name string) bool { _, ok := n.store.Get(name); return ok })
	if o.Cfg.Seat {
		n.activeSeq = 1 // the seat machine counts as active at the start; the others learn it at the first ping
	}
	if o.Input != nil {
		_, n.keymaps = o.Input.(input.Keymapper)
		n.readier, _ = o.Input.(input.Readier)
		n.vis = visit.New(visit.Config{
			Backend:    o.Input,
			Neighbors:  n.neighborSides,
			Allowed:    n.sideOpen,
			Dial:       n.dialInput,
			Log:        func(f string, a ...any) { n.log.Printf(f, a...) },
			Notify:     n.onVisit,
			ReleaseKey: o.ReleaseKey,
			ReleaseEsc: o.ReleaseEsc,
			SendKeymap: n.takesKeymap,
		})
		n.server.HandleStream("input", func(ctx context.Context, from trust.Peer, _ map[string]string, conn net.Conn) {
			// Away means closed in both directions: a neighbor with an older seamwalk does not know "away" and keeps
			// its edge open; its mouse still does not get in here.
			if p, ok := n.store.Get(from.Name); ok && p.Away {
				conn.Close()
				n.log.Printf("visit from %s refused: it is away (edge closed)", from.Name)
				return
			}
			// The ping said input=no, but the neighbor may not have heard it yet.
			if ok, why := n.inputReady(); !ok {
				conn.Close()
				n.log.Printf("visit from %s refused: %s", from.Name, why)
				return
			}
			n.vis.Accept(ctx, from.Name, conn)
		})
	}
	n.server.Rejected = n.logRejected
	n.server.Handle("ping", n.handlePing)
	n.server.Handle("clipboard", n.handleClip)
	n.server.Handle("file", n.handleFile)
	n.server.Handle("transcribe", n.handleTranscribe)
	n.server.Handle("record", n.handleRecord)
	n.server.Handle("active", n.handleActive)
	n.server.Handle("arrange", n.handleArrange)
	n.server.Handle("lock", n.handleLock)
	n.server.Handle("farewell", n.handleFarewell)
	n.server.Handle("mesh-order", n.handleOrder)
	return n, nil
}

// Name returns the machine name.
func (n *Node) Name() string { return n.cfg.Name }

// Store returns the trust list.
func (n *Node) Store() *trust.Store { return n.store }

// Run serves the own channel on ln and watches the clipboard until ctx ends.
func (n *Node) Run(ctx context.Context, ln net.Listener) error {
	// Before the first receipt: part files of an aborted run never got finished.
	if k := RemoveStaleParts(n.cfg.DownloadDir()); k > 0 {
		n.log.Printf("%d incomplete files of an earlier run deleted", k)
	}
	errc := make(chan error, 1)
	go func() { errc <- n.server.Serve(ctx, ln) }()
	if n.cfg.ClipSync && n.desk != nil && n.desk.Clipboard != nil {
		go func() {
			// What is already in the clipboard before the start is not sent, even if the desktop reports it once as
			// "new" at the start.
			if it, err := n.desk.Clipboard.Read(ctx, n.cfg.ClipMaxBytes); err == nil {
				n.clip.Baseline(it)
			}
			err := n.desk.Clipboard.Watch(ctx, n.cfg.ClipMaxBytes, func() { n.onLocalClipboard(ctx) })
			if err != nil && ctx.Err() == nil {
				n.log.Printf("watching the clipboard: %v", err)
			}
		}()
	}
	if n.vis != nil {
		go n.watchReady(ctx)
		go func() {
			if err := n.vis.Run(ctx); err != nil && ctx.Err() == nil {
				n.log.Printf("input: %v", err)
				// Without the input core, passing the mouse is dead: end the service, systemd restarts it.
				select {
				case errc <- fmt.Errorf("input ended: %w", err):
				default:
				}
			}
		}()
	}
	go n.pingLoop(ctx)
	select {
	case <-ctx.Done():
		return nil
	case err := <-errc:
		return err
	}
}

// PingEvery is the pace at which the service pings all neighbors and rereads the trust list from disk.
const PingEvery = 15 * time.Second

// pingLoop rereads the trust list on every tick (syncStore): if a command unpaired a neighbor and its `reload` did not
// arrive, the neighbor loses access here at the latest. Then it pings all neighbors.
func (n *Node) pingLoop(ctx context.Context) {
	t := time.NewTicker(n.pingEvery)
	defer t.Stop()
	first := true
	for {
		if gone, err := n.syncStore(); err != nil {
			n.log.Printf("rereading the trust list: %v", err)
		} else if gone > 0 {
			n.publish()
		}
		n.PingAll(ctx)
		if n.net.Expire() {
			n.publish()
		}
		n.refreshEdges()
		if first {
			close(n.firstPing)
			first = false
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-n.netKick:
			// The network changed visibly: pass it on at once, so that a change reaches all machines within seconds
			// instead of after PingEvery per station. The pause combines several reports.
			select {
			case <-ctx.Done():
				return
			case <-time.After(netKickEvery):
			}
		}
	}
}

// netKickEvery is the shortest gap between two ping rounds that a change in the network triggers.
const netKickEvery = 700 * time.Millisecond

// kickNet triggers a ping round without waiting.
func (n *Node) kickNet() {
	select {
	case n.netKick <- struct{}{}:
	default:
	}
}

// PingAll pings all neighbors and notes who is reachable. Returns the response times.
func (n *Node) PingAll(ctx context.Context) map[string]time.Duration {
	res := map[string]time.Duration{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, p := range n.store.List() {
		wg.Add(1)
		go func(p trust.Peer) {
			defer wg.Done()
			d, err := n.pingPeer(ctx, p)
			mu.Lock()
			if err == nil {
				res[p.Name] = d
			}
			mu.Unlock()
		}(p)
	}
	wg.Wait()
	n.resetActiveIfLost()
	return res
}

// pingPeer pings a neighbor, takes over its details and notes whether it is reachable. Returns the response time.
func (n *Node) pingPeer(ctx context.Context, p trust.Peer) (time.Duration, error) {
	start := time.Now()
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	hdr, _, err := n.client.Call(cctx, p, "ping", n.pingMeta(p.Name), nil, 0, 1<<10)
	cancel()
	d := time.Since(start)
	if err == nil {
		n.learnSeat(p.Name, hdr.Meta["seat"])
		n.learnActive(hdr.Meta["active"], hdr.Meta["active_seq"])
		n.noteSideDrift(p, hdr.Meta["side_of_you"], hdr.Meta["side_at_you"], hdr.Meta["side_time"], hdr.Meta["side_refused"], hdr.Meta["away_at_you"] == "yes", hdr.Meta["side_by_map"] == "yes")
		n.learnNet(p.Name, hdr.Meta["mesh"])
		n.setCanCorner(p.Name, hdr.Meta["corner"] == "yes")
		n.setCanInput(p.Name, hdr.Meta["input"] == "yes", hdr.Meta["input_reason"])
		n.setCanKeymap(p.Name, hdr.Meta["keymap"] == "yes")
	}
	n.setReachable(p.Name, err)
	n.noteMiss(ctx, p, err != nil)
	return d, err
}

// noteMiss counts missed pings. After three in a row (and then every three) the service looks for the neighbor on the
// network under its name again: if both machines got a new address, neither knows the way to the other, and a ping
// can no longer fill it in. Only a find that answers a ping with the stored fingerprint is stored (probeFound); fake
// mDNS entries under the same name do not push the real one aside.
func (n *Node) noteMiss(ctx context.Context, p trust.Peer, missed bool) {
	n.mu.Lock()
	if !missed {
		delete(n.misses, p.Name)
		n.mu.Unlock()
		return
	}
	n.misses[p.Name]++
	count := n.misses[p.Name]
	n.mu.Unlock()
	if n.resolve == nil || count < 3 || count%3 != 0 {
		return
	}
	rctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	found, err := n.resolve(rctx)
	if err != nil {
		n.log.Printf("looking for %s on the network: %v", p.Name, err)
		return
	}
	pctx, pcancel := context.WithTimeout(ctx, probeTimeout) // own deadline: the search must not use up the probes
	defer pcancel()
	addr, port, ok := n.probeFound(pctx, p, found)
	if !ok {
		return
	}
	n.log.Printf("%s no longer answers at %s, found on the network at %s", p.Name, p.Addr, addr)
	n.learnEndpoint(p.Name, addr, port)
}

// maxProbes is the number of finds per name that noteMiss checks at most; probeTimeout the deadline for all probes.
const (
	maxProbes    = 16
	probeTimeout = 3 * time.Second
)

// probeFound pings all finds under the name of p (an address other than the stored one, at most maxProbes) at once and
// returns the address of the first that answers with the stored fingerprint, along with the port from its answer.
// Whoever puts a fake entry on the network fails at the handshake and does not hold up the real one.
func (n *Node) probeFound(ctx context.Context, p trust.Peer, found []discovery.Found) (addr, port string, ok bool) {
	seen := map[string]bool{p.Addr: true}
	var cands []string
	for _, f := range found {
		if f.Name == p.Name && f.Addr != "" && !seen[f.Addr] && len(cands) < maxProbes {
			seen[f.Addr] = true
			cands = append(cands, f.Addr)
		}
	}
	if len(cands) == 0 {
		return "", "", false
	}
	type hit struct{ addr, port string }
	hits := make(chan hit, len(cands))
	pctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	for _, a := range cands {
		wg.Add(1)
		go func() {
			defer wg.Done()
			hdr, _, err := n.client.CallAt(pctx, p, a, "ping", n.pingMeta(p.Name), nil, 0, 1<<10)
			if err != nil {
				return
			}
			port := hdr.Meta["port"]
			if v, err := strconv.Atoi(port); err != nil || v <= 0 || v >= 65536 {
				port = strconv.Itoa(p.Port)
			}
			hits <- hit{a, port}
		}()
	}
	go func() { wg.Wait(); close(hits) }()
	h, ok := <-hits
	return h.addr, h.port, ok
}

// looksOff says whether a neighbor missed two pings in a row.
func (n *Node) looksOff(name string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.misses[name] >= 2
}

// resetActiveIfLost takes "who has the mouse" back when the neighbor reported as active missed two pings in a row: a
// closed laptop no longer has the mouse. A machine this one is not paired with stays unjudged; its neighbors tell it
// through the counter in the ping.
func (n *Node) resetActiveIfLost() {
	n.mu.Lock()
	active := n.active
	gone := active != "" && active != n.cfg.Name && n.misses[active] >= 2
	n.mu.Unlock()
	if gone {
		n.dropActive(active)
	}
}

// dropActive gives the mouse back to the seat machine (otherwise to this machine) if name has it right now. The raised
// counter carries that to the others through the pings.
func (n *Node) dropActive(name string) {
	n.mu.Lock()
	active := n.active
	n.mu.Unlock()
	if active != name || name == n.cfg.Name {
		return
	}
	back := n.cfg.Name
	if !n.cfg.Seat {
		for _, p := range n.store.List() {
			n.mu.Lock()
			alive := n.misses[p.Name] < 2
			n.mu.Unlock()
			if p.Seat && p.Name != name && alive {
				back = p.Name
				break
			}
		}
	}
	n.log.Printf("%s no longer has the mouse (unreachable or unpaired) – back to %s", name, back)
	n.setActive(back)
	n.mu.Lock()
	if n.lastVisited == name {
		n.lastVisited = ""
	}
	n.mu.Unlock()
	n.refreshEdges()
}

// maxReason is how much of a reason in a neighbor's words is shown.
const maxReason = 120

// setCanInput notes whether the neighbor can receive the mouse; only then does the edge to it open. why is its reason
// if not; one older than 0.8 sends none.
func (n *Node) setCanInput(name string, can bool, why string) {
	if why = ui.Clean(why); can {
		why = ""
	} else if r := []rune(why); len(r) > maxReason {
		why = string(r[:maxReason-1]) + "…"
	}
	n.mu.Lock()
	changed, news := n.canInput[name] != can, n.noMouse[name] != why
	n.canInput[name], n.noMouse[name] = can, why
	n.mu.Unlock()
	if changed {
		n.refreshEdges()
	}
	if news {
		n.publish()
	}
}

// setCanKeymap notes whether the neighbor takes the sender's keymap.
func (n *Node) setCanKeymap(name string, can bool) {
	n.mu.Lock()
	n.canKeymap[name] = can
	n.mu.Unlock()
}

// setCanCorner notes whether the neighbor knows transitions across a corner.
func (n *Node) setCanCorner(name string, can bool) {
	n.mu.Lock()
	n.canCorner[name] = can
	n.mu.Unlock()
}

func (n *Node) takesCorner(name string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.canCorner[name]
}

// takesKeymap tells the visit whether it may send the keymap along.
func (n *Node) takesKeymap(name string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.canKeymap[name]
}

// setReachable records reachability and reason after a call. A refusal by the neighbor (RemoteError) means: it is
// there; only connection errors make it unreachable. A neighbor that runs seamwalk 0.6 or older answers in the old
// header format (channel.OldPeerError, not a RemoteError): it counts as offline, so its edge stays closed, and Reason
// names the version.
func (n *Node) setReachable(name string, err error) {
	var refused *channel.RemoteError
	if errors.As(err, &refused) {
		err = nil
	}
	n.mu.Lock()
	old := n.why[name]
	if err != nil {
		n.why[name] = Reason(err)
	} else {
		delete(n.why, name)
	}
	changed := old != n.why[name]
	n.mu.Unlock()
	n.setOnline(name, err == nil)
	if changed {
		n.publish()
	}
}

func (n *Node) setOnline(name string, on bool) {
	n.mu.Lock()
	changed := n.online[name] != on
	n.online[name] = on
	n.mu.Unlock()
	if changed {
		n.publish()
		n.refreshEdges() // the edge to this neighbor opens or closes with its reachability
	}
}
