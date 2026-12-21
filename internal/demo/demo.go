// Package demo starts two seamwalk nodes on this machine and runs through the whole way once: pairing, setting the
// edges, clipboard there and back, sending a file, dictation, crossing over with the pointer at the edge and back,
// and a foreign machine that is refused. Both nodes have a fake desktop and a fake input backend: nothing about the
// mouse, keyboard, mic or clipboard of this machine changes.
//
// The same run is the end-to-end test (demo_test.go) and `seamwalk demo`.
package demo

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/desktop"
	"github.com/datlippi/seamwalk/internal/dictation"
	"github.com/datlippi/seamwalk/internal/identity"
	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/node"
	"github.com/datlippi/seamwalk/internal/pairing"
	"github.com/datlippi/seamwalk/internal/trust"
	"github.com/datlippi/seamwalk/internal/ui"
)

// Local is one node of the demo.
type Local struct {
	Name  string
	Dir   string
	Cfg   config.Config
	ID    *identity.Identity
	Store *trust.Store
	Desk  *desktop.Fake
	Input *input.Fake
	Node  *node.Node
	Port  int
	ln    net.Listener
}

func newLocal(base, name string, seat bool) (*Local, error) {
	dir := filepath.Join(base, name)
	id, err := identity.LoadOrCreate(dir, name)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	cfg := config.Default(name)
	cfg.Port = ln.Addr().(*net.TCPAddr).Port
	cfg.Seat = seat
	cfg.Desktop = "fake"
	cfg.Downloads = filepath.Join(dir, "Downloads", "seamwalk")
	cfg.Dictation.Backend = "fake"
	return &Local{
		Name: name, Dir: dir, Cfg: cfg, ID: id, Store: trust.Memory(),
		Desk: desktop.NewFake(name), Input: input.NewFake(), Port: cfg.Port, ln: ln,
	}, nil
}

func (l *Local) start(ctx context.Context, backend dictation.Backend) error {
	n, err := node.New(node.Options{
		Cfg: l.Cfg, ID: l.ID, Store: l.Store, Desk: l.Desk.Desktop(),
		Input:   l.Input,
		Backend: backend, BackendErr: errors.New("no backend set"), TempDir: l.Dir,
	})
	if err != nil {
		return err
	}
	l.Node = n
	go n.Run(ctx, l.ln)
	return nil
}

// Pair are the two nodes: A is the seat machine and transcribes, B is left of A.
type Pair struct {
	A, B *Local
	Code string
}

// Step is one step of the demo.
type Step struct {
	Title string
	Took  time.Duration
	Lines []string
	Err   error
}

// Report collects the steps.
type Report struct {
	Steps []Step
	Total time.Duration
}

// Failed returns the number of failed steps.
func (r Report) Failed() int {
	n := 0
	for _, s := range r.Steps {
		if s.Err != nil {
			n++
		}
	}
	return n
}

