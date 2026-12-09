package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/lippistudio/seamwalk/internal/config"
	"github.com/lippistudio/seamwalk/internal/ctl"
	"github.com/lippistudio/seamwalk/internal/discovery"
	"github.com/lippistudio/seamwalk/internal/gui"
	"github.com/lippistudio/seamwalk/internal/node"
	"github.com/lippistudio/seamwalk/internal/pairing"
	"github.com/lippistudio/seamwalk/internal/tray"
	"github.com/lippistudio/seamwalk/internal/trust"
)

// ---- Befehl gui ----

// guiInfo steht in gui.json im Laufzeit-Ordner: Wer die Oberfläche öffnet, findet so die laufende und öffnet nur ein
// weiteres Fenster, statt einen zweiten Server zu starten.
type guiInfo struct {
	Addr  string `json:"adresse"`
	Token string `json:"schluessel"`
	PID   int    `json:"pid"`
}

func guiInfoPath() (string, error) {
	d, err := config.RuntimeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "gui.json"), nil
}

func readGUIInfo() (guiInfo, bool) {
	path, err := guiInfoPath()
	if err != nil {
		return guiInfo{}, false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return guiInfo{}, false
	}
	var gi guiInfo
	if json.Unmarshal(b, &gi) != nil || gi.Addr == "" || gi.Token == "" {
		return guiInfo{}, false
	}
	// Läuft der Server noch? Ein Absturz hinterlässt die Datei.
	c, err := net.DialTimeout("tcp", gi.Addr, 400*time.Millisecond)
	if err != nil {
		return guiInfo{}, false
	}
	c.Close()
	return gi, true
}

func cmdGUI(ctx context.Context, args []string) error {
	fs := newFlags("gui", "[--kein-fenster] [--bleiben]")
	noWindow := fs.Bool("kein-fenster", false, "nur die Adresse nennen, kein Fenster öffnen")
	stay := fs.Bool("bleiben", false, "weiterlaufen, auch wenn das Fenster zu ist")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if gi, ok := readGUIInfo(); ok {
		url := gui.URL(gi.Addr, gi.Token)
		if *noWindow {
			fmt.Println(url)
			return nil
		}
		return openWindow(url)
	}
	return runGUI(ctx, *noWindow, *stay, nil)
}

// runGUI startet den Server und öffnet das Fenster. Ohne stay endet er, sobald das Fenster eine Weile zu ist.
// onReady (Tray) bekommt die Funktion zum Öffnen eines Fensters.
func runGUI(ctx context.Context, noWindow, stay bool, onReady func(open func() error)) error {
	be := &guiBackend{}
	if _, err := load(); err != nil { // kaputte config.json: gleich sagen, nicht erst in der Seite
		fmt.Fprintln(os.Stderr, "seamwalk gui: "+err.Error()+" – die Oberfläche zeigt das Problem")
	}
	token, err := gui.NewToken()
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	addr := ln.Addr().String()
	cache, _ := os.UserCacheDir()
	srv := gui.New(be, token, addr, filepath.Join(cache, "seamwalk", "hochgeladen"))
	os.RemoveAll(filepath.Join(cache, "seamwalk", "hochgeladen")) // Reste eines abgestürzten Laufs
	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}

	if path, err := guiInfoPath(); err == nil {
		os.MkdirAll(filepath.Dir(path), 0o700)
		defer os.Remove(filepath.Join(filepath.Dir(path), "fenster.html"))
		b, _ := json.Marshal(guiInfo{Addr: addr, Token: token, PID: os.Getpid()})
		os.WriteFile(path, b, 0o600)
		defer os.Remove(path)
	}
	url := gui.URL(addr, token)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		<-ctx.Done()
		sctx, c := context.WithTimeout(context.Background(), 2*time.Second)
		defer c()
		hs.Shutdown(sctx)
	}()
	open := func() error { return openWindow(url) }
	if onReady != nil {
		onReady(open)
	}
	if noWindow {
		if onReady == nil {
			fmt.Println(url)
		}
	} else if err := open(); err != nil {
		fmt.Println("  Fenster ließ sich nicht öffnen (" + err.Error() + ") – Adresse:")
		fmt.Println("  " + url)
	}
	if !stay && onReady == nil {
		go func() { // Fenster zu → Server beenden
			start := time.Now()
			for ctx.Err() == nil {
				time.Sleep(time.Second)
				if srv.Clients() == 0 && time.Since(srv.LastSeen()) > 20*time.Second && time.Since(start) > 20*time.Second {
					cancel()
					return
				}
			}
		}()
	}
	if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// browsers sind die Browser mit App-Fenster (ohne Leiste), in der Reihenfolge, in der wir sie versuchen.
