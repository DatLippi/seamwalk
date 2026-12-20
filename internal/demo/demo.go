// Package demo startet zwei seamwalk-Knoten auf diesem Rechner und spielt den ganzen Weg einmal durch:
// koppeln, Kanten setzen, Zwischenablage hin und zurück, Datei schicken, Diktat, Hinübergehen mit Zeiger an der
// Kante und zurück, und ein fremder Rechner, der abgewiesen wird. Beide Knoten haben einen Fake-Desktop und ein
// Fake-Eingabe-Backend: Es wird nichts an Maus, Tastatur, Mikrofon oder Zwischenablage dieses Rechners verändert.
//
// Derselbe Ablauf ist der Ende-zu-Ende-Test (demo_test.go) und `seamwalk vorfuehren`.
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

// Local ist ein Knoten der Vorführung.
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
		Backend: backend, BackendErr: errors.New("kein Backend eingestellt"), TempDir: l.Dir,
	})
	if err != nil {
		return err
	}
	l.Node = n
	go n.Run(ctx, l.ln)
	return nil
}

// Pair sind die beiden Knoten: A ist der Platz-Rechner und transkribiert, B steht links von A.
type Pair struct {
	A, B *Local
	Code string
}

// Step ist ein Schritt der Vorführung.
type Step struct {
	Title string
	Took  time.Duration
	Lines []string
	Err   error
}

// Report sammelt die Schritte.
type Report struct {
	Steps []Step
	Total time.Duration
}

// Failed liefert die Zahl fehlgeschlagener Schritte.
func (r Report) Failed() int {
	n := 0
	for _, s := range r.Steps {
		if s.Err != nil {
			n++
		}
	}
	return n
}