// Run runs through everything. out gets every step as soon as it is done (may be nil).
func Run(ctx context.Context, base string, out io.Writer) (Report, *Pair, error) {
	if out == nil {
		out = io.Discard
	}
	var rep Report
	start := time.Now()
	step := func(title string, f func() ([]string, error)) error {
		t0 := time.Now()
		lines, err := f()
		s := Step{Title: title, Took: time.Since(t0), Lines: lines, Err: err}
		rep.Steps = append(rep.Steps, s)
		printStep(out, s)
		return err
	}

	a, err := newLocal(base, "machine-a", true)
	if err != nil {
		return rep, nil, err
	}
	b, err := newLocal(base, "machine-b", false)
	if err != nil {
		return rep, nil, err
	}
	a.Cfg.Dictation.Server = ""     // A transcribes itself
	b.Cfg.Dictation.Server = a.Name // B sends recordings to A
	b.Cfg.Dictation.Mic = config.MicTarget
	p := &Pair{A: a, B: b}

	// 1. Pairing
	err = step("Pairing with a 6-digit code", func() ([]string, error) {
		sess, err := pairing.NewSession(nil)
		if err != nil {
			return nil, err
		}
		p.Code = sess.Code()
		pl, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		type res struct {
			r   *pairing.Result
			err error
		}
		done := make(chan res, 1)
		helloA := pairing.Hello{Name: a.Name, Fingerprint: a.ID.Fingerprint, Port: a.Port, Seat: true, Cert: &a.ID.Cert}
		go func() {
			r, err := pairing.Serve(ctx, pl, sess, helloA, nil)
			done <- res{r, err}
		}()
		helloB := pairing.Hello{Name: b.Name, Fingerprint: b.ID.Fingerprint, Port: b.Port, Side: string(trust.Right), Cert: &b.ID.Cert}
		rb, err := pairing.Join(ctx, pl.Addr().String(), p.Code, helloB)
		if err != nil {
			return nil, err
		}
		ra := <-done
		if ra.err != nil {
			return nil, ra.err
		}
		// A is right of B; so B is left of A.
		side, _ := trust.ParseSide(ra.r.Peer.Side)
		if err := a.Store.Add(node.PeerFromPairing(ra.r.Peer, ra.r.RemoteAddr, side.Opposite())); err != nil {
			return nil, err
		}
		if err := b.Store.Add(node.PeerFromPairing(rb.Peer, rb.RemoteAddr, side)); err != nil {
			return nil, err
		}
		return []string{
			"code " + p.Code[:3] + " " + p.Code[3:] + " on " + a.Name + ", typed on " + b.Name,
			"fingerprints exchanged: " + short(a.ID.Fingerprint) + " ⇄ " + short(b.ID.Fingerprint),
		}, nil
	})
	if err != nil {
		return rep, p, err
	}
	if err := a.start(ctx, dictation.Fake{}); err != nil {
		return rep, p, err
	}
	if err := b.start(ctx, nil); err != nil {
		return rep, p, err
	}

	if err := waitFor(ctx, 2*time.Second, func() bool { return a.Desk.Watching() > 0 && b.Desk.Watching() > 0 }); err != nil {
		return rep, p, errors.New("the services do not watch the clipboard")
	}

	// 2. Edges
	step("Edges set (without lifting a finger)", func() ([]string, error) {
		a.Node.Reload()
		b.Node.Reload()
		if err := waitFor(ctx, 2*time.Second, func() bool {
			return edgeKind(a.Input, input.Left) == input.EdgeGrab && edgeKind(b.Input, input.Right) == input.EdgeGrab
		}); err != nil {
			return nil, errors.New("the edge strips are not in place")
		}
		return []string{
			a.Name + ": strip left, open (neighbor " + b.Name + ")",
			b.Name + ": strip right, open (neighbor " + a.Name + ")",
		}, nil
	})

	// 3. Map
	step("Layout", func() ([]string, error) {
		var ns []ui.Neighbor
		for _, n := range a.Node.Neighbors() {
			ns = append(ns, ui.Neighbor{Name: n.Name, Side: n.Side, Online: true})
		}
		return strings.Split(strings.TrimRight(ui.Map(a.Name, true, ns), "\n"), "\n"), nil
	})

	// 4. Clipboard A → B
	step("Ctrl+C on A, Ctrl+V on B", func() ([]string, error) {
		it := desktop.Item{Mime: "text/plain;charset=utf-8", Data: []byte("Greetings from machine-a")}
		a.Desk.Copy(it)
		if err := waitFor(ctx, 2*time.Second, func() bool { return string(b.Desk.Clip().Data) == string(it.Data) }); err != nil {
			return nil, errors.New("B did not get the text")
		}
		return []string{fmt.Sprintf("B has %q", it.Data)}, nil
	})

	// 5. No echo
	step("No echo back", func() ([]string, error) {
		time.Sleep(300 * time.Millisecond)
		sa, sb := a.Node.Status(), b.Node.Status()
		if sb.ClipSent != 0 {
			return nil, fmt.Errorf("B sent it back %d times", sb.ClipSent)
		}
		if sa.ClipSent != 1 || sb.ClipRecv != 1 {
			return nil, fmt.Errorf("A sent %d, B received %d – want 1 each", sa.ClipSent, sb.ClipRecv)
		}
		return []string{fmt.Sprintf("A sent %d, B received %d, B sent %d", sa.ClipSent, sb.ClipRecv, sb.ClipSent)}, nil
	})

	// 6. Image B → A
	step("Image from B to A", func() ([]string, error) {
		png := desktop.Item{Mime: "image/png", Data: append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 256<<10)...)}
		b.Desk.Copy(png)
		if err := waitFor(ctx, 2*time.Second, func() bool { got := a.Desk.Clip(); return got.Mime == "image/png" && len(got.Data) == len(png.Data) }); err != nil {
			return nil, errors.New("A did not get the image")
		}
		return []string{fmt.Sprintf("A has image/png, %d KB", len(png.Data)>>10)}, nil
	})

	// 7. File
	step("Sending a file", func() ([]string, error) {
		src := filepath.Join(a.Dir, "Vacation 2026.jpg")
		data := make([]byte, 3<<20)
		for i := range data {
			data[i] = byte(i * 7)
		}
		os.WriteFile(src, data, 0o644)
		res, err := a.Node.SendFile(ctx, src, b.Name)
		if err != nil {
			return nil, err
		}
		got, err := os.ReadFile(res.Remote)
		if err != nil {
			return nil, err
		}
		if sha256.Sum256(got) != sha256.Sum256(data) {
			return nil, errors.New("checksum does not match")
		}
		rel, _ := filepath.Rel(b.Dir, res.Remote)
		return []string{fmt.Sprintf("3 MB to %s:~/%s, SHA-256 equal", b.Name, rel)}, nil
	})

	// 8. Dictation
	step("Dictation on B, transcribed on A", func() ([]string, error) {
		b.Desk.Speech = "Dictated on machine-b"
		if _, err := b.Node.ToggleDictation(ctx); err != nil {
			return nil, err
		}
		res, err := b.Node.ToggleDictation(ctx)
		if err != nil {
			return nil, err
		}
		typed := b.Desk.TypedText()
		if len(typed) == 0 || typed[len(typed)-1] != b.Desk.Speech {
			return nil, fmt.Errorf("pasted on B: %q", typed)
		}
		return []string{fmt.Sprintf("mic %s → server %s → pasted on %s: %q", res.Mic, res.Server, b.Name, res.Text)}, nil
	})

	// 9. Crossing over and back
	step("Mouse goes from A to B and back", func() ([]string, error) {
		// The pointer touches A's left edge at 25 % height.
		a.Input.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.25})
		if err := waitFor(ctx, 2*time.Second, func() bool { _, w, _ := b.Input.Snapshot(); return len(w) == 1 }); err != nil {
			return nil, errors.New("B did not get the pointer")
		}
		_, w, _ := b.Input.Snapshot()
		if w[0].Side != input.Right || w[0].Frac != 0.25 {
			return nil, fmt.Errorf("pointer on B at %v, %.2f", w[0].Side, w[0].Frac)
		}
		a.Input.Push(input.Event{Kind: input.Move, DX: 12, DY: -3})
		a.Input.Push(input.Event{Kind: input.Key, Code: 30, State: 1})
		a.Input.Push(input.Event{Kind: input.Key, Code: 30, State: 0})
		if err := waitFor(ctx, 2*time.Second, func() bool { inj, _, _ := b.Input.Snapshot(); return len(inj) >= 3 }); err != nil {
			return nil, errors.New("B did not get the motion and the key")
		}
		if err := waitFor(ctx, time.Second, func() bool { return b.Node.Status().Active == b.Name && a.Node.Status().Active == b.Name }); err != nil {
			return nil, fmt.Errorf("active: A sees %s, B sees %s", a.Node.Status().Active, b.Node.Status().Active)
		}
		// Back: the pointer reaches B's right edge at 60 % height.
		b.Input.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.6})
		if err := waitFor(ctx, 2*time.Second, func() bool { _, _, u := a.Input.Snapshot(); return len(u) == 1 }); err != nil {
			return nil, errors.New("A did not get the pointer back")
		}
		_, _, u := a.Input.Snapshot()
		if u[0].Side != input.Left || u[0].Frac != 0.6 {
			return nil, fmt.Errorf("pointer on A at %v, %.2f", u[0].Side, u[0].Frac)
		}
		if err := waitFor(ctx, time.Second, func() bool { return a.Node.Status().Active == a.Name }); err != nil {
			return nil, errors.New("A does not consider itself active")
		}
		return []string{
			"out of A on the left at 25 % height → into B at its right edge; motion and key arrived",
			"out of B on the right at 60 % height → back into A on the left, active: " + a.Node.Status().Active,
		}, nil
	})

	// 10. Across a corner: B is left of A, but A is below B.
	step("Across a corner: out of A on the left, into B at the bottom", func() ([]string, error) {
		if err := a.Node.Arrange(ctx, b.Name, trust.Left, trust.Bottom); err != nil {
			return nil, err
		}
		defer a.Node.Arrange(ctx, b.Name, trust.Left, "")
		if err := waitFor(ctx, 2*time.Second, func() bool { return edgeKind(b.Input, input.Bottom) == input.EdgeGrab }); err != nil {
			return nil, errors.New("B has no strip at the bottom")
		}
		_, before, _ := b.Input.Snapshot()
		a.Input.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.5})
		if err := waitFor(ctx, 2*time.Second, func() bool { _, w, _ := b.Input.Snapshot(); return len(w) > len(before) }); err != nil {
			return nil, errors.New("B did not get the pointer")
		}
		_, w, _ := b.Input.Snapshot()
		if got := w[len(w)-1].Side; got != input.Bottom {
			return nil, fmt.Errorf("pointer on B at %v, want bottom", got)
		}
		_, _, ub := a.Input.Snapshot()
		b.Input.Push(input.Event{Kind: input.Cross, Side: input.Bottom, Frac: 0.5})
		if err := waitFor(ctx, 2*time.Second, func() bool { _, _, u := a.Input.Snapshot(); return len(u) > len(ub) }); err != nil {
			return nil, errors.New("A did not get the pointer back")
		}
		_, _, u := a.Input.Snapshot()
		if got := u[len(u)-1].Side; got != input.Left {
			return nil, fmt.Errorf("pointer back on A at %v, want left", got)
		}
		return []string{"out of A on the left → into B at its bottom edge; out of B at the bottom → back into A on the left"}, nil
	})

	// 11. Stranger
	step("A foreign machine is refused", func() ([]string, error) {
		x, err := identity.LoadOrCreate(filepath.Join(base, "stranger"), "stranger")
		if err != nil {
			return nil, err
		}
		xs := trust.Memory()
		xs.Add(trust.Peer{Name: a.Name, Fingerprint: a.ID.Fingerprint, Addr: "127.0.0.1", Port: a.Port})
		pa, _ := xs.Get(a.Name)
		before := a.Desk.LockCount()
		_, _, err = channel.NewClient(x, xs).Call(ctx, pa, "lock", nil, nil, 0, 1<<10)
		if err == nil {
			return nil, errors.New("the stranger was accepted")
		}
		if a.Desk.LockCount() != before {
			return nil, errors.New("the stranger could lock the screen")
		}
		return []string{"TLS handshake fails, nothing locked"}, nil
	})

	rep.Total = time.Since(start)
	fmt.Fprintf(out, "\n  %s in %d ms\n", summary(rep), rep.Total.Milliseconds())
	return rep, p, nil
}