var browsers = []string{"google-chrome-stable", "google-chrome", "chromium", "chromium-browser", "brave-browser", "brave", "microsoft-edge-stable", "vivaldi"}

// launcherFile schreibt eine Startseite (0600) in den eigenen Laufzeitordner (0700), die zur Oberfläche weiterleitet.
// Der Browser bekommt nur ihren Pfad: Die Adresse mit dem Zugangsschlüssel stünde sonst in seiner Befehlszeile, und
// die kann jedes Konto auf dem Rechner in /proc/<pid>/cmdline lesen.
func launcherFile(url string) (string, error) {
	d, err := config.RuntimeDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", err
	}
	p := filepath.Join(d, "fenster.html")
	u := html.EscapeString(url)
	page := "<!doctype html><meta charset=utf-8><meta name=referrer content=no-referrer><title>seamwalk</title>" +
		"<meta http-equiv=refresh content=\"0;url=" + u + "\"><a href=\"" + u + "\">seamwalk öffnen</a>\n"
	tmp, err := os.CreateTemp(d, "fenster-*.html")
	if err != nil {
		return "", err
	}
	if _, err := tmp.WriteString(page); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return "", err
	}
	tmp.Close() // CreateTemp legt die Datei mit 0600 an
	if err := os.Rename(tmp.Name(), p); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return p, nil
}

// openWindow öffnet die Seite als eigenes Fenster (Chromium-Familie, `--app`), sonst im Standardbrowser. Der Browser
// bekommt nur den Pfad der Startseite aus launcherFile, nie den Zugangsschlüssel.
func openWindow(url string) error {
	page, err := launcherFile(url)
	if err != nil {
		return fmt.Errorf("Startseite: %w", err)
	}
	url = "file://" + page
	start := func(name string, args ...string) error {
		c := exec.Command(name, args...)
		c.Stdin, c.Stdout, c.Stderr = nil, nil, nil
		c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := c.Start(); err != nil {
			return err
		}
		go c.Wait()
		return nil
	}
	if b := os.Getenv("SEAMWALK_BROWSER"); b != "" {
		return start(b, url)
	}
	for _, b := range browsers {
		if p, err := exec.LookPath(b); err == nil {
			return start(p, "--app="+url, "--window-size=1120,780", "--class=seamwalk")
		}
	}
	if p, err := exec.LookPath("xdg-open"); err == nil {
		return start(p, url)
	}
	return errors.New("kein Browser gefunden (Chrome, Chromium, Brave oder xdg-open)")
}

// ---- Backend ----

type guiBackend struct {
	mu   sync.Mutex
	pair *pairRun
}

type pairRun struct {
	cancel context.CancelFunc
	mu     sync.Mutex
	v      gui.PairView
}

func (p *pairRun) set(f func(v *gui.PairView)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f(&p.v)
}

func (p *pairRun) view() gui.PairView {
	p.mu.Lock()
	defer p.mu.Unlock()
	v := p.v
	v.Attempts = append([]string(nil), v.Attempts...)
	return v
}

