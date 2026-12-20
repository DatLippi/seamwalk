package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/ctl"
	"github.com/datlippi/seamwalk/internal/dictation"
	"github.com/datlippi/seamwalk/internal/discovery"
	"github.com/datlippi/seamwalk/internal/node"
	"github.com/datlippi/seamwalk/internal/trust"
	"github.com/datlippi/seamwalk/internal/ui"
)

func cmdNeighbours(ctx context.Context, args []string) error {
	if _, err := parse(newFlags("nachbarn", ""), args); err != nil {
		return err
	}
	e, err := load()
	if err != nil {
		return err
	}
	peers := e.store.List()
	if len(peers) == 0 {
		fmt.Println("  Noch kein Rechner gekoppelt. " + ui.Accent("seamwalk koppeln"))
		return nil
	}
	// Direkt anpingen: dafür braucht es den Dienst nicht.
	cl := channel.NewClient(e.id, e.store)
	nameW := 16 // Spalte so breit wie der längste Name, damit lange Namen die Spalten nicht verschieben
	for _, p := range peers {
		if w := len([]rune(p.Name)) + 8; w > nameW {
			nameW = w
		}
	}
	for _, p := range peers {
		start := time.Now()
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		hdr, _, err := cl.Call(cctx, p, "ping", nil, nil, 0, 1<<10)
		cancel()
		seat := ""
		if p.Seat {
			seat = ui.Dim(" (Platz)")
		}
		where := fmt.Sprintf("%-7s %s:%d", p.Side, p.Addr, p.Port)
		if p.Away {
			where = fmt.Sprintf("%-7s %s:%d", "abseits", p.Addr, p.Port) + ui.Dim(" (Übergang zu)")
		} else if p.Diagonal() {
			where += ui.Dim(" (über Eck, drüben " + string(p.There()) + ")")
		}
		if err != nil {
			ui.Fail(os.Stdout, "%s %s  %s", pad(p.Name+seat, nameW), where, ui.Dim(shortErr(err)))
		} else {
			ui.OK(os.Stdout, "%s %s  %s", pad(p.Name+seat, nameW), where, ui.Dim(strings.Replace(fmt.Sprintf("%.1f ms", float64(time.Since(start).Microseconds())/1000), ".", ",", 1)))
			if msg := node.SideMismatch(e.cfg.Name, p, peers, hdr.Meta["seite_von_dir"], hdr.Meta["seite_bei_dir"]); msg != "" {
				ui.Warn(os.Stdout, "%s", msg)
			}
		}
	}
	return nil
}

func shortErr(err error) string { return node.Reason(err) }