func summary(r Report) string {
	if f := r.Failed(); f > 0 {
		return ui.Bad(fmt.Sprintf("%d of %d steps failed", f, len(r.Steps)))
	}
	return ui.Good(fmt.Sprintf("All %d steps passed", len(r.Steps)))
}

func printStep(w io.Writer, s Step) {
	ms := fmt.Sprintf("%5d ms", s.Took.Milliseconds())
	if s.Took < time.Millisecond {
		ms = fmt.Sprintf("%5s ms", "<1")
	}
	mark := ui.Good("✓")
	if s.Err != nil {
		mark = ui.Bad("✗")
	}
	fmt.Fprintf(w, "  %s %s  %s\n", mark, ui.Dim(ms), ui.Bold(s.Title))
	for _, l := range s.Lines {
		fmt.Fprintf(w, "             %s\n", l)
	}
	if s.Err != nil {
		fmt.Fprintf(w, "             %s\n", ui.Bad(s.Err.Error()))
	}
}

func edgeKind(f *input.Fake, side input.Side) input.EdgeKind {
	f.Lock()
	defer f.Unlock()
	return f.Edges[side]
}

func short(fp string) string {
	if len(fp) < 11 {
		return fp
	}
	return fp[:11] + "…"
}

func waitFor(ctx context.Context, d time.Duration, ok func() bool) error {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if ok() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
	if ok() {
		return nil
	}
	return errors.New("timed out")
}