// Run spielt alles durch. out bekommt jeden Schritt, sobald er fertig ist (darf nil sein).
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

	a, err := newLocal(base, "rechner-a", true)
	if err != nil {
		return rep, nil, err
	}
	b, err := newLocal(base, "rechner-b", false)
	if err != nil {
		return rep, nil, err
	}
	a.Cfg.Dictation.Server = ""     // A transkribiert selbst
	b.Cfg.Dictation.Server = a.Name // B schickt Aufnahmen zu A
	b.Cfg.Dictation.Mic = config.MicTarget
	p := &Pair{A: a, B: b}

	// 1. Koppeln
	err = step("Koppeln mit 6-stelligem Code", func() ([]string, error) {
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
		// A steht aus Sicht von B rechts; also steht B aus Sicht von A links.
		side, _ := trust.ParseSide(ra.r.Peer.Side)
		if err := a.Store.Add(node.PeerFromPairing(ra.r.Peer, ra.r.RemoteAddr, side.Opposite())); err != nil {
			return nil, err
		}
		if err := b.Store.Add(node.PeerFromPairing(rb.Peer, rb.RemoteAddr, side)); err != nil {
			return nil, err
		}
		return []string{
			"Code " + p.Code[:3] + " " + p.Code[3:] + " auf " + a.Name + ", eingetippt auf " + b.Name,
			"Fingerabdrücke getauscht: " + short(a.ID.Fingerprint) + " ⇄ " + short(b.ID.Fingerprint),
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
		return rep, p, errors.New("Dienste beobachten die Zwischenablage nicht")
	}

	// 2. Kanten
	step("Kanten gesetzt (ohne Handgriff)", func() ([]string, error) {
		a.Node.Reload()
		b.Node.Reload()
		if err := waitFor(ctx, 2*time.Second, func() bool {
			return edgeKind(a.Input, input.Left) == input.EdgeGrab && edgeKind(b.Input, input.Right) == input.EdgeGrab
		}); err != nil {
			return nil, errors.New("die Randstreifen stehen nicht")
		}
		return []string{
			a.Name + ": Streifen links, offen (Nachbar " + b.Name + ")",
			b.Name + ": Streifen rechts, offen (Nachbar " + a.Name + ")",
		}, nil
	})

	// 3. Karte
	step("Anordnung", func() ([]string, error) {
		var ns []ui.Neighbour
		for _, n := range a.Node.Neighbours() {
			ns = append(ns, ui.Neighbour{Name: n.Name, Side: n.Side, Online: true})
		}
		return strings.Split(strings.TrimRight(ui.Map(a.Name, true, ns), "\n"), "\n"), nil
	})

	// 4. Zwischenablage A → B
	step("Strg+C auf A, Strg+V auf B", func() ([]string, error) {
		it := desktop.Item{Mime: "text/plain;charset=utf-8", Data: []byte("Grüße von rechner-a")}
		a.Desk.Copy(it)
		if err := waitFor(ctx, 2*time.Second, func() bool { return string(b.Desk.Clip().Data) == string(it.Data) }); err != nil {
			return nil, errors.New("B hat den Text nicht bekommen")
		}
		return []string{fmt.Sprintf("B hat %q", it.Data)}, nil
	})

	// 5. Kein Echo
	step("Kein Echo zurück", func() ([]string, error) {
		time.Sleep(300 * time.Millisecond)
		sa, sb := a.Node.Status(), b.Node.Status()
		if sb.ClipSent != 0 {
			return nil, fmt.Errorf("B hat %d-mal zurückgeschickt", sb.ClipSent)
		}
		if sa.ClipSent != 1 || sb.ClipRecv != 1 {
			return nil, fmt.Errorf("A gesendet %d, B empfangen %d – erwartet je 1", sa.ClipSent, sb.ClipRecv)
		}
		return []string{fmt.Sprintf("A gesendet %d, B empfangen %d, B gesendet %d", sa.ClipSent, sb.ClipRecv, sb.ClipSent)}, nil
	})

	// 6. Bild B → A
	step("Bild von B nach A", func() ([]string, error) {
		png := desktop.Item{Mime: "image/png", Data: append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 256<<10)...)}
		b.Desk.Copy(png)
		if err := waitFor(ctx, 2*time.Second, func() bool { got := a.Desk.Clip(); return got.Mime == "image/png" && len(got.Data) == len(png.Data) }); err != nil {
			return nil, errors.New("A hat das Bild nicht bekommen")
		}
		return []string{fmt.Sprintf("A hat image/png, %d KB", len(png.Data)>>10)}, nil
	})

	// 7. Datei
	step("Datei schicken", func() ([]string, error) {
		src := filepath.Join(a.Dir, "Urlaub 2026.jpg")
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
			return nil, errors.New("Prüfsumme stimmt nicht")
		}
		rel, _ := filepath.Rel(b.Dir, res.Remote)
		return []string{fmt.Sprintf("3 MB nach %s:~/%s, SHA-256 gleich", b.Name, rel)}, nil
	})

	// 8. Diktat
	step("Diktat auf B, transkribiert auf A", func() ([]string, error) {
		b.Desk.Speech = "Diktiert auf rechner-b"
		if _, err := b.Node.ToggleDictation(ctx); err != nil {
			return nil, err
		}
		res, err := b.Node.ToggleDictation(ctx)
		if err != nil {
			return nil, err
		}
		typed := b.Desk.TypedText()
		if len(typed) == 0 || typed[len(typed)-1] != b.Desk.Speech {
			return nil, fmt.Errorf("auf B eingefügt: %q", typed)
		}
		return []string{fmt.Sprintf("Mikro %s → Server %s → eingefügt auf %s: %q", res.Mic, res.Server, b.Name, res.Text)}, nil
	})

	// 9. Hinübergehen und zurück
	step("Maus geht von A nach B und zurück", func() ([]string, error) {
		// Der Zeiger berührt A's linke Kante bei 25 % Höhe.
		a.Input.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.25})
		if err := waitFor(ctx, 2*time.Second, func() bool { _, w, _ := b.Input.Snapshot(); return len(w) == 1 }); err != nil {
			return nil, errors.New("B hat den Zeiger nicht bekommen")
		}
		_, w, _ := b.Input.Snapshot()
		if w[0].Side != input.Right || w[0].Frac != 0.25 {
			return nil, fmt.Errorf("Zeiger auf B an %v bei %.2f", w[0].Side, w[0].Frac)
		}
		a.Input.Push(input.Event{Kind: input.Move, DX: 12, DY: -3})
		a.Input.Push(input.Event{Kind: input.Key, Code: 30, State: 1})
		a.Input.Push(input.Event{Kind: input.Key, Code: 30, State: 0})
		if err := waitFor(ctx, 2*time.Second, func() bool { inj, _, _ := b.Input.Snapshot(); return len(inj) >= 3 }); err != nil {
			return nil, errors.New("B hat Bewegung und Taste nicht bekommen")
		}
		if err := waitFor(ctx, time.Second, func() bool { return b.Node.Status().Active == b.Name && a.Node.Status().Active == b.Name }); err != nil {
			return nil, fmt.Errorf("aktiv: A sieht %s, B sieht %s", a.Node.Status().Active, b.Node.Status().Active)
		}
		// Zurück: Der Zeiger erreicht B's rechte Kante bei 60 % Höhe.
		b.Input.Push(input.Event{Kind: input.Cross, Side: input.Right, Frac: 0.6})
		if err := waitFor(ctx, 2*time.Second, func() bool { _, _, u := a.Input.Snapshot(); return len(u) == 1 }); err != nil {
			return nil, errors.New("A hat den Zeiger nicht zurückbekommen")
		}
		_, _, u := a.Input.Snapshot()
		if u[0].Side != input.Left || u[0].Frac != 0.6 {
			return nil, fmt.Errorf("Zeiger auf A an %v bei %.2f", u[0].Side, u[0].Frac)
		}
		if err := waitFor(ctx, time.Second, func() bool { return a.Node.Status().Active == a.Name }); err != nil {
			return nil, errors.New("A hält sich nicht für aktiv")
		}
		return []string{
			"A links verlassen bei 25 % Höhe → B rechte Kante; Bewegung und Taste kamen an",
			"B rechts verlassen bei 60 % Höhe → zurück auf A links, aktiv: " + a.Node.Status().Active,
		}, nil
	})

	// 10. Über Eck: B steht links von A, A aber unter B.
	step("Über Eck: A links hinaus, bei B unten hinein", func() ([]string, error) {
		if err := a.Node.Arrange(ctx, b.Name, trust.Left, trust.Bottom); err != nil {
			return nil, err
		}
		defer a.Node.Arrange(ctx, b.Name, trust.Left, "")
		if err := waitFor(ctx, 2*time.Second, func() bool { return edgeKind(b.Input, input.Bottom) == input.EdgeGrab }); err != nil {
			return nil, errors.New("B hat keinen Streifen unten")
		}
		_, before, _ := b.Input.Snapshot()
		a.Input.Push(input.Event{Kind: input.Cross, Side: input.Left, Frac: 0.5})
		if err := waitFor(ctx, 2*time.Second, func() bool { _, w, _ := b.Input.Snapshot(); return len(w) > len(before) }); err != nil {
			return nil, errors.New("B hat den Zeiger nicht bekommen")
		}
		_, w, _ := b.Input.Snapshot()
		if got := w[len(w)-1].Side; got != input.Bottom {
			return nil, fmt.Errorf("Zeiger auf B an %v, erwartet unten", got)
		}
		_, _, ub := a.Input.Snapshot()
		b.Input.Push(input.Event{Kind: input.Cross, Side: input.Bottom, Frac: 0.5})
		if err := waitFor(ctx, 2*time.Second, func() bool { _, _, u := a.Input.Snapshot(); return len(u) > len(ub) }); err != nil {
			return nil, errors.New("A hat den Zeiger nicht zurückbekommen")
		}
		_, _, u := a.Input.Snapshot()
		if got := u[len(u)-1].Side; got != input.Left {
			return nil, fmt.Errorf("Zeiger zurück auf A an %v, erwartet links", got)
		}
		return []string{"A links verlassen → B untere Kante; B unten verlassen → zurück auf A links"}, nil
	})

	// 11. Fremder
	step("Fremder Rechner wird abgewiesen", func() ([]string, error) {
		x, err := identity.LoadOrCreate(filepath.Join(base, "fremder"), "fremder")
		if err != nil {
			return nil, err
		}
		xs := trust.Memory()
		xs.Add(trust.Peer{Name: a.Name, Fingerprint: a.ID.Fingerprint, Addr: "127.0.0.1", Port: a.Port})
		pa, _ := xs.Get(a.Name)
		before := a.Desk.LockCount()
		_, _, err = channel.NewClient(x, xs).Call(ctx, pa, "sperren", nil, nil, 0, 1<<10)
		if err == nil {
			return nil, errors.New("Fremder wurde angenommen")
		}
		if a.Desk.LockCount() != before {
			return nil, errors.New("Fremder konnte den Bildschirm sperren")
		}
		return []string{"TLS-Handschlag scheitert, nichts gesperrt"}, nil
	})

	rep.Total = time.Since(start)
	fmt.Fprintf(out, "\n  %s in %d ms\n", summary(rep), rep.Total.Milliseconds())
	return rep, p, nil
}

func summary(r Report) string {
	if f := r.Failed(); f > 0 {
		return ui.Bad(fmt.Sprintf("%d von %d Schritten fehlgeschlagen", f, len(r.Steps)))
	}
	return ui.Good(fmt.Sprintf("Alle %d Schritte gelungen", len(r.Steps)))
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
	return errors.New("Zeit abgelaufen")
}