func cmdArrange(ctx context.Context, args []string) error {
	fs := newFlags("anordnen", "[NAME links|rechts|oben|unten [--drueben SEITE]]")
	drueben := fs.String("drueben", "", "über Eck: an welcher Kante dieser Rechner drüben steht (sonst gegenüber)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	e, err := load()
	if err != nil {
		return err
	}
	if len(pos) == 0 && *drueben != "" {
		return errors.New("--drueben braucht NAME und SEITE: seamwalk anordnen NAME SEITE --drueben SEITE")
	}
	if len(pos) == 0 {
		var st node.Status
		online := map[string]bool{}
		active := ""
		if callDaemon(ctl.Request{Cmd: "status"}, 2*time.Second, &st) == nil {
			for _, n := range st.Neighbours {
				online[n.Name] = n.Online
			}
			active = st.Active
		} else {
			online = nil
		}
		ns := mapNeighbours(e.store.List(), online)
		for i := range ns {
			ns[i].Active = ns[i].Name == active
		}
		fmt.Println()
		fmt.Print(ui.Map(e.cfg.Name, active == e.cfg.Name, ns))
		fmt.Println()
		return nil
	}
	if len(pos) != 2 {
		return errors.New("Aufruf: seamwalk anordnen NAME links|rechts|oben|unten [--drueben SEITE]")
	}
	side, err := trust.ParseSide(pos[1])
	if err != nil {
		return err
	}
	there := side.Opposite()
	if *drueben != "" {
		if there, err = trust.ParseSide(*drueben); err != nil {
			return err
		}
	}
	note, err := arrangePeer(e, pos[0], side, there)
	if err != nil {
		return err
	}
	e.store.Reload()
	fmt.Println()
	fmt.Print(ui.Map(e.cfg.Name, false, mapNeighbours(e.store.List(), nil)))
	fmt.Println()
	if note != "" {
		ui.Warn(os.Stdout, "%s", note)
		return nil
	}
	ui.OK(os.Stdout, "%s steht %s – auf %s gilt jetzt: %s steht %s", pos[0], side, pos[0], e.cfg.Name, there)
	return nil
}

// arrangePeer stellt den Nachbarn name auf side. Ein Fehler heißt: nichts geändert. note ist ein Hinweis, wenn die
// Anordnung nur hier gespeichert ist (Dienst läuft nicht) oder der Nachbar sie nicht übernommen hat.
//
// there ist die Kante, an der dieser Rechner drüben steht; leer oder die Gegenseite heißt gegenüber, sonst über Eck.
func arrangePeer(e *env, name string, side, there trust.Side) (note string, err error) {
	if there == "" {
		there = side.Opposite()
	}
	if _, ok := e.store.Get(name); !ok {
		if len(e.store.List()) == 0 {
			return "", errors.New("noch kein Rechner gekoppelt – zuerst `seamwalk koppeln`")
		}
		return "", fmt.Errorf("%q ist nicht gekoppelt (gekoppelt: %s)", name, joinNames(e.store.List()))
	}
	if other := sideTaken(e.store.List(), side, name); other != "" {
		free := "alle vier Seiten sind belegt – erst einen Rechner entkoppeln (`seamwalk entkoppeln NAME`)"
		if fs := freeSides(e.store.List(), name); len(fs) > 0 {
			free = "frei: " + strings.Join(fs, ", ")
		}
		return "", fmt.Errorf("%s steht schon %s – an einer Kante steht nur ein Rechner (%s); nichts geändert", other, side, free)
	}
	if daemonRunning() {
		args := []string{name, string(side)}
		if t := trust.ThereFor(side, there); t != "" {
			args = append(args, string(t))
		}
		if err := callDaemon(ctl.Request{Cmd: "anordnen", Args: args}, 10*time.Second, nil); err != nil {
			if strings.Contains(err.Error(), "nichts geändert") { // abgelehnt: nichts ist eingetragen
				return "", err
			}
			return err.Error(), nil // eingetragen, der Nachbar zieht nach
		}
		return "", nil
	}
	if trust.ThereFor(side, there) != "" {
		return "", errors.New("über Eck geht nur bei laufendem Dienst: er fragt den Nachbarn, ob er es kennt – erst `seamwalk dienst` starten; nichts geändert")
	}
	if err := e.store.SetSide(name, side, "", time.Now().UnixMilli()); err != nil {
		return "", err
	}
	return "Hier gespeichert. Der Dienst läuft nicht; sobald er läuft, übernimmt " + name + " die Anordnung beim nächsten Ping.", nil
}

func cmdUnpair(ctx context.Context, args []string) error {
	pos, err := parse(newFlags("entkoppeln", "NAME"), args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("Aufruf: seamwalk entkoppeln NAME")
	}
	e, err := load()
	if err != nil {
		return err
	}
	p, ok := e.store.Get(pos[0])
	if !ok {
		return fmt.Errorf("%q ist nicht gekoppelt", pos[0])
	}
	told, err := unpairPeer(ctx, e, p)
	var stale *staleService
	if err != nil && !errors.As(err, &stale) {
		return err
	}
	if told {
		ui.OK(os.Stdout, "%s hat es erfahren und vergisst uns auch", p.Name)
	} else {
		ui.Warn(os.Stdout, "%s war nicht zu erreichen – dort noch: seamwalk entkoppeln %s", p.Name, e.cfg.Name)
	}
	if stale != nil {
		return stale
	}
	ui.OK(os.Stdout, "%s vergessen – seamwalk lässt ihn nicht mehr herein", p.Name)
	return nil
}

// staleService heißt: Der Nachbar ist aus peers.json entfernt, aber ob der laufende Dienst die neue Liste schon hat,
// steht nicht fest. Der Dienst liest sie spätestens im nächsten Takt (node.PingEvery) selbst neu.
type staleService struct {
	peer string
	why  error
}

func (e *staleService) Error() string {
	return fmt.Sprintf("%s ist hier vergessen, aber der Dienst hat die neue Liste nicht übernommen (%v); er liest sie spätestens in %v selbst neu – sofort: systemctl --user restart seamwalk",
		e.peer, e.why, node.PingEvery)
}

// reloadDaemon sagt einem laufenden Dienst, dass er die Vertrauensliste neu liest. Läuft keiner, gibt es nichts zu tun;
// ist nicht zu prüfen, ob einer läuft, oder antwortet er nicht, ist das ein Fehler.
func reloadDaemon() error {
	if _, err := config.ControlSocket(); err != nil {
		return fmt.Errorf("ob der Dienst läuft, ist nicht zu prüfen: %w", err)
	}
	if !daemonRunning() {
		return nil
	}
	return callDaemon(ctl.Request{Cmd: "neuladen"}, 5*time.Second, nil)
}

// unpairPeer vergisst den Nachbarn p und sagt es ihm, damit er uns auch vergisst (sonst bleibt er halb gekoppelt);
// told sagt, ob er es erfahren hat. Läuft der Dienst, übernimmt er die neue Liste; kam das nicht an, ist err ein
// *staleService (der Nachbar ist trotzdem vergessen).
func unpairPeer(ctx context.Context, e *env, p trust.Peer) (told bool, err error) {
	fctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	_, _, ferr := channel.NewClient(e.id, e.store).Call(fctx, p, "abmelden", nil, nil, 0, 1<<10)
	cancel()
	if err := e.store.Remove(p.Name); err != nil {
		return false, err
	}
	if err := reloadDaemon(); err != nil {
		return ferr == nil, &staleService{peer: p.Name, why: err}
	}
	return ferr == nil, nil
}

func cmdFind(ctx context.Context, args []string) error {
	if _, err := parse(newFlags("finden", ""), args); err != nil {
		return err
	}
	e, err := load()
	if err != nil {
		return err
	}
	found, err := discovery.Browse(ctx, e.cfg.Net)
	if err != nil {
		return err
	}
	shown := 0
	for _, f := range discovery.BestPerName(found) {
		if f.Name == e.cfg.Name {
			continue
		}
		shown++
		note := ui.Dim("seamwalk koppeln " + f.Addr)
		if _, ok := e.store.Get(f.Name); ok {
			note = ui.Good("gekoppelt")
		}
		if !f.Online {
			note += ui.Dim(" · offline")
		}
		fmt.Printf("  %-18s %-16s %s\n", f.Name, f.Addr, note)
	}
	if shown == 0 {
		fmt.Println("  Kein anderer seamwalk-Rechner gefunden. Auf dem anderen Rechner muss der Dienst laufen; sonst die Adresse angeben.")
	}
	return nil
}

func cmdSend(ctx context.Context, args []string) error {
	fs := newFlags("senden", "DATEI… [--an NAME]")
	to := fs.String("an", "", "Zielrechner (sonst: wo die Maus ist bzw. zuletzt war)")
	files, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return errors.New("welche Datei? seamwalk senden DATEI… [--an NAME]")
	}
	for i, f := range files {
		abs, err := filepath.Abs(f)
		if err != nil {
			return err
		}
		st, err := os.Stat(abs)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return fmt.Errorf("%s: Datei nicht gefunden", f)
		case errors.Is(err, os.ErrPermission):
			return fmt.Errorf("%s: keine Leserechte", f)
		case err != nil:
			return fmt.Errorf("%s: %w", f, err)
		case st.IsDir():
			return fmt.Errorf("%s ist ein Ordner – Ordner erst packen, z. B. tar czf ordner.tgz %s", f, f)
		case !st.Mode().IsRegular():
			return fmt.Errorf("%s ist keine gewöhnliche Datei (Pipe, Gerät oder Socket) – nur Dateien lassen sich senden", f)
		}
		if fh, err := os.Open(abs); err != nil {
			if errors.Is(err, os.ErrPermission) {
				return fmt.Errorf("%s: keine Leserechte", f)
			}
			return fmt.Errorf("%s: %w", f, err)
		} else {
			fh.Close()
		}
		files[i] = abs
	}
	if e, err := load(); err == nil && len(e.store.List()) == 0 {
		return errors.New("noch kein Rechner gekoppelt – zuerst `seamwalk koppeln`")
	}
	show := func(r node.SendResult) {
		mb := float64(r.Bytes) / (1 << 20)
		secs := r.Took.Seconds()
		speed := ""
		if secs > 0.05 {
			speed = fmt.Sprintf(", %.0f MB/s", mb/secs)
		}
		ui.OK(os.Stdout, "%s %s", sentWhere(r), ui.Dim(fmt.Sprintf("(%s in %d ms%s)", humanSize(r.Bytes), r.Took.Milliseconds(), speed)))
	}
	// Jede Datei für sich: Was angekommen ist, wird sofort gemeldet, und ein Fehler hält die übrigen nicht auf.
	var send func(f string) (node.SendResult, error)
	if daemonRunning() {
		send = func(f string) (node.SendResult, error) {
			var res []node.SendResult
			if err := callDaemon(ctl.Request{Cmd: "senden", Args: []string{f}, To: *to}, 0, &res); err != nil {
				return node.SendResult{}, err
			}
			if len(res) == 0 {
				return node.SendResult{}, errors.New("keine Antwort vom Dienst")
			}
			return res[0], nil
		}
	} else {
		e, err := load()
		if err != nil {
			return err
		}
		n, err := node.New(node.Options{Cfg: e.cfg, ID: e.id, Store: e.store})
		if err != nil {
			return err
		}
		send = func(f string) (node.SendResult, error) { return n.SendFile(ctx, f, *to) }
	}
	var failed []string
	lastWhy := ""
	for _, f := range files {
		r, err := send(f)
		if err != nil {
			if err.Error() == lastWhy {
				ui.Fail(os.Stdout, "%s: ebenso", f) // derselbe Grund wie eben, nicht noch einmal
			} else {
				ui.Fail(os.Stdout, "%s: %v", f, err)
			}
			lastWhy = err.Error()
			failed = append(failed, f)
			continue
		}
		show(r)
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d von %s nicht gesendet", len(failed), plural(len(files), "Datei", "Dateien"))
	}
	return nil
}

