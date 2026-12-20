// Zwischenablage teilen. Eine empfangene Zwischenablage wirkt nur, wenn der Absender nach dem Lesen der Nutzdaten
// noch gekoppelt ist (stillPaired), und nur in einem Typ, den auch der Absender wählen würde (desktop.Transferable:
// Text und Bilder, keine Dateilisten). Gelesen wird die eigene höchstens bis zwischenablage_max_bytes.

package node

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/clip"
	"github.com/datlippi/seamwalk/internal/desktop"
	"github.com/datlippi/seamwalk/internal/trust"
	"github.com/datlippi/seamwalk/internal/ui"
)

// ---- Zwischenablage ----

func (n *Node) onLocalClipboard(ctx context.Context) {
	it, err := n.desk.Clipboard.Read(ctx, n.cfg.ClipMaxBytes)
	if errors.Is(err, desktop.ErrTooBig) {
		n.log.Printf("Zwischenablage: %v", err)
		n.desk.Notify("seamwalk", err.Error())
		return
	}
	if err != nil {
		return
	}
	send, reason, err := n.clip.Local(it)
	if err != nil {
		n.log.Printf("Zwischenablage: %v", err)
		n.desk.Notify("seamwalk", err.Error())
		return
	}
	if !send {
		if reason == clip.ReasonEcho {
			n.log.Printf("Zwischenablage: %s, nicht zurückgeschickt", reason)
		}
		return
	}
	n.broadcastClip(ctx, it)
}

func (n *Node) broadcastClip(ctx context.Context, it desktop.Item) {
	var wg sync.WaitGroup
	for _, p := range n.store.List() {
		wg.Add(1)
		go func(p trust.Peer) {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			_, _, err := n.client.Call(cctx, p, "zwischenablage", map[string]string{"typ": it.Mime},
				strings.NewReader(string(it.Data)), int64(len(it.Data)), 1<<10)
			if err != nil {
				n.log.Printf("Zwischenablage an %s: %v", p.Name, err)
				n.setOnline(p.Name, false)
				return
			}
			n.mu.Lock()
			n.clipSent++
			n.mu.Unlock()
		}(p)
	}
	wg.Wait()
	n.publish()
}

func (n *Node) handleClip(ctx context.Context, r *channel.Request) channel.Response {
	if n.desk == nil || n.desk.Clipboard == nil || !n.cfg.ClipSync {
		return channel.Response{Err: errors.New("Zwischenablage ist hier ausgeschaltet")}
	}
	data, err := readAll(r, n.cfg.ClipMaxBytes)
	if err != nil {
		return channel.Response{Err: err}
	}
	it := desktop.Item{Mime: r.Meta["typ"], Data: data}
	if it.Mime == "" {
		return channel.Response{Err: errors.New("Typ fehlt")}
	}
	if !desktop.Transferable(it.Mime) {
		return channel.Response{Err: fmt.Errorf("Typ %q wird nicht angenommen (nur Text und Bilder)", ui.Clean(it.Mime))}
	}
	if !n.stillPaired(r) { // entkoppelt, während die Nutzdaten kamen
		return channel.Response{Err: errNotPaired}
	}
	if _, err := n.clip.Remote(it); err != nil {
		return channel.Response{Err: err}
	}
	if err := n.desk.Clipboard.Write(ctx, it); err != nil {
		return channel.Response{Err: fmt.Errorf("Zwischenablage schreiben: %w", err)}
	}
	n.mu.Lock()
	n.clipRecv++
	n.mu.Unlock()
	n.publish()
	return channel.Response{}
}