// stateFrom baut den Zustand der Seite aus dem, was der Dienst meldet (st, nur wenn running), und dem, was
// gespeichert ist.
func stateFrom(st *node.Status) gui.State {
	out := gui.State{Version: Version, Now: time.Now().Unix(), Unit: unitState(), Neighbours: []gui.Neighbour{}}
	e, lerr := load()
	if lerr != nil {
		out.Problem = lerr.Error()
	} else {
		out.Name, out.Seat, out.Net, out.Edge, out.Mic = e.cfg.Name, e.cfg.Seat, e.cfg.Net, e.cfg.Edge, e.cfg.Dictation.Mic
		out.Brake, out.BrakeOn = BrakeText(e.cfg)
	}
	peers := map[string]trust.Peer{}
	if e != nil {
		for _, p := range e.store.List() {
			peers[p.Name] = p
		}
	}
	if st == nil {
		var names []string
		for n := range peers {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			p := peers[n]
			out.Neighbours = append(out.Neighbours, gui.Neighbour{Name: p.Name, Side: string(p.Side), Seat: p.Seat, Addr: p.Addr, Port: p.Port, Edge: p.Edge})
		}
		return out
	}
	out.Running = true
	out.Name, out.Desktop, out.Edge, out.EdgeOpen = st.Name, st.Desktop, st.Edge, st.EdgeOpen
	out.Active, out.Mic, out.Dictation = st.Active, st.Mic, st.Dictation
	out.ClipSent, out.ClipRecv = st.ClipSent, st.ClipRecv
	if e != nil {
		out.Seat = e.cfg.Seat
	}
	for _, n := range st.Neighbours {
		p := peers[n.Name]
		out.Neighbours = append(out.Neighbours, gui.Neighbour{Name: n.Name, Side: n.Side, Online: n.Online, Seat: n.Seat, Addr: p.Addr, Port: p.Port,
			Edge: n.Edge, Open: n.Open})
	}
	return out
}

// unitState fragt systemd, ob die Dienst-Einheit läuft.
func unitState() string {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return "unbekannt"
	}
	out, _ := exec.Command("systemctl", "--user", "is-active", "seamwalk.service").Output()
	switch strings.TrimSpace(string(out)) {
	case "active", "activating":
		return "aktiv"
	case "inactive", "failed", "deactivating":
		return "inaktiv"
	}
	return "unbekannt"
}

func (b *guiBackend) State(ctx context.Context) gui.State {
	var st node.Status
	if err := callDaemon(ctl.Request{Cmd: "status"}, 3*time.Second, &st); err != nil {
		return stateFrom(nil)
	}
	return stateFrom(&st)
}