func cmdDictation(ctx context.Context, args []string) error {
	pos, err := parse(newFlags("diktat", "umschalten"), args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || pos[0] != "umschalten" {
		return errors.New("Aufruf: seamwalk diktat umschalten (einmal: Aufnahme an, noch einmal: aus und einfügen)")
	}
	if !daemonRunning() {
		return errNoDaemon
	}
	var r node.DictationResult
	if err := callDaemon(ctl.Request{Cmd: "diktat"}, 2*dictation.Timeout+time.Minute, &r); err != nil {
		return err
	}
	switch r.Phase {
	case node.DictRecording:
		ui.OK(os.Stdout, "Aufnahme läuft (Mikro: %s) – noch einmal umschalten zum Beenden", micWord(r.Mic))
	default:
		if r.Note != "" {
			ui.Warn(os.Stdout, "%s", r.Note)
		}
		if r.Text != "" {
			ui.OK(os.Stdout, "%s: %q %s", dictatedWord(r), r.Text, ui.Dim("(transkribiert auf "+r.Server+")"))
		}
	}
	return nil
}

// peerEdgeWord beschreibt den eigenen Modus eines Übergangs für Menschen (ohne den Tastenzustand).
func peerEdgeWord(kind string) string {
	switch kind {
	case config.EdgeLocked, config.EdgeSeamless:
		return kind
	}
	return "nur mit Taste (" + kind + ")"
}

func cmdEdge(ctx context.Context, args []string) error {
	fs := newFlags("kante", "MODUS|TASTE [--nachbar NAME]\n  Modus: nahtlos, halten, umschalten\n  Taste: druecken, loslassen, wechseln\n  Mit --nachbar gilt der Modus nur für den Übergang zu diesem Rechner: nahtlos, halten, umschalten,\n  gesperrt oder standard (wieder wie alle)")
	peer := fs.String("nachbar", "", "nur der Übergang von hier zu diesem Rechner")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("Aufruf: seamwalk kante MODUS|TASTE [--nachbar NAME] – Modus: nahtlos, halten, umschalten · Taste: druecken, loslassen, wechseln")
	}
	what := pos[0]
	if *peer != "" {
		return setPeerEdge(*peer, what)
	}
	switch what {
	case config.EdgeSeamless, config.EdgeHold, config.EdgeToggle:
		// Modus bleibt über einen Neustart erhalten.
		e, err := load()
		if err != nil {
			return err
		}
		e.cfg.Edge = what
		if err := config.Save(e.dir, e.cfg); err != nil {
			return err
		}
	case "druecken", "loslassen", "wechseln":
	case config.EdgeLocked:
		return errors.New("gesperrt gibt es nur für einen Übergang: seamwalk kante gesperrt --nachbar NAME")
	default:
		return fmt.Errorf("unbekannt: %q – Modus: nahtlos, halten, umschalten · Taste: druecken, loslassen, wechseln", what)
	}
	if !daemonRunning() {
		if what == "druecken" || what == "loslassen" || what == "wechseln" {
			return errNoDaemon
		}
		ui.OK(os.Stdout, "Kantenmodus %s gespeichert; gilt beim nächsten Start des Dienstes", what)
		return nil
	}
	if err := callDaemon(ctl.Request{Cmd: "kante", Args: []string{what}}, 5*time.Second, nil); err != nil {
		return err
	}
	if what != "druecken" && what != "loslassen" {
		var st node.Status
		callDaemon(ctl.Request{Cmd: "status"}, 2*time.Second, &st)
		if e, err := load(); err == nil && st.Edge != "" && e.cfg.Edge != st.Edge {
			e.cfg.Edge = st.Edge // „wechseln“ aus nahtlos schaltet auf umschalten; das bleibt über den Neustart
			config.Save(e.dir, e.cfg)
		}
		state := "offen"
		if !st.EdgeOpen {
			state = "gesperrt"
		}
		ui.OK(os.Stdout, "Kante: %s (%s)", st.Edge, state)
	}
	return nil
}

