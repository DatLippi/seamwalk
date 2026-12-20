// Vergessen, Neuladen und Hilfen für Befehle; gemeinsame Sperre.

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

// ---- Hilfen für Befehle ----

// forget beendet alles, was ein Nachbar nach dem Entkoppeln noch offen hat: wartende Verbindungen und Ströme im
// Kanal, einen Besuch in beide Richtungen, eine Aufnahme für ihn, und „aktiv“ geht zurück.
func (n *Node) forget(p trust.Peer, why string) {
	n.server.DropPeer(p.Fingerprint)
	if n.vis != nil {
		n.vis.Drop(p.Name, why)
	}
	n.recMu.Lock() // eine gerade startende Aufnahme trägt sich erst ein und wird dann hier beendet
	n.dropRecording(p.Name)
	n.recMu.Unlock()
	n.dropActive(p.Name)
}

// dropRecording beendet die Aufnahme, die ein Nachbar hier gestartet hat, und löscht ihre Datei.
func (n *Node) dropRecording(who string) {
	n.mu.Lock()
	rec := n.recordings[who]
	delete(n.recordings, who)
	n.mu.Unlock()
	if rec != nil {
		rec.stop()
		os.Remove(rec.path)
		n.log.Printf("Aufnahme für %s beendet und gelöscht", who)
	}
}

// Reload liest die Vertrauensliste neu (nach `seamwalk koppeln`) und setzt die Kanten neu.
func (n *Node) Reload() error {
	if _, err := n.syncStore(); err != nil {
		return err
	}
	if msg := SideConflict(n.store.List()); msg != "" {
		n.log.Print(msg)
	}
	n.refreshEdges()
	n.publish()
	// Neue Nachbarn gleich anpingen, damit die Karte sie nicht bis zum nächsten Takt als „aus“ zeigt.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		n.PingAll(ctx)
	}()
	return nil
}

// syncStore liest die Vertrauensliste von der Platte neu und beendet alles, was ein dabei verschwundener Nachbar noch
// offen hat (forget). Liefert, wie viele verschwunden sind. Reload und jeder Takt von pingLoop rufen es auf.
func (n *Node) syncStore() (int, error) {
	before := n.store.List()
	if err := n.store.Reload(); err != nil {
		return 0, err
	}
	// Wer seit dem letzten Lesen verschwunden ist – auch über ein Neulesen bei einer eigenen Änderung (TakeGone) –,
	// verliert alles, was er noch offen hat.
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
			n.forget(p, "entkoppelt")
		}
	}
	return len(forgotten), nil
}

// Neighbours liefert die Nachbarn sortiert nach Seite für die Karte.
func (n *Node) Neighbours() []Neighbour {
	st := n.Status()
	sort.Slice(st.Neighbours, func(i, j int) bool { return st.Neighbours[i].Name < st.Neighbours[j].Name })
	return st.Neighbours
}

// MarshalStatus ist eine kleine Hilfe für JSON-Zeilen.
func MarshalStatus(st Status) []byte {
	b, _ := json.Marshal(st)
	return b
}

// PeerFromPairing macht aus einer gelungenen Kopplung einen Eintrag der Vertrauensliste. side ist die Lage des
// Nachbarn aus Sicht dieses Rechners.
func PeerFromPairing(h pairing.Hello, remoteAddr string, side trust.Side) trust.Peer {
	return trust.Peer{
		Name: h.Name, Fingerprint: h.Fingerprint,
		Addr: remoteAddr, Port: h.Port, Side: side, Seat: h.Seat, SideSet: time.Now().UnixMilli(),
	}
}

// ---- Sperre gemeinsam ----

// LockOthers sagt allen Nachbarn: sperren. Aufgerufen, wenn dieser Rechner sich sperrt (z. B. aus hypridle).
// Liefert, wer gesperrt hat und wer nicht erreichbar war.
func (n *Node) LockOthers(ctx context.Context) (locked, failed []string) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, p := range n.store.List() {
		wg.Add(1)
		go func(p trust.Peer) {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			_, _, err := n.client.Call(cctx, p, "sperren", nil, nil, 0, 1<<10)
			mu.Lock()
			if err != nil {
				failed = append(failed, p.Name)
				n.log.Printf("sperren auf %s: %v", p.Name, err)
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
		return channel.Response{Err: errors.New("Sperre gemeinsam ist hier ausgeschaltet")}
	}
	if n.desk == nil || n.desk.Lock == nil {
		return channel.Response{Err: errors.New("hier gibt es keinen Sperr-Befehl")}
	}
	if !n.brakes.allow("sperren", r.From.Name, LockEvery) { // eine Flut von „sperren“ startet den Sperr-Befehl nicht jedes Mal
		return channel.Response{Err: fmt.Errorf("gerade erst auf Wunsch von %s gesperrt – höchstens einmal in %v", r.From.Name, LockEvery)}
	}
	n.log.Printf("gesperrt auf Wunsch von %s", r.From.Name)
	if err := n.desk.Lock(ctx); err != nil {
		return channel.Response{Err: fmt.Errorf("sperren: %w", err)}
	}
	return channel.Response{}
}