func (b *guiBackend) Follow(ctx context.Context, emit func(gui.State)) {
	sock, err := config.ControlSocket()
	if err != nil {
		emit(stateFrom(nil))
		return
	}
	down := false
	for ctx.Err() == nil {
		err := ctl.Stream(ctx, sock, ctl.Request{Cmd: "folgen"}, 0, func(d json.RawMessage) bool {
			var st node.Status
			if json.Unmarshal(d, &st) == nil {
				down = false
				emit(stateFrom(&st))
			}
			return true
		})
		if ctx.Err() != nil {
			return
		}
		if !down || err != nil {
			emit(stateFrom(nil)) // Dienst weg: einmal melden, dann in Ruhe weiter versuchen
			down = true
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (b *guiBackend) Ping(ctx context.Context) map[string]float64 {
	ms := map[string]float64{}
	callDaemon(ctl.Request{Cmd: "nachbarn"}, 6*time.Second, &ms)
	return ms
}

func (b *guiBackend) Arrange(ctx context.Context, name, side, there string) error {
	s, err := trust.ParseSide(side)
	if err != nil {
		return err
	}
	var t trust.Side
	if there != "" {
		if t, err = trust.ParseSide(there); err != nil {
			return err
		}
	}
	e, err := load()
	if err != nil {
		return err
	}
	note, err := arrangePeer(e, name, s, t)
	if err != nil {
		return err
	}
	if note != "" {
		return fmt.Errorf("%s", note)
	}
	return nil
}

func (b *guiBackend) Unpair(ctx context.Context, name string) (gui.Unpaired, error) {
	e, err := load()
	if err != nil {
		return gui.Unpaired{}, err
	}
	p, ok := e.store.Get(name)
	if !ok {
		return gui.Unpaired{}, fmt.Errorf("%q ist nicht gekoppelt", name)
	}
	told, err := unpairPeer(ctx, e, p)
	return gui.Unpaired{Told: told}, err
}

func (b *guiBackend) Find(ctx context.Context) ([]gui.Found, error) {
	e, err := load()
	if err != nil {
		return nil, err
	}
	found, err := discovery.Browse(ctx, e.cfg.Net)
	if err != nil {
		return nil, err
	}
	var out []gui.Found
	for _, f := range discovery.BestPerName(found) {
		if f.Name == e.cfg.Name {
			continue
		}
		_, paired := e.store.Get(f.Name)
		out = append(out, gui.Found{Name: f.Name, Addr: f.Addr, Online: f.Online, Paired: paired, PairPort: f.PairPort})
	}
	return out, nil
}

// ---- Koppeln ----

func (b *guiBackend) PairWaitStart(ctx context.Context) (gui.PairView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pair != nil && b.pair.view().State == "wartet" {
		return b.pair.view(), nil
	}
	e, err := load()
	if err != nil {
		return gui.PairView{}, err
	}
	sess, err := pairing.NewSession(nil)
	if err != nil {
		return gui.PairView{}, err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(listenHost(e.cfg), strconv.Itoa(e.cfg.PairPort)))
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return gui.PairView{}, fmt.Errorf("Port %d ist belegt – wartet schon ein `seamwalk koppeln` (oder nutzt der Dienst ihn)? Anderer Port: `kopplungs_port` in den Einstellungen", e.cfg.PairPort)
		}
		return gui.PairView{}, fmt.Errorf("Port %d gesperrt: %w", e.cfg.PairPort, err)
	}
	var targets []string
	for _, a := range localAddrs(e.cfg) {
		if e.cfg.PairPort != config.DefaultPairPort {
			a = net.JoinHostPort(a, strconv.Itoa(e.cfg.PairPort))
		}
		targets = append(targets, a)
	}
	if len(targets) == 0 {
		targets = []string{e.cfg.Name}
	}
	run := &pairRun{v: gui.PairView{State: "wartet", Code: sess.Code(), Targets: targets, Expires: sess.Expires().Unix()}}
	pctx, cancel := context.WithCancel(context.Background())
	run.cancel = cancel
	b.pair = run
	self := pairing.Hello{Name: e.cfg.Name, Fingerprint: e.id.Fingerprint, Port: e.cfg.Port, Seat: e.cfg.Seat}
	go func() {
		defer cancel()
		res, err := pairing.ServeCheck(pctx, ln, sess, self, pairCheck(e, false), func(remote string, err error) {
			msg := attemptErr(err)
			var rj *pairing.Rejected
			if errors.As(err, &rj) {
				msg = rj.Reason
				if rj.By != "" {
					msg = err.Error()
				}
				if strings.Contains(msg, sideClashMark) {
					short, _, _ := strings.Cut(msg, " – "+sideClashMark)
					msg = short + " – der Beitretende probiert eine andere Seite"
				} else {
					msg = "nicht gekoppelt: " + msg
				}
			} else {
				msg = fmt.Sprintf("Versuch von %s: %s (%d/%d)", hostOnly(remote), msg, sess.Failures(), pairing.MaxFailures)
			}
			run.set(func(v *gui.PairView) { v.Attempts = append(v.Attempts, msg) })
		})
		if err != nil {
			run.set(func(v *gui.PairView) {
				switch {
				case errors.Is(err, context.Canceled):
					v.State = "abgebrochen"
				case errors.Is(err, pairing.ErrExpired):
					v.State = "abgelaufen" // normaler Ausgang, kein Fehler: die Seite bietet einen neuen Code an
				default:
					v.State, v.Err = "fehler", err.Error()
				}
			})
			return
		}
		side := trust.Left
		if s, err := trust.ParseSide(res.Peer.Side); err == nil {
			side = s.Opposite()
		}
		p := node.PeerFromPairing(res.Peer, res.RemoteAddr, side)
		if err := storePeer(e, p, false); err != nil {
			run.set(func(v *gui.PairView) { v.State, v.Err = "fehler", err.Error() })
			return
		}
		callDaemon(ctlReq("neuladen"), 5*time.Second, nil)
		run.set(func(v *gui.PairView) { v.State, v.Peer = "gekoppelt", p.Name })
	}()
	return run.view(), nil
}

func (b *guiBackend) PairWaitView() gui.PairView {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pair == nil {
		return gui.PairView{}
	}
	return b.pair.view()
}

func (b *guiBackend) PairWaitCancel() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pair != nil && b.pair.view().State == "wartet" {
		b.pair.cancel()
		// Der Hörer meldet „abgebrochen“ selbst; kurz warten, damit die Antwort schon den Endzustand zeigt.
		for i := 0; i < 20 && b.pair.view().State == "wartet"; i++ {
			time.Sleep(50 * time.Millisecond)
		}
	}
}