// setPeerEdge gibt dem Übergang zu name einen eigenen Modus und sagt es.
func setPeerEdge(name, what string) error {
	if err := setPeerEdgeQuiet(name, what); err != nil {
		return err
	}
	if what == node.PeerEdgeDefault || what == "" {
		ui.OK(os.Stdout, "Übergang zu %s: wie alle Kanten", name)
		return nil
	}
	ui.OK(os.Stdout, "Übergang zu %s: %s", name, peerEdgeWord(what))
	return nil
}

// setPeerEdgeQuiet gibt dem Übergang zu name einen eigenen Modus: über den Dienst, sonst direkt in peers.json.
func setPeerEdgeQuiet(name, what string) error {
	kind := what
	if kind == node.PeerEdgeDefault {
		kind = ""
	}
	if !config.ValidPeerEdge(kind) {
		return fmt.Errorf("unbekannt: %q – für einen Übergang: nahtlos, halten, umschalten, gesperrt, %s", what, node.PeerEdgeDefault)
	}
	if daemonRunning() {
		if err := callDaemon(ctl.Request{Cmd: "kante", Args: []string{what, name}}, 5*time.Second, nil); err != nil {
			return err
		}
	} else {
		e, err := load()
		if err != nil {
			return err
		}
		if err := e.store.Update(name, func(p *trust.Peer) { p.Edge = kind }); err != nil {
			return err
		}
	}
	return nil
}

