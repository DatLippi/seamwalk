package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/lippistudio/seamwalk/internal/channel"
	"github.com/lippistudio/seamwalk/internal/config"
	"github.com/lippistudio/seamwalk/internal/ctl"
	"github.com/lippistudio/seamwalk/internal/dictation"
	"github.com/lippistudio/seamwalk/internal/discovery"
	"github.com/lippistudio/seamwalk/internal/node"
	"github.com/lippistudio/seamwalk/internal/trust"
	"github.com/lippistudio/seamwalk/internal/ui"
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
		if p.Diagonal() {
			where += ui.Dim(" (über Eck, drüben " + string(p.There()) + ")")
		}
		if err != nil {
			ui.Fail(os.Stdout, "%s %s  %s", pad(p.Name+seat, nameW), where, ui.Dim(shortErr(err)))
		} else {
			ui.OK(os.Stdout, "%s %s  %s", pad(p.Name+seat, nameW), where, ui.Dim(strings.Replace(fmt.Sprintf("%.1f ms", float64(time.Since(start).Microseconds())/1000), ".", ",", 1)))
			if msg := node.SideMismatch(e.cfg.Name, p, hdr.Meta["seite_von_dir"], hdr.Meta["seite_bei_dir"]); msg != "" {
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
	if err := e.store.Update(name, func(p *trust.Peer) { p.Side, p.SideThere, p.SideSet = side, "", time.Now().UnixMilli() }); err != nil {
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
	if err != nil {
		return err
	}
	if told {
		ui.OK(os.Stdout, "%s hat es erfahren und vergisst uns auch", p.Name)
	} else {
		ui.Warn(os.Stdout, "%s war nicht zu erreichen – dort noch: seamwalk entkoppeln %s", p.Name, e.cfg.Name)
	}
	ui.OK(os.Stdout, "%s vergessen – seamwalk lässt ihn nicht mehr herein", p.Name)
	return nil
}

// unpairPeer vergisst den Nachbarn p und sagt es ihm, damit er uns auch vergisst (sonst bleibt er halb gekoppelt);
// told sagt, ob er es erfahren hat. Läuft der Dienst, übernimmt er die neue Liste.
func unpairPeer(ctx context.Context, e *env, p trust.Peer) (told bool, err error) {
	fctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	_, _, ferr := channel.NewClient(e.id, e.store).Call(fctx, p, "abmelden", nil, nil, 0, 1<<10)
	cancel()
	if err := e.store.Remove(p.Name); err != nil {
		return false, err
	}
	if daemonRunning() {
		callDaemon(ctl.Request{Cmd: "neuladen"}, 5*time.Second, nil)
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

func cmdStatus(ctx context.Context, args []string) error {
	fs := newFlags("status", "[--folgen] [--json|--waybar]")
	follow := fs.Bool("folgen", false, "bei jeder Änderung eine neue Zeile")
	asJSON := fs.Bool("json", false, "JSON statt Text")
	waybar := fs.Bool("waybar", false, "Ausgabe für ein Waybar-Modul (custom, return-type json)")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	sock, err := config.ControlSocket()
	if err != nil {
		return err
	}
	print := func(st node.Status) {
		switch {
		case *waybar:
			b, _ := json.Marshal(Waybar(st))
			fmt.Println(string(b))
		case *asJSON:
			fmt.Println(string(node.MarshalStatus(st)))
		default:
			printStatus(st)
		}
	}
	if !*follow {
		var st node.Status
		if err := callDaemon(ctl.Request{Cmd: "status"}, 3*time.Second, &st); err != nil {
			if *waybar {
				b, _ := json.Marshal(waybarDown())
				fmt.Println(string(b))
				return nil
			}
			if !errors.Is(err, ctl.ErrNotRunning) {
				return err
			}
			if *asJSON {
				fmt.Println(`{"dienst":false}`)
				return nil
			}
			// Ohne Dienst: was gespeichert ist, als Karte; alle Nachbarn grau.
			e, lerr := load()
			if lerr != nil {
				return lerr
			}
			fmt.Println()
			fmt.Print(ui.Map(e.cfg.Name, false, mapNeighbours(e.store.List(), map[string]bool{})))
			fmt.Println()
			ui.Warn(os.Stdout, "Dienst läuft nicht – keine Maus, keine Zwischenablage. Starten: systemctl --user enable --now seamwalk")
			if len(e.store.List()) == 0 {
				ui.Info(os.Stdout, "noch kein Rechner gekoppelt: seamwalk koppeln")
			}
			fmt.Println()
			return nil
		}
		// Der Dienst hat seinen Stand im Speicher; ist die Datei inzwischen kaputt, scheitert der nächste Start.
		if _, lerr := load(); lerr != nil {
			switch {
			case *waybar:
				b, _ := json.Marshal(WaybarOut{Text: "fehler", Alt: "fehler", Class: "fehler", Tooltip: "seamwalk: " + lerr.Error() + " – der Dienst läuft noch mit altem Stand, der nächste Start scheitert"})
				fmt.Println(string(b))
				return nil
			case *asJSON:
				fmt.Fprintln(os.Stderr, "seamwalk status: "+lerr.Error()+" – der Dienst läuft noch mit altem Stand, der nächste Start scheitert")
			default:
				defer ui.Warn(os.Stdout, "%v – der Dienst läuft noch mit altem Stand, der nächste Start scheitert", lerr)
			}
		}
		print(st)
		return nil
	}
	// Bei --folgen: läuft der Dienst (noch) nicht, alle zwei Sekunden neu versuchen – Waybar startet oft früher.
	for {
		err := ctl.Stream(ctx, sock, ctl.Request{Cmd: "folgen"}, 0, func(d json.RawMessage) bool {
			var st node.Status
			if json.Unmarshal(d, &st) == nil {
				print(st)
			}
			return true
		})
		if ctx.Err() != nil {
			return nil
		}
		if *waybar {
			b, _ := json.Marshal(waybarDown())
			fmt.Println(string(b))
		} else if err != nil {
			fmt.Fprintln(os.Stderr, ui.Dim("  "+err.Error()))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(2 * time.Second):
		}
	}
}

func printStatus(st node.Status) {
	var ns []ui.Neighbour
	for _, n := range st.Neighbours {
		ns = append(ns, ui.Neighbour{Name: n.Name, Side: n.Side, Online: n.Online, Active: n.Name == st.Active})
	}
	fmt.Println()
	fmt.Print(ui.Map(st.Name, st.Active == st.Name, ns))
	fmt.Println()
	where := "hier"
	if st.Active != st.Name {
		where = ui.Accent(st.Active)
	}
	edge := st.Edge
	if st.Edge != config.EdgeSeamless {
		if st.EdgeOpen {
			edge += ", gerade offen"
		} else {
			edge += ", gesperrt"
		}
	}
	fmt.Printf("  Maus       %s\n", where)
	fmt.Printf("  Kante      %s\n", edge)
	for _, n := range st.Neighbours {
		if n.Edge == "" {
			continue
		}
		word := peerEdgeWord(n.Edge) + map[bool]string{true: ", gerade offen", false: ", zu"}[n.Open]
		switch {
		case n.Seat && n.Open && n.Edge != config.EdgeSeamless:
			word = peerEdgeWord(n.Edge) + " – wirkt nicht: der Weg zum Platz-Rechner bleibt offen"
		case n.Edge == config.EdgeSeamless, n.Edge == config.EdgeLocked:
			word = peerEdgeWord(n.Edge) // gesperrt ist immer zu; „gesperrt, zu“ sagte es doppelt
		}
		fmt.Printf("  Übergang   zu %s: %s\n", n.Name, word)
	}
	fmt.Printf("  Mikro      %s\n", micWord(st.Mic))
	fmt.Printf("  Diktat     %s\n", st.Dictation)
	fmt.Printf("  Ablage     %d gesendet, %d empfangen\n", st.ClipSent, st.ClipRecv)
	fmt.Println()
}

// WaybarOut ist eine Zeile für ein Waybar-Modul mit "return-type": "json".
type WaybarOut struct {
	Text    string `json:"text"`
	Alt     string `json:"alt"`
	Tooltip string `json:"tooltip"`
	Class   string `json:"class"`
}

// Waybar übersetzt den Status für die Leiste. alt (für format-icons): hier, dort, gesperrt, diktat, aus.
func Waybar(st node.Status) WaybarOut {
	out := WaybarOut{Text: st.Active, Alt: "hier", Class: "hier"}
	if st.Active != st.Name {
		out.Alt, out.Class = "dort", "dort"
	}
	if st.Edge != config.EdgeSeamless && !st.EdgeOpen {
		out.Alt, out.Class = "gesperrt", out.Class+" gesperrt"
	}
	if st.Dictation != "bereit" {
		out.Alt, out.Class = "diktat", out.Class+" diktat"
		out.Text = st.Active + " · " + st.Dictation
	}
	var on []string
	for _, n := range st.Neighbours {
		mark := "aus"
		if n.Online {
			mark = "erreichbar"
		}
		on = append(on, fmt.Sprintf("%s (%s, %s)", n.Name, n.Side, mark))
	}
	sort.Strings(on)
	neighbours := "keine"
	if len(on) > 0 {
		neighbours = strings.Join(on, ", ")
	}
	out.Tooltip = fmt.Sprintf("Maus: %s\nKante: %s\nMikro: %s\nDiktat: %s\nNachbarn: %s",
		st.Active, st.Edge, micWord(st.Mic), st.Dictation, neighbours)
	return out
}

// waybarDown: Dienst nicht erreichbar. Ist die Einstellung kaputt, sagt die Leiste das statt „läuft nicht“.
func waybarDown() WaybarOut {
	if _, err := load(); err != nil {
		return WaybarOut{Text: "fehler", Alt: "fehler", Class: "fehler", Tooltip: "seamwalk: " + err.Error()}
	}
	return WaybarOff()
}

// WaybarOff ist die Zeile, wenn der Dienst nicht läuft.
func WaybarOff() WaybarOut {
	return WaybarOut{Text: "aus", Alt: "aus", Class: "aus", Tooltip: "seamwalk-Dienst läuft nicht"}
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
		ui.OK(os.Stdout, "%s → %s:%s %s", ui.Clean(filepath.Base(r.File)), r.To, ui.Clean(r.Remote), ui.Dim(fmt.Sprintf("(%s in %d ms%s)", humanSize(r.Bytes), r.Took.Milliseconds(), speed)))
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
			ui.OK(os.Stdout, "eingefügt: %q %s", r.Text, ui.Dim("(transkribiert auf "+r.Server+")"))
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
	if e, err := load(); err == nil && what != config.EdgeSeamless {
		if p, ok := e.store.Get(name); ok && p.Seat && !e.cfg.Seat {
			ui.Warn(os.Stdout, "gespeichert, wirkt aber nicht: %s ist der Platz-Rechner, der Weg dorthin bleibt immer offen", name)
		}
	}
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