func (b *guiBackend) PairJoin(ctx context.Context, r gui.JoinReq) (gui.Joined, error) {
	e, err := load()
	if err != nil {
		return gui.Joined{}, err
	}
	target := strings.TrimSpace(r.Target)
	if target == "" {
		return gui.Joined{}, errors.New("welcher Rechner? Adresse oder Name des wartenden Rechners eintragen")
	}
	code, err := normalizeCode(r.Code)
	if err != nil {
		return gui.Joined{}, err
	}
	addr, err := resolveTarget(ctx, e.cfg, target)
	if err != nil {
		return gui.Joined{}, err
	}
	if err := pairing.Probe(ctx, addr); err != nil {
		return gui.Joined{}, guiJoinErr(ctx, err, target, addr)
	}
	side, chosen := freeSide(e.store.List(), ""), false
	if r.Side != "" {
		chosen = true
		if side, err = trust.ParseSide(r.Side); err != nil {
			return gui.Joined{}, err
		}
	}
	self := pairing.Hello{Name: e.cfg.Name, Fingerprint: e.id.Fingerprint, Port: e.cfg.Port, Seat: e.cfg.Seat}
	res, side, err := joinWithSides(ctx, e, self, addr, code, side, chosen, r.Replace, func(next, was trust.Side) {})
	if err != nil {
		return gui.Joined{}, guiJoinErr(ctx, err, target, addr)
	}
	p := node.PeerFromPairing(res.Peer, res.RemoteAddr, side)
	if err := storePeer(e, p, r.Replace); err != nil {
		return gui.Joined{}, err
	}
	callDaemon(ctlReq("neuladen"), 5*time.Second, nil)
	return gui.Joined{Peer: p.Name, Side: string(side)}, nil
}

// guiJoinErr ist joinErr in Worten der Oberfläche: Wer in der GUI beitritt, findet den Code auf dem anderen Rechner
// unter Koppeln → „Code zeigen“, nicht im Terminal.
func guiJoinErr(ctx context.Context, err error, target, addr string) error {
	var ne net.Error
	if ctx.Err() == nil && (errors.As(err, &ne) || strings.Contains(err.Error(), "nicht erreichbar")) {
		return fmt.Errorf("%s antwortet nicht. Dort unter Koppeln „Code anzeigen“ wählen und den Code hier eintragen. Antwortet er dann noch nicht, Port %s/tcp in der Firewall freigeben (seamwalk einrichten)", target, portOf(addr))
	}
	return joinErr(ctx, err, target, addr)
}