func cmdLock(ctx context.Context, args []string) error {
	if _, err := parse(newFlags("sperren", ""), args); err != nil {
		return err
	}
	if !daemonRunning() {
		return errNoDaemon
	}
	var r map[string][]string
	if err := callDaemon(ctl.Request{Cmd: "sperren"}, 10*time.Second, &r); err != nil {
		return err
	}
	if len(r["gesperrt"]) > 0 {
		ui.OK(os.Stdout, "mitgesperrt: %s", strings.Join(r["gesperrt"], ", "))
	}
	if len(r["fehlgeschlagen"]) > 0 {
		ui.Warn(os.Stdout, "nicht gesperrt (aus, nicht erreichbar oder dort abgeschaltet): %s", strings.Join(r["fehlgeschlagen"], ", "))
		return errQuiet
	}
	return nil
}

// maxRefuseMinutes ist die längste Abweisung; länger hilft nur entkoppeln oder `kante gesperrt` auf dem Nachbarn.
const maxRefuseMinutes = 24 * 60

// cmdRefuse ist die Notbremse auf der Empfängerseite: Der Besuch von NAME endet sofort, und der Dienst nimmt bis zum
// Ablauf keinen neuen an. Die Abweisung lebt nur im Dienst und endet mit seinem Neustart.
func cmdRefuse(ctx context.Context, args []string) error {
	fs := newFlags("abweisen", "[NAME] [--minuten N]\n  Beendet den Besuch von NAME (ohne NAME: von dem Nachbarn, der diesen Rechner gerade steuert)\n  und lässt ihn so lange nicht wieder herein. --minuten 0 hebt die Abweisung auf.")
	minutes := fs.Int("minuten", 5, "so lange abweisen (0 hebt es auf)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return errors.New("Aufruf: seamwalk abweisen [NAME] [--minuten N]")
	}
	if *minutes < 0 || *minutes > maxRefuseMinutes {
		return fmt.Errorf("--minuten %d: erlaubt sind 0 bis %d", *minutes, maxRefuseMinutes)
	}
	name := ""
	if len(pos) == 1 {
		name = pos[0]
	}
	if !daemonRunning() {
		return errNoDaemon
	}
	var r map[string]string
	if err := callDaemon(ctl.Request{Cmd: "abweisen", Args: []string{name, strconv.Itoa(*minutes)}}, 5*time.Second, &r); err != nil {
		return err
	}
	if until, err := time.Parse(time.RFC3339, r["bis"]); err == nil {
		ui.OK(os.Stdout, "%s abgewiesen bis %s · aufheben: seamwalk abweisen %s --minuten 0", r["name"], until.Local().Format("15:04"), r["name"])
		return nil
	}
	ui.OK(os.Stdout, "%s darf wieder herein", r["name"])
	return nil
}

// humanSize: Bytes, KB oder MB, je nachdem was lesbar ist.
// plural wählt Einzahl oder Mehrzahl: plural(1, "Nachbar", "Nachbarn") = "1 Nachbar".
func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

func humanSize(n int64) string {
	switch {
	case n == 1:
		return "1 Byte"
	case n < 1<<10:
		return fmt.Sprintf("%d Bytes", n)
	case n < 1<<20/10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// pad füllt s auf n sichtbare Zeichen auf (Farbcodes zählen nicht).
func pad(s string, n int) string {
	if w := len([]rune(ui.Plain(s))); w < n {
		return s + strings.Repeat(" ", n-w)
	}
	return s
}

// sentWhere nennt, was wohin ging. Beide Namen gehen durch ui.Clean: Der eigene Dateiname kann Steuerzeichen tragen,
// den Pfad drüben bestimmt der andere Rechner.
func sentWhere(r node.SendResult) string {
	return ui.Clean(filepath.Base(r.File)) + " → " + r.To + ":" + ui.Clean(r.Remote)
}
