// Forgetting, reloading and helpers for commands; shared lock.

package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/pairing"
	"github.com/datlippi/seamwalk/internal/trust"
)

// ---- Helpers for commands ----

// forget ends everything a neighbor still holds open after unpairing: waiting connections and streams in the
// channel, a visit in both directions, a recording for it, and „active“ goes back.
func (n *Node) forget(p trust.Peer, why string) {
	n.server.DropPeer(p.Fingerprint)
	if n.vis != nil {
		n.vis.Drop(p.Name, why)
	}
	n.recMu.Lock() // a recording that is just starting registers first and is then ended here
	n.dropRecording(p.Name)
	n.recMu.Unlock()
	n.dropActive(p.Name)
}

// dropRecording ends the recording a neighbor started here and deletes its file.
func (n *Node) dropRecording(who string) {
	n.mu.Lock()
	rec := n.recordings[who]
	delete(n.recordings, who)
	n.mu.Unlock()
	if rec != nil {
		rec.stop()
		os.Remove(rec.path)
		n.log.Printf("recording for %s ended and deleted", who)
	}
}

// Reload rereads the trust list (after `seamwalk pair`) and sets the edges anew.
func (n *Node) Reload() error {
	if _, err := n.syncStore(); err != nil {
		return err
	}
	if msg := SideConflict(n.store.List()); msg != "" {
		n.log.Print(msg)
	}
	n.refreshEdges()
	n.publish()
	// Ping new neighbors at once, so that the map does not show them as „off“ until the next tick.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		n.PingAll(ctx)
	}()
	return nil
}

// syncStore rereads the trust list from disk and ends everything a neighbor that disappeared meanwhile still holds open
// (forget). Returns how many disappeared. Reload and every tick of pingLoop call it.
func (n *Node) syncStore() (int, error) {
	before := n.store.List()
	if err := n.store.Reload(); err != nil {
		return 0, err
	}
	// Whoever disappeared since the last read – also through a reread on an own change (TakeGone) – loses
	// everything it still holds open.
	gone := n.store.TakeGone()
	for _, p := range before {
		if cur, ok := n.store.Get(p.Name); !ok || cur.Fingerprint != p.Fingerprint {
			gone = append(gone, p)
		}
	}
	forgotten := map[string]bool{}
	for _, p := range gone {
		if cur, ok := n.store.Get(p.Name); (!ok || cur.Fingerprint != p.Fingerprint) && !forgotten[p.Fingerprint] {
			forgotten[p.Fingerprint] = true
			n.forget(p, "unpaired")
		}
	}
	return len(forgotten), nil
}

// Neighbours returns the neighbors sorted for the map.
func (n *Node) Neighbours() []Neighbour {
	st := n.Status()
	sort.Slice(st.Neighbours, func(i, j int) bool { return st.Neighbours[i].Name < st.Neighbours[j].Name })
	return st.Neighbours
}

// MarshalStatus is a small helper for JSON lines.
func MarshalStatus(st Status) []byte {
	b, _ := json.Marshal(st)
	return b
}

// PeerFromPairing turns a successful pairing into an entry of the trust list. side is where the neighbor stands as
// seen from this machine.
func PeerFromPairing(h pairing.Hello, remoteAddr string, side trust.Side) trust.Peer {
	return trust.Peer{
		Name: h.Name, Fingerprint: h.Fingerprint,
		Addr: remoteAddr, Port: h.Port, Side: side, Seat: h.Seat, SideSet: time.Now().UnixMilli(),
	}
}

// ---- Shared lock ----

// LockOthers tells all neighbors: lock. Called when this machine locks itself (say from hypridle).
// Returns who locked and who was unreachable.
func (n *Node) LockOthers(ctx context.Context) (locked, failed []string) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, p := range n.store.List() {
		wg.Add(1)
		go func(p trust.Peer) {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			_, _, err := n.client.Call(cctx, p, "lock", nil, nil, 0, 1<<10)
			mu.Lock()
			if err != nil {
				failed = append(failed, p.Name)
				n.log.Printf("locking %s: %v", p.Name, err)
			} else {
				locked = append(locked, p.Name)
			}
			mu.Unlock()
		}(p)
	}
	wg.Wait()
	sort.Strings(locked)
	sort.Strings(failed)
	return locked, failed
}

func (n *Node) handleLock(ctx context.Context, r *channel.Request) channel.Response {
	if !n.cfg.SharedLock {
		return channel.Response{Err: errors.New("shared lock is turned off here")}
	}
	if n.desk == nil || n.desk.Lock == nil {
		return channel.Response{Err: errors.New("there is no lock command here")}
	}
	if !n.brakes.allow("lock", r.From.Name, LockEvery) { // a flood of „lock“ does not start the lock command every time
		return channel.Response{Err: fmt.Errorf("just locked at the request of %s – at most once per %v", r.From.Name, LockEvery)}
	}
	n.log.Printf("locked at the request of %s", r.From.Name)
	if err := n.desk.Lock(ctx); err != nil {
		return channel.Response{Err: fmt.Errorf("lock: %w", err)}
	}
	return channel.Response{}
}