// ---- Dateien ----

func (b *guiBackend) Send(ctx context.Context, path, name, to string) (gui.Sent, error) {
	e, err := load()
	if err != nil {
		return gui.Sent{}, err
	}
	if len(e.store.List()) == 0 {
		return gui.Sent{}, errors.New("noch kein Rechner gekoppelt – zuerst koppeln")
	}
	var r node.SendResult
	if daemonRunning() {
		var res []node.SendResult
		if err := callDaemon(ctl.Request{Cmd: "senden", Args: []string{path}, To: to}, 0, &res); err != nil {
			return gui.Sent{}, err
		}
		if len(res) == 0 {
			return gui.Sent{}, errors.New("keine Antwort vom Dienst")
		}
		r = res[0]
	} else {
		n, err := node.New(node.Options{Cfg: e.cfg, ID: e.id, Store: e.store})
		if err != nil {
			return gui.Sent{}, err
		}
		if r, err = n.SendFile(ctx, path, to); err != nil {
			return gui.Sent{}, err
		}
	}
	return gui.Sent{File: name, To: r.To, Bytes: r.Bytes, Ms: r.Took.Milliseconds()}, nil
}

func (b *guiBackend) Received() ([]gui.Received, error) {
	e, err := load()
	if err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(e.cfg.DownloadDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []gui.Received
	for _, en := range ents {
		info, err := en.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		out = append(out, gui.Received{Name: en.Name(), Bytes: info.Size(), Time: info.ModTime().Unix()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time > out[j].Time })
	if len(out) > 30 {
		out = out[:30]
	}
	return out, nil
}

func (b *guiBackend) OpenFolder() error {
	e, err := load()
	if err != nil {
		return err
	}
	dir := e.cfg.DownloadDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	p, err := exec.LookPath("xdg-open")
	if err != nil {
		return errors.New("xdg-open fehlt – der Ordner liegt in " + dir)
	}
	c := exec.Command(p, dir)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

// ---- Bedienung ----

func (b *guiBackend) ToggleDictation(ctx context.Context) (string, error) {
	if !daemonRunning() {
		return "", errNoDaemon
	}
	var r node.DictationResult
	if err := callDaemon(ctl.Request{Cmd: "diktat"}, 5*time.Minute, &r); err != nil {
		return "", err
	}
	switch {
	case r.Phase == node.DictRecording:
		return "Aufnahme läuft (Mikro: " + micWord(r.Mic) + ") – noch einmal drücken zum Beenden", nil
	case r.Text != "":
		msg := fmt.Sprintf("eingefügt: %q (transkribiert auf %s)", r.Text, r.Server)
		if r.Note != "" {
			msg += " – " + r.Note
		}
		return msg, nil
	case r.Note != "":
		return r.Note, nil
	}
	return "Aufnahme beendet", nil
}

func (b *guiBackend) Lock(ctx context.Context) ([]string, []string, error) {
	if !daemonRunning() {
		return nil, nil, errNoDaemon
	}
	var r map[string][]string
	if err := callDaemon(ctl.Request{Cmd: "sperren"}, 15*time.Second, &r); err != nil {
		return nil, nil, err
	}
	return r["gesperrt"], r["fehlgeschlagen"], nil
}

func (b *guiBackend) SetPeerEdge(_ context.Context, name, what string) error {
	return setPeerEdgeQuiet(name, what)
}

func (b *guiBackend) SetEdge(ctx context.Context, what string) error {
	switch what {
	case config.EdgeSeamless, config.EdgeHold, config.EdgeToggle:
		e, err := load()
		if err != nil {
			return err
		}
		e.cfg.Edge = what
		if err := config.Save(e.dir, e.cfg); err != nil {
			return err
		}
	case "druecken", "loslassen", "wechseln":
	default:
		return fmt.Errorf("unbekannter Kantenmodus %q", what)
	}
	if !daemonRunning() {
		if what == "druecken" || what == "loslassen" || what == "wechseln" {
			return errNoDaemon
		}
		return nil // gespeichert; gilt beim nächsten Start
	}
	if err := callDaemon(ctl.Request{Cmd: "kante", Args: []string{what}}, 5*time.Second, nil); err != nil {
		return err
	}
	if what == "wechseln" { // „wechseln“ aus nahtlos schaltet auf umschalten; das bleibt über den Neustart
		var st node.Status
		callDaemon(ctlReq("status"), 2*time.Second, &st)
		if e, err := load(); err == nil && st.Edge != "" && e.cfg.Edge != st.Edge {
			e.cfg.Edge = st.Edge
			config.Save(e.dir, e.cfg)
		}
	}
	return nil
}

func (b *guiBackend) Settings() (config.Config, error) {
	e, err := load()
	if err != nil {
		return config.Config{}, err
	}
	return e.cfg, nil
}

func (b *guiBackend) SaveSettings(c config.Config) error {
	e, err := load()
	if err != nil {
		return err
	}
	c.Name = e.cfg.Name // der Name steckt im Zertifikat; ihn zu ändern hieße neu koppeln
	c.Edge = e.cfg.Edge // den Kantenmodus schaltet die Übersicht sofort; ein alter Stand der Seite überschreibt ihn nicht
	return config.Save(e.dir, c)
}

func (b *guiBackend) Service(ctx context.Context, action string) error {
	var args []string
	switch action {
	case "start", "stop", "restart":
		args = []string{"--user", action, "seamwalk.service"}
	case "aktivieren":
		args = []string{"--user", "enable", "--now", "seamwalk.service"}
	default:
		return fmt.Errorf("unbekannte Aktion %q", action)
	}
	out, err := exec.CommandContext(ctx, "systemctl", args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if strings.Contains(msg, "not found") || strings.Contains(msg, "does not exist") {
			return errors.New("die Dienst-Einheit ist nicht eingerichtet – im Terminal `seamwalk einrichten --dienst`")
		}
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

// Check lässt `seamwalk pruefen` laufen und liest die Zeilen: Die Prüfung gibt es nur an einer Stelle.
func (b *guiBackend) Check(ctx context.Context) ([]gui.CheckLine, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, exe, "pruefen")
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	out, _ := cmd.Output() // Ausgang 1 heißt „Punkte offen“, die Zeilen stehen trotzdem da
	return parseCheck(string(out)), nil
}

func parseCheck(out string) []gui.CheckLine {
	var lines []gui.CheckLine
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		l := strings.TrimRight(sc.Text(), " ")
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		kind := "kopf"
		switch {
		case strings.HasPrefix(t, "✓ "):
			kind, t = "ok", strings.TrimPrefix(t, "✓ ")
		case strings.HasPrefix(t, "✗ "):
			kind, t = "fehler", strings.TrimPrefix(t, "✗ ")
		case strings.HasPrefix(t, "! "):
			kind, t = "hinweis", strings.TrimPrefix(t, "! ")
		case strings.HasPrefix(t, "· "):
			kind, t = "info", strings.TrimPrefix(t, "· ")
		}
		lines = append(lines, gui.CheckLine{Kind: kind, Text: t})
	}
	// Die Schlusszeile („alles bereit“, „1 Punkt offen“) zeigt die Seite schon oben als Schild.
	if n := len(lines); n > 0 && lines[n-1].Kind == "kopf" {
		lines = lines[:n-1]
	}
	return lines
}

// ---- Befehl tray ----

func cmdTray(ctx context.Context, args []string) error {
	fs := newFlags("tray", "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	return runGUI(ctx, true, true, func(open func() error) {
		go runTray(ctx, open)
	})
}

// notify zeigt eine Meldung des Desktops (notify-send), wenn es sie gibt.
func notify(title, body string) {
	if p, err := exec.LookPath("notify-send"); err == nil {
		exec.Command(p, "-a", "seamwalk", title, body).Run()
	}
}

// runTray hält das Symbol im Systemabschnitt auf dem Stand des Dienstes.
func runTray(ctx context.Context, open func() error) {
	be := &guiBackend{}
	var cur gui.State
	var mu sync.Mutex
	menu := func() []tray.Item {
		mu.Lock()
		s := cur
		mu.Unlock()
		return trayMenu(s, open, be)
	}
	tr, err := tray.Start(ctx, tray.Options{Title: "seamwalk", OnActivate: func() { open() }, Menu: menu})
	if err != nil {
		fmt.Fprintln(os.Stderr, "seamwalk tray: kein Symbol möglich: "+err.Error()+" – die Oberfläche läuft trotzdem (seamwalk gui)")
		return
	}
	be.Follow(ctx, func(s gui.State) {
		mu.Lock()
		changed := trayLook(s) != trayLook(cur) || trayMenuKey(s) != trayMenuKey(cur)
		cur = s
		mu.Unlock()
		if changed {
			tr.SetLook(trayLook(s))
			tr.Refresh()
		}
	})
}

func trayLook(s gui.State) tray.Look {
	l := tray.Look{Down: !s.Running, Remote: s.Running && s.Active != "" && s.Active != s.Name}
	switch {
	case !s.Running:
		l.Tooltip = "Dienst läuft nicht"
	case l.Remote:
		l.Tooltip = "Maus bei " + s.Active
	default:
		l.Tooltip = "Maus ist hier"
	}
	return l
}

// trayMenuKey ändert sich genau dann, wenn das Menü anders aussieht.
func trayMenuKey(s gui.State) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%v|%s|%s|", s.Running, s.Active, s.Dictation)
	for _, n := range s.Neighbours {
		fmt.Fprintf(&b, "%s/%s/%v;", n.Name, n.Side, n.Online)
	}
	return b.String()
}

func trayMenu(s gui.State, open func() error, be *guiBackend) []tray.Item {
	items := []tray.Item{{ID: 1, Label: "seamwalk öffnen", Run: func() { open() }}, {ID: 2, Separator: true}}
	where := "Maus ist hier"
	switch {
	case !s.Running:
		where = "Dienst läuft nicht"
	case s.Active != "" && s.Active != s.Name:
		where = "Maus ist bei " + s.Active
	}
	items = append(items, tray.Item{ID: 3, Label: where, Disabled: true})
	for i, n := range s.Neighbours {
		dot := "○ "
		if n.Online {
			dot = "● "
		}
		items = append(items, tray.Item{ID: int32(10 + i), Label: dot + n.Name + " · " + n.Side, Disabled: true})
	}
	items = append(items, tray.Item{ID: 4, Separator: true})
	if s.Running {
		label := "Diktat starten"
		if s.Dictation == "nimmt auf" {
			label = "Diktat beenden und einfügen"
		}
		items = append(items,
			tray.Item{ID: 20, Label: label, Run: func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
				defer cancel()
				msg, err := be.ToggleDictation(ctx)
				if err != nil {
					msg = err.Error()
				}
				notify("Diktat", msg)
			}},
			tray.Item{ID: 21, Label: "Andere Rechner sperren", Run: func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				locked, failed, err := be.Lock(ctx)
				switch {
				case err != nil:
					notify("Sperren", err.Error())
				case len(failed) > 0:
					notify("Sperren", "nicht gesperrt: "+strings.Join(failed, ", "))
				case len(locked) > 0:
					notify("Sperren", "gesperrt: "+strings.Join(locked, ", "))
				}
			}})
	} else {
		items = append(items, tray.Item{ID: 22, Label: "Dienst starten", Run: func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := be.Service(ctx, "start"); err != nil {
				notify("Dienst", err.Error())
			}
		}})
	}
	return items
}
