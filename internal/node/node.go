// Package node ist der Dienst eines Rechners (`seamwalk dienst`): Er nimmt Anfragen gekoppelter Rechner über
// den eigenen Kanal an, beobachtet die Zwischenablage, führt das Diktat, setzt die Randstreifen für die Maus und
// meldet den Zustand an Anzeige und Befehle.
//
// Wer gerade „aktiv“ ist (die Maus hat), erfährt der Dienst vom Besuchs-Controller (internal/visit): Geht der Zeiger
// über eine Kante, ist der Nachbar aktiv; der Empfänger sagt es den übrigen Nachbarn, kommt die Maus zurück, sagt es
// der Sender allen.
package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/lippistudio/seamwalk/internal/channel"
	"github.com/lippistudio/seamwalk/internal/clip"
	"github.com/lippistudio/seamwalk/internal/config"
	"github.com/lippistudio/seamwalk/internal/desktop"
	"github.com/lippistudio/seamwalk/internal/dictation"
	"github.com/lippistudio/seamwalk/internal/discovery"
	"github.com/lippistudio/seamwalk/internal/edge"
	"github.com/lippistudio/seamwalk/internal/identity"
	"github.com/lippistudio/seamwalk/internal/input"
	"github.com/lippistudio/seamwalk/internal/pairing"
	"github.com/lippistudio/seamwalk/internal/trust"
	"github.com/lippistudio/seamwalk/internal/visit"
)

// Options baut einen Knoten.
type Options struct {
	Cfg   config.Config
	ID    *identity.Identity
	Store *trust.Store
	Desk  *desktop.Desktop
	// Input fängt Maus und Tastatur ab und spielt sie ein; nil = dieser Rechner wird nur gesteuert (oder hat keinen
	// unterstützten Desktop) und kann die Maus nicht weitergeben.
	Input input.Backend
	// ReleaseKey ist die Notbremse-Taste (evdev-Code), 0 = keine.
	ReleaseKey uint32
	ReleaseEsc bool // dreimal Esc als zweite Notbremse
	// Backend fürs Diktat auf diesem Rechner; nil = keins (BackendErr sagt, warum).
	Backend    dictation.Backend
	BackendErr error
	Log        *log.Logger
	TempDir    string
	// Resolve sucht gekoppelte Rechner im Netz (mDNS bzw. Tailscale), wenn ein Nachbar nach mehreren Pings nicht
	// antwortet. nil = keine neue Suche.
	Resolve func(context.Context) ([]discovery.Found, error)
}

// Node ist ein laufender Dienst.
type Node struct {
	// firstPing schließt pingLoop nach der ersten Runde; Tests warten darauf, damit diese Runde nicht später
	// neben ihren eigenen PingAll-Aufrufen läuft.
	firstPing chan struct{}
	cfg       config.Config
	id        *identity.Identity
	store     *trust.Store
	desk      *desktop.Desktop
	vis       *visit.Controller
	keymaps   bool // das Eingabe-Backend kann die Belegung des Senders übernehmen
	backend   dictation.Backend
	backErr   error
	log       *log.Logger
	tmp       string

	resolve     func(context.Context) ([]discovery.Found, error)
	visPrev     visit.State       // letzter gemeldeter Besuchsstand
	activeSeq   uint64            // Zähler für „wer ist aktiv“: der höhere gewinnt, unabhängig von Uhren
	lastVisited string            // der Nachbar, bei dem die Maus zuletzt war (Ziel für `senden` ohne --an)
	misses      map[string]int    // verpasste Pings in Folge je Nachbar
	drift       map[string]string // Nachbar → Hinweis, wenn er die Anordnung anders sieht

	maxRecord time.Duration // Aufnahmegrenze, 0 = dictation.MaxRecording (Tests setzen weniger)

	client *channel.Client
	server *channel.Server
	clip   *clip.Sync
	edge   *edge.Mode

	mu         sync.Mutex
	active     string
	dict       dictState
	online     map[string]bool
	canInput   map[string]bool // Nachbar meldet im Ping, dass er die Maus empfangen kann
	canKeymap  map[string]bool // Nachbar meldet im Ping, dass er die Tastaturbelegung des Senders annimmt
	canCorner  map[string]bool // Nachbar meldet im Ping, dass er Übergänge über Eck kennt (ueber_eck=ja)
	subs       map[chan Status]struct{}
	recordings map[string]*recording
	recMu      sync.Mutex // macht Prüfen, Starten und Eintragen einer Nachbar-Aufnahme zu einem Schritt
	clipSent   int
	clipRecv   int
}

// privateTempDir ist der Ordner für Aufnahmen: nur für diesen Nutzer lesbar (0700), nicht das gemeinsame /tmp.
// Aufnahme-Programme legen ihre Datei mit eigenen Rechten an; der Ordner hält sie trotzdem privat. Reste eines
// abgebrochenen Laufs werden beim Start gelöscht.
func privateTempDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("Ordner für Aufnahmen: %w", err)
	}
	d := filepath.Join(base, "seamwalk", "aufnahme")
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

type recording struct {
	path string
	stop func() error
}

type dictState struct {
	phase    string // bereit, nimmt auf, transkribiert
	micNode  string
	stopSelf func() error
	path     string
}

// Diktat-Phasen.
const (
	DictReady        = "bereit"
	DictRecording    = "nimmt auf"
	DictTranscribing = "transkribiert"
)

// New baut einen Knoten und meldet alle Anfragen an.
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
		online: map[string]bool{}, canInput: map[string]bool{}, canKeymap: map[string]bool{}, canCorner: map[string]bool{}, subs: map[chan Status]struct{}{}, recordings: map[string]*recording{},
	}
	if o.Cfg.Seat {
		n.activeSeq = 1 // der Platz-Rechner gilt zu Beginn als aktiv; die anderen lernen es beim ersten Ping
	}
	if o.Input != nil {
		_, n.keymaps = o.Input.(input.Keymapper)
		n.vis = visit.New(visit.Config{
			Backend:    o.Input,
			Neighbors:  n.neighbourSides,
			Allowed:    n.sideOpen,
			Dial:       n.dialInput,
			Log:        func(f string, a ...any) { n.log.Printf(f, a...) },
			Notify:     n.onVisit,
			ReleaseKey: o.ReleaseKey,
			ReleaseEsc: o.ReleaseEsc,
			SendKeymap: n.takesKeymap,
		})
		n.server.HandleStream("eingabe", func(ctx context.Context, from trust.Peer, _ map[string]string, conn net.Conn) {
			n.vis.Accept(ctx, from.Name, conn)
		})
	}
	n.server.Rejected = func(remote string, err error) {
		n.log.Printf("abgewiesen: %s – %v", remote, err)
	}
	n.server.Handle("ping", n.handlePing)
	n.server.Handle("zwischenablage", n.handleClip)
	n.server.Handle("datei", n.handleFile)
	n.server.Handle("transkribieren", n.handleTranscribe)
	n.server.Handle("aufnahme", n.handleRecord)
	n.server.Handle("aktiv", n.handleActive)
	n.server.Handle("anordnen", n.handleArrange)
	n.server.Handle("einfuegen", n.handleInsert)
	n.server.Handle("sperren", n.handleLock)
	n.server.Handle("abmelden", n.handleFarewell)
	return n, nil
}

// Name liefert den Rechnernamen.
func (n *Node) Name() string { return n.cfg.Name }

// Store liefert die Vertrauensliste.
func (n *Node) Store() *trust.Store { return n.store }

// Run bedient den eigenen Kanal auf ln und beobachtet die Zwischenablage, bis ctx endet.
func (n *Node) Run(ctx context.Context, ln net.Listener) error {
	errc := make(chan error, 1)
	go func() { errc <- n.server.Serve(ctx, ln) }()
	if n.cfg.ClipSync && n.desk != nil && n.desk.Clipboard != nil {
		go func() {
			// Was schon vor dem Start in der Zwischenablage liegt, wird nicht geschickt, auch wenn der Desktop es beim
			// Start einmal als „neu“ meldet.
			if it, err := n.desk.Clipboard.Read(ctx); err == nil {
				n.clip.Baseline(it)
			}
			err := n.desk.Clipboard.Watch(ctx, func() { n.onLocalClipboard(ctx) })
			if err != nil && ctx.Err() == nil {
				n.log.Printf("Zwischenablage beobachten: %v", err)
			}
		}()
	}
	if n.vis != nil {
		go func() {
			if err := n.vis.Run(ctx); err != nil && ctx.Err() == nil {
				n.log.Printf("Eingabe: %v", err)
				// Ohne Eingabekern ist die Maus-Weitergabe tot: Dienst beenden, systemd startet ihn neu.
				select {
				case errc <- fmt.Errorf("Eingabe beendet: %w", err):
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

func (n *Node) pingLoop(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	first := true
	for {
		n.PingAll(ctx)
		n.refreshEdges()
		if first {
			close(n.firstPing)
			first = false
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// PingAll fragt alle Nachbarn an und merkt sich, wer erreichbar ist. Liefert die Antwortzeiten.
func (n *Node) PingAll(ctx context.Context) map[string]time.Duration {
	res := map[string]time.Duration{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, p := range n.store.List() {
		wg.Add(1)
		go func(p trust.Peer) {
			defer wg.Done()
			start := time.Now()
			cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			hdr, _, err := n.client.Call(cctx, p, "ping", n.pingMeta(), nil, 0, 1<<10)
			cancel()
			if err == nil {
				n.learnSeat(p.Name, hdr.Meta["platz"])
				n.learnActive(hdr.Meta["aktiv"], hdr.Meta["aktiv_zaehler"])
				n.noteSideDrift(p, hdr.Meta["seite_von_dir"], hdr.Meta["seite_bei_dir"], hdr.Meta["seite_zeit"])
				n.setCanCorner(p.Name, hdr.Meta["ueber_eck"] == "ja")
				n.setCanInput(p.Name, hdr.Meta["eingabe"] == "ja")
				n.setCanKeymap(p.Name, hdr.Meta["belegung"] == "ja")
			}
			mu.Lock()
			if err == nil {
				res[p.Name] = time.Since(start)
			}
			mu.Unlock()
			n.setOnline(p.Name, err == nil)
			n.noteMiss(ctx, p, err != nil)
		}(p)
	}
	wg.Wait()
	n.resetActiveIfLost()
	return res
}

// noteMiss zählt verpasste Pings. Nach drei in Folge (und dann alle drei) sucht der Dienst den Nachbarn im Netz
// unter seinem Namen neu: Haben beide Rechner eine neue Adresse bekommen, kennt keiner den Weg zum anderen, und
// ein Ping kann sie nicht mehr nachtragen. Ob der Fund echt ist, prüft der nächste Ping – er kommt nur mit dem
// gespeicherten Fingerabdruck durch.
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
		n.log.Printf("%s im Netz suchen: %v", p.Name, err)
		return
	}
	for _, f := range found {
		if f.Name == p.Name && f.Addr != "" && f.Addr != p.Addr {
			n.log.Printf("%s antwortet nicht mehr unter %s, im Netz gefunden unter %s", p.Name, p.Addr, f.Addr)
			n.learnEndpoint(p.Name, f.Addr, strconv.Itoa(p.Port))
			return
		}
	}
}

// looksOff sagt, ob ein Nachbar zwei Pings in Folge verpasst hat.
func (n *Node) looksOff(name string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.misses[name] >= 2
}

// resetActiveIfLost holt „wer hat die Maus“ zurück, wenn der als aktiv gemeldete Nachbar zwei Pings in Folge verpasst
// hat: Ein zugeklappter Laptop hat die Maus nicht mehr. Ein Rechner, mit dem dieser hier nicht gekoppelt ist, bleibt
// unbeurteilt; dessen Nachbarn sagen es über den Zähler im Ping.
func (n *Node) resetActiveIfLost() {
	n.mu.Lock()
	active := n.active
	gone := active != "" && active != n.cfg.Name && n.misses[active] >= 2
	n.mu.Unlock()
	if gone {
		n.dropActive(active)
	}
}

// dropActive gibt die Maus an den Sitz-Rechner (sonst an diesen Rechner) zurück, falls name sie gerade hat. Der
// erhöhte Zähler trägt das über die Pings zu den anderen.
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
	n.log.Printf("%s hat die Maus nicht mehr (nicht erreichbar oder entkoppelt) – zurück auf %s", name, back)
	n.setActive(back)
	n.mu.Lock()
	if n.lastVisited == name {
		n.lastVisited = ""
	}
	n.mu.Unlock()
	n.refreshEdges()
}

// setCanInput merkt sich, ob der Nachbar die Maus empfangen kann; nur dann öffnet sich die Kante zu ihm.
func (n *Node) setCanInput(name string, can bool) {
	n.mu.Lock()
	changed := n.canInput[name] != can
	n.canInput[name] = can
	n.mu.Unlock()
	if changed {
		n.refreshEdges()
	}
}

// setCanKeymap merkt sich, ob der Nachbar die Tastaturbelegung des Senders annimmt.
func (n *Node) setCanKeymap(name string, can bool) {
	n.mu.Lock()
	n.canKeymap[name] = can
	n.mu.Unlock()
}

// setCanCorner merkt sich, ob der Nachbar Übergänge über Eck kennt.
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

// takesKeymap sagt dem Besuch, ob er die Belegung mitschicken darf.
func (n *Node) takesKeymap(name string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.canKeymap[name]
}

func (n *Node) setOnline(name string, on bool) {
	n.mu.Lock()
	changed := n.online[name] != on
	n.online[name] = on
	n.mu.Unlock()
	if changed {
		n.publish()
		n.refreshEdges() // die Kante zu diesem Nachbarn öffnet oder schließt mit seiner Erreichbarkeit
	}
}

// ---- Status ----

// Neighbour ist ein Nachbar im Status.
type Neighbour struct {
	Name   string `json:"name"`
	Side   string `json:"seite"`
	Online bool   `json:"erreichbar"`
	Seat   bool   `json:"platz,omitempty"`
	Edge   string `json:"kante,omitempty"` // eigener Modus des Übergangs dorthin; leer = wie alle
	Open   bool   `json:"offen"`           // der Übergang dorthin ist nach seinem Modus gerade offen
}

// Status ist der Zustand für Anzeige und `seamwalk status`.
type Status struct {
	Name       string      `json:"rechner"`
	Active     string      `json:"aktiv"`
	Mic        string      `json:"mikro"`
	Edge       string      `json:"kante"`
	EdgeOpen   bool        `json:"kante_offen"`
	Dictation  string      `json:"diktat"`
	Desktop    string      `json:"desktop"`
	Neighbours []Neighbour `json:"nachbarn"`
	ClipSent   int         `json:"zwischenablage_gesendet"`
	ClipRecv   int         `json:"zwischenablage_empfangen"`
}

// Status liefert den aktuellen Zustand.
func (n *Node) Status() Status {
	n.mu.Lock()
	defer n.mu.Unlock()
	st := Status{
		Name: n.cfg.Name, Active: n.active, Mic: n.cfg.Dictation.Mic,
		Edge: n.edge.Kind(), EdgeOpen: n.edge.Open(), Dictation: n.dict.phase,
		ClipSent: n.clipSent, ClipRecv: n.clipRecv,
	}
	if n.desk != nil {
		st.Desktop = n.desk.Name
	}
	for _, p := range n.store.List() {
		st.Neighbours = append(st.Neighbours, Neighbour{Name: p.Name, Side: string(p.Side), Online: n.online[p.Name], Seat: p.Seat,
			Edge: p.Edge, Open: n.edge.Allowed(p, n.cfg.Seat)})
	}
	return st
}

// Subscribe liefert Statusänderungen, bis cancel aufgerufen wird. Der erste Wert kommt sofort.
func (n *Node) Subscribe() (<-chan Status, func()) {
	ch := make(chan Status, 8)
	n.mu.Lock()
	n.subs[ch] = struct{}{}
	n.mu.Unlock()
	ch <- n.Status()
	return ch, func() {
		n.mu.Lock()
		delete(n.subs, ch)
		n.mu.Unlock()
	}
}

func (n *Node) publish() {
	st := n.Status()
	n.mu.Lock()
	defer n.mu.Unlock()
	for ch := range n.subs {
		select {
		case ch <- st:
		default: // langsamer Leser verpasst Zwischenstände, nie den Dienst
		}
	}
}

func (n *Node) setActive(name string) {
	n.mu.Lock()
	changed := n.active != name
	n.active = name
	if changed { // nur eine echte Änderung zählt hoch: sonst überholt ein Empfänger den Zähler seines Senders
		n.activeSeq++
	}
	if name != n.cfg.Name {
		n.lastVisited = name
	}
	n.mu.Unlock()
	if changed {
		n.publish()
	}
}

// ---- Anfragen ----

func (n *Node) handlePing(_ context.Context, r *channel.Request) channel.Response {
	n.learnEndpoint(r.From.Name, r.RemoteHost, r.Meta["port"])
	n.setOnline(r.From.Name, true)
	n.learnSeat(r.From.Name, r.Meta["platz"])
	n.learnActive(r.Meta["aktiv"], r.Meta["aktiv_zaehler"])
	n.setCanInput(r.From.Name, r.Meta["eingabe"] == "ja")
	n.setCanKeymap(r.From.Name, r.Meta["belegung"] == "ja")
	n.setCanCorner(r.From.Name, r.Meta["ueber_eck"] == "ja")
	meta := n.pingMeta()
	meta["name"] = n.cfg.Name
	// Wo ich den Anfragenden sehe: Er gleicht es mit seiner eigenen Anordnung ab.
	if p, ok := n.store.Get(r.From.Name); ok {
		meta["seite_von_dir"] = string(p.Side)
		meta["seite_bei_dir"] = string(p.There()) // wo ich mich bei dir sehe (über Eck nicht die Gegenseite)
		meta["seite_zeit"] = strconv.FormatInt(p.SideSet, 10)
	}
	return channel.Response{Meta: meta}
}

func (n *Node) pingMeta() map[string]string {
	n.mu.Lock()
	active, seq := n.active, n.activeSeq
	n.mu.Unlock()
	m := map[string]string{
		"aktiv":         active,
		"aktiv_zaehler": strconv.FormatUint(seq, 10),
		"platz":         strconv.FormatBool(n.cfg.Seat),
		"port":          strconv.Itoa(n.cfg.Port),
		"eingabe":       map[bool]string{true: "ja", false: "nein"}[n.vis != nil], // kann dieser Rechner die Maus empfangen?
		"ueber_eck":     "ja",                                                     // kennt Übergänge über Eck (seite_bei_dir, anordnen drueben)
	}
	if n.keymaps && n.vis != nil {
		m["belegung"] = "ja" // nimmt die Tastaturbelegung des Senders an (wire.TKeymap)
	}
	return m
}

// learnEndpoint hält Adresse und Ports eines Nachbarn aktuell: Ein gekoppelter Rechner, der sich mit gültigem
// Zertifikat meldet, ist unter seiner Absender-IP und den Ports aus seinem Ping erreichbar – auch wenn der Router
// ihm eine neue Adresse gegeben hat.
// raiseSeq hebt den Zähler auf mindestens den Wert des Absenders, damit der nächste Wechsel höher zählt als alles, was
// er schon kannte.
func (n *Node) raiseSeq(seqStr string) {
	if seq, err := strconv.ParseUint(seqStr, 10, 64); err == nil {
		n.mu.Lock()
		if seq > n.activeSeq {
			n.activeSeq = seq
		}
		n.mu.Unlock()
	}
}

// learnActive übernimmt, wer laut Nachbar aktiv ist, wenn dessen Zähler höher ist als der eigene. So erfährt auch
// ein Rechner, der nicht direkt mit dem neuen Rechner gekoppelt ist (b in b–a–c), wo die Maus ist.
func (n *Node) learnActive(name, seqStr string) {
	seq, err := strconv.ParseUint(seqStr, 10, 64)
	if err != nil || !trust.ValidName(name) {
		return
	}
	n.mu.Lock()
	if seq < n.activeSeq || (seq == n.activeSeq && name <= n.active) {
		n.mu.Unlock()
		return // gleicher Zähler: der größere Name gewinnt, damit beide Seiten sich einigen
	}
	if n.cfg.Seat && name != n.cfg.Name && n.visPrev.SendingTo == "" && n.visPrev.ReceivingFrom == "" {
		// Am Platz-Rechner ohne laufenden Besuch ist die Maus hier, ganz gleich, was ein Nachbar noch glaubt (etwa nach
		// Entkoppeln und erneutem Koppeln). Der Zähler zieht über den eigenen Wert hinaus, damit auch er es lernt.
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
			n.refreshEdges() // die Maus ist wieder hier: ein Nachbar meldet es mit höherem Zähler
		}
	}
}

func (n *Node) learnEndpoint(name, host, port string) {
	p, ok := n.store.Get(name)
	if !ok {
		return
	}
	q := p
	if host != "" && net.ParseIP(host) != nil && !net.ParseIP(host).IsUnspecified() {
		q.Addr = host
	}
	if v, err := strconv.Atoi(port); err == nil && v > 0 && v < 65536 {
		q.Port = v
	}
	if q.Addr == p.Addr && q.Port == p.Port {
		return
	}
	if err := n.store.Update(name, func(x *trust.Peer) { x.Addr, x.Port = q.Addr, q.Port }); err != nil {
		n.log.Printf("neue Adresse von %s speichern: %v", name, err)
		return
	}
	n.log.Printf("%s ist jetzt unter %s erreichbar", name, net.JoinHostPort(q.Addr, strconv.Itoa(q.Port)))
}

// SideMismatch sagt auf Deutsch, wenn der Nachbar p die Anordnung anders sieht als dieser Rechner (self). theirView
// ist die Seite, auf der p diesen Rechner sieht (passend: p.There()); theirThere die Seite, auf der p sich hier sieht
// (passend: p.Side; leer bei älteren Versionen, die nur die Gegenseite kennen). "" = stimmt oder unbekannt.
func SideMismatch(self string, p trust.Peer, theirView, theirThere string) string {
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
	cmd := fmt.Sprintf("seamwalk anordnen %s %s", p.Name, mine)
	if mine.Opposite() != their {
		cmd += " --drueben " + string(their)
	}
	return fmt.Sprintf("%s sieht die Anordnung anders: dort %s, hier %s – abgleichen mit `%s`",
		p.Name, sidePhrase(self, p.Name, their), sidePhrase(p.Name, self, p.Side), cmd)
}

// sidePhrase sagt, wo who von other aus steht: "a steht links von b", "a steht oberhalb von b".
func sidePhrase(who, other string, side trust.Side) string {
	switch side {
	case trust.Top:
		return fmt.Sprintf("steht %s oberhalb von %s", who, other)
	case trust.Bottom:
		return fmt.Sprintf("steht %s unterhalb von %s", who, other)
	}
	return fmt.Sprintf("steht %s %s von %s", who, side, other)
}

// noteSideDrift gleicht die Anordnung mit einem Nachbarn ab, der sie anders sieht (etwa weil er beim Umstellen aus
// war): Die neuere Einstellung gilt. Ist die des Nachbarn neuer, übernimmt dieser Rechner sie; ist die eigene neuer,
// übernimmt der Nachbar sie bei seinem nächsten Ping. Ohne Zeitangabe (ältere Version) bleibt es bei einem Hinweis.
func (n *Node) noteSideDrift(p trust.Peer, theirView, theirThere, theirTime string) {
	msg := SideMismatch(n.cfg.Name, p, theirView, theirThere)
	if msg != "" {
		their, _ := trust.ParseSide(theirView)
		mine := their.Opposite()
		if t, err := trust.ParseSide(theirThere); err == nil {
			mine = t
		}
		at, _ := strconv.ParseInt(theirTime, 10, 64)
		if other := n.sideHolder(mine, p.Name); other != "" && at > p.SideSet {
			msg += fmt.Sprintf(" (nicht übernommen: hier steht %s schon %s)", other, mine)
		} else if at > p.SideSet {
			if err := n.store.Update(p.Name, func(x *trust.Peer) { x.Side, x.SideThere, x.SideSet = mine, trust.ThereFor(mine, their), at }); err == nil {
				q, _ := n.store.Get(p.Name)
				n.refreshEdges()
				n.publish()
				n.log.Printf("%s hat die Anordnung geändert – übernommen: %s", p.Name, sidePhrase(p.Name, n.cfg.Name, q.Side))
				if n.desk != nil {
					n.desk.Notify("Anordnung übernommen", sidePhrase(p.Name, n.cfg.Name, q.Side))
				}
				msg = ""
			}
		} else if at != 0 && at < p.SideSet {
			msg = "" // der Nachbar zieht beim nächsten Ping nach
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

// learnSeat übernimmt, ob ein Nachbar der Platz-Rechner ist; die Einstellung kann sich nach dem Koppeln ändern.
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
		n.refreshEdges()
		n.publish()
	}
}

func readAll(r *channel.Request, max int64) ([]byte, error) {
	if r.Length > max {
		return nil, fmt.Errorf("zu groß: %d Bytes (Grenze %d)", r.Length, max)
	}
	return io.ReadAll(io.LimitReader(r.Body, max))
}

// ---- Zwischenablage ----

func (n *Node) onLocalClipboard(ctx context.Context) {
	it, err := n.desk.Clipboard.Read(ctx)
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

// ---- Dateien ----

// SafeName macht aus einem übertragenen Dateinamen einen Namen ohne Pfad. Leer heißt: nicht annehmbar.
func SafeName(name string) string {
	// „\“ gilt als Trenner, auch wenn es unter Linux ein gewöhnliches Zeichen ist: lieber ein gekürzter Name als ein
	// Ausbruch aus dem Zielordner, falls der Absender einen anderen Pfadstil schickt (Eigenschaft „Pfad-Ausbruch“).
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if strings.Trim(name, ".") == "" { // leer, „.“, „..“ und jede reine Punktfolge
		return ""
	}
	if len(name) > 200 {
		ext := filepath.Ext(name)
		if len(ext) > 20 {
			ext = ""
		}
		cut := 200 - len(ext)
		for cut > 0 && !utf8.RuneStart(name[cut]) {
			cut-- // nicht mitten in einem Zeichen schneiden
		}
		name = name[:cut] + ext
	}
	return name
}

// freePath liefert dir/name oder dir/name (2), (3) … , je nachdem, was frei ist.
func freePath(dir, name string) (string, *os.File, error) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if strings.Trim(stem, ".") == "" {
		stem, ext = name, "" // "..txt": die Endung gehört zum Namen, sonst entsteht ". (2).txt"
	}
	for i := 1; i < 1000; i++ {
		cand := name
		if i > 1 {
			cand = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		p := filepath.Join(dir, cand)
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			return p, f, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", nil, err
		}
	}
	return "", nil, errors.New("kein freier Dateiname")
}

func (n *Node) handleFile(ctx context.Context, r *channel.Request) channel.Response {
	name := SafeName(r.Meta["name"])
	if name == "" {
		return channel.Response{Err: fmt.Errorf("ungültiger Dateiname %q", r.Meta["name"])}
	}
	dir := n.cfg.DownloadDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return channel.Response{Err: err}
	}
	path, f, err := freePath(dir, name)
	if err != nil {
		return channel.Response{Err: err}
	}
	written, err := io.Copy(f, r.Body)
	cerr := f.Close()
	if err == nil {
		err = cerr
	}
	if err == nil && written != r.Length {
		err = fmt.Errorf("unvollständig: %d von %d Bytes", written, r.Length)
	}
	if err != nil {
		os.Remove(path)
		return channel.Response{Err: err}
	}
	// Ergebnis muss im Zielordner liegen – sonst stimmt etwas mit SafeName nicht.
	if rel, err := filepath.Rel(dir, path); err != nil || escapesDir(rel) {
		os.Remove(path)
		return channel.Response{Err: errors.New("Pfad außerhalb des Zielordners")}
	}
	n.log.Printf("Datei von %s: %s (%d Bytes)", r.From.Name, path, written)
	if n.desk != nil {
		n.desk.Notify("Datei von "+r.From.Name, filepath.Base(path))
	}
	return channel.Response{Meta: map[string]string{"pfad": path}}
}

// escapesDir sagt, ob ein relativer Pfad aus seinem Ordner hinausführt. Eine Datei namens "..txt" tut das nicht.
func escapesDir(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// SendResult ist das Ergebnis einer übertragenen Datei.
type SendResult struct {
	File   string        `json:"datei"`
	To     string        `json:"an"`
	Remote string        `json:"pfad"`
	Bytes  int64         `json:"bytes"`
	Took   time.Duration `json:"dauer_ns"`
}

// Target liefert den Nachbarn für „schick es dorthin, wo die Maus ist“.
func (n *Node) Target(to string) (trust.Peer, error) {
	if to != "" {
		p, ok := n.store.Get(to)
		if !ok {
			return trust.Peer{}, fmt.Errorf("%q ist nicht gekoppelt – `seamwalk nachbarn` zeigt die gekoppelten", to)
		}
		return p, nil
	}
	n.mu.Lock()
	active, last := n.active, n.lastVisited
	n.mu.Unlock()
	if active != n.cfg.Name {
		if p, ok := n.store.Get(active); ok && !n.looksOff(p.Name) {
			return p, nil
		}
	}
	peers := n.store.List()
	if len(peers) == 1 {
		return peers[0], nil
	}
	// Die Maus ist hier: Dateien gehen dorthin, wo sie zuletzt war – solange dieser Rechner antwortet.
	if p, ok := n.store.Get(last); ok && !n.looksOff(p.Name) {
		return p, nil
	}
	if len(peers) == 0 {
		return trust.Peer{}, errors.New("noch kein Rechner gekoppelt – `seamwalk koppeln`")
	}
	var up []trust.Peer
	for _, p := range peers {
		if !n.looksOff(p.Name) {
			up = append(up, p)
		}
	}
	if len(up) == 1 {
		return up[0], nil
	}
	if len(up) == 0 {
		var names []string
		for _, p := range peers {
			names = append(names, p.Name)
		}
		sort.Strings(names)
		return trust.Peer{}, fmt.Errorf("kein Nachbar erreichbar (%s aus)", strings.Join(names, ", "))
	}
	if p, ok := n.store.Get(last); ok {
		return trust.Peer{}, fmt.Errorf("%s ist aus – mit --an NAME sagen, wohin", p.Name)
	}
	return trust.Peer{}, errors.New("die Maus ist auf diesem Rechner – mit --an NAME sagen, wohin")
}

// SendFile schickt eine Datei an to ("" = aktiver Rechner).
func (n *Node) SendFile(ctx context.Context, path, to string) (SendResult, error) {
	p, err := n.Target(to)
	if err != nil {
		return SendResult{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return SendResult{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return SendResult{}, err
	}
	if st.IsDir() {
		return SendResult{}, fmt.Errorf("%s ist ein Ordner – Ordner werden nicht geschickt", path)
	}
	start := time.Now()
	hdr, _, err := n.client.Call(ctx, p, "datei", map[string]string{"name": filepath.Base(path)}, f, st.Size(), 1<<10)
	if err != nil {
		return SendResult{}, err
	}
	return SendResult{File: path, To: p.Name, Remote: hdr.Meta["pfad"], Bytes: st.Size(), Took: time.Since(start)}, nil
}

// ---- Betreten und Anordnung ----

// announceActive sagt allen außer from, dass jetzt dieser Rechner aktiv ist.
func (n *Node) announceActive(ctx context.Context, from string) {
	for _, p := range n.store.List() {
		if p.Name == from {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		n.mu.Lock()
		seq := n.activeSeq
		n.mu.Unlock()
		n.client.Call(cctx, p, "aktiv", map[string]string{"name": n.cfg.Name, "aktiv_zaehler": strconv.FormatUint(seq, 10)}, nil, 0, 1<<10)
		cancel()
	}
}

func (n *Node) handleActive(_ context.Context, r *channel.Request) channel.Response {
	name := r.Meta["name"]
	if name != r.From.Name { // jeder darf nur sich selbst als aktiv melden
		return channel.Response{Err: errors.New("nur der Rechner selbst meldet sich aktiv")}
	}
	n.raiseSeq(r.Meta["aktiv_zaehler"])
	n.setActive(name)
	return channel.Response{}
}

// Arrange setzt die Seite eines Nachbarn und sagt dem Nachbarn, wo dieser Rechner bei ihm steht. there ist die Kante
// drüben; leer oder die Gegenseite heißt: wie üblich gegenüber. Über Eck (etwa hier links, drüben unten) geht nur zu
// einem Nachbarn, der im Ping „ueber_eck=ja“ meldet, sonst würde er die Anordnung beim nächsten Abgleich zurückdrehen.
func (n *Node) Arrange(ctx context.Context, name string, side, there trust.Side) error {
	there = trust.ThereFor(side, there)
	if there != "" && !n.takesCorner(name) {
		return fmt.Errorf("%s meldet keinen Übergang über Eck (älteres seamwalk oder gerade nicht erreichbar) – nichts geändert", name)
	}
	before, ok := n.store.Get(name)
	if !ok {
		return fmt.Errorf("%q ist nicht gekoppelt", name)
	}
	now := time.Now().UnixMilli()
	if err := n.store.Update(name, func(p *trust.Peer) { p.Side, p.SideThere, p.SideSet = side, there, now }); err != nil {
		return err
	}
	p, _ := n.store.Get(name)
	n.refreshEdges()
	n.publish()
	meta := map[string]string{"seite": string(p.There()), "zeit": strconv.FormatInt(now, 10)}
	if there != "" {
		meta["drueben"] = string(side)
	}
	_, _, err := n.client.Call(ctx, p, "anordnen", meta, nil, 0, 1<<10)
	var refused *channel.RemoteError
	if errors.As(err, &refused) { // der Nachbar hat abgelehnt (etwa: dort steht schon einer): hier zurücknehmen
		n.store.Update(name, func(x *trust.Peer) { x.Side, x.SideThere, x.SideSet = before.Side, before.SideThere, before.SideSet })
		n.refreshEdges()
		n.publish()
		return fmt.Errorf("%v – nichts geändert", err)
	}
	if err != nil {
		return fmt.Errorf("hier eingetragen; %v – %s übernimmt die Anordnung beim nächsten Ping von selbst, sobald er wieder da ist", err, name)
	}
	return nil
}

// handleFarewell: Ein gekoppelter Nachbar hat uns vergessen und sagt es. Wir vergessen ihn auch, statt auf Dauer
// halb gekoppelt zu bleiben. Der Aufruf kommt nur über den geprüften Kanal,
// also vom Nachbarn selbst.
func (n *Node) handleFarewell(_ context.Context, r *channel.Request) channel.Response {
	p, ok := n.store.Get(r.From.Name)
	if !ok {
		return channel.Response{}
	}
	if err := n.store.Remove(p.Name); err != nil {
		return channel.Response{Err: err}
	}
	n.log.Printf("%s hat uns entkoppelt – hier ebenfalls vergessen", p.Name)
	if n.desk != nil {
		n.desk.Notify("seamwalk", p.Name+" hat die Kopplung beendet")
	}
	n.forget(p, "hat die Kopplung beendet")
	n.refreshEdges()
	n.publish()
	return channel.Response{}
}

// sideHolder nennt den Nachbarn außer except, der hier an side steht ("" = frei).
func (n *Node) sideHolder(side trust.Side, except string) string {
	for _, q := range n.store.List() {
		if q.Name != except && q.Side == side {
			return q.Name
		}
	}
	return ""
}

func (n *Node) handleArrange(_ context.Context, r *channel.Request) channel.Response {
	side, err := trust.ParseSide(r.Meta["seite"])
	if err != nil {
		return channel.Response{Err: err}
	}
	there := side.Opposite()
	if d := r.Meta["drueben"]; d != "" {
		if there, err = trust.ParseSide(d); err != nil {
			return channel.Response{Err: err}
		}
	}
	at, err := strconv.ParseInt(r.Meta["zeit"], 10, 64)
	if err != nil || at <= 0 {
		at = time.Now().UnixMilli()
	}
	// An einer Kante steht nur ein Rechner: Ein Nachbar darf uns keinen anderen von seiner Kante schieben.
	if other := n.sideHolder(side, r.From.Name); other != "" {
		return channel.Response{Err: fmt.Errorf("%s steht bei %s schon %s", other, n.cfg.Name, side)}
	}
	if err := n.store.Update(r.From.Name, func(p *trust.Peer) { p.Side, p.SideThere, p.SideSet = side, trust.ThereFor(side, there), at }); err != nil {
		return channel.Response{Err: err}
	}
	n.refreshEdges()
	n.publish()
	return channel.Response{}
}

// ---- Eingabe und Kanten ----

// toInput übersetzt die Anordnung in eine Bildschirmkante.
func toInput(s trust.Side) input.Side {
	switch s {
	case trust.Left:
		return input.Left
	case trust.Right:
		return input.Right
	case trust.Top:
		return input.Top
	}
	return input.Bottom
}

// neighbourSides sagt, wer an welcher Kante steht.
func (n *Node) neighbourSides() map[input.Side]string {
	m := map[input.Side]string{}
	for _, p := range n.store.List() {
		m[toInput(p.Side)] = p.Name
	}
	return m
}

// sideOpen sagt, ob die Kante side nach dem Kantenmodus offen ist.
// Eine Kante zu einem Nachbarn, der nicht auf den letzten Ping geantwortet hat, bleibt zu: Sonst fängt jede Berührung
// die Maus ein und gibt sie erst nach dem Verbindungsversuch wieder her.
func (n *Node) sideOpen(side input.Side) bool {
	for _, p := range n.store.List() {
		if toInput(p.Side) == side {
			n.mu.Lock()
			up := n.online[p.Name] && n.canInput[p.Name]
			n.mu.Unlock()
			return up && n.edge.Allowed(p, n.cfg.Seat)
		}
	}
	return false
}

// dialInput öffnet den Eingabestrom zu einem Nachbarn.
func (n *Node) dialInput(ctx context.Context, name string) (net.Conn, error) {
	p, ok := n.store.Get(name)
	if !ok {
		return nil, fmt.Errorf("%q ist nicht gekoppelt", name)
	}
	conn, err := n.client.Stream(ctx, p, "eingabe", nil)
	if err != nil {
		n.setOnline(name, false) // schließt die Kante bis zum nächsten guten Ping
	}
	return conn, err
}

// refreshEdges setzt die Randstreifen nach Nachbarn und Kantenmodus neu.
func (n *Node) refreshEdges() {
	if n.vis == nil {
		return
	}
	if err := n.vis.Refresh(); err != nil {
		n.log.Printf("Kanten setzen: %v", err)
	}
}

// onVisit hält „wer hat die Maus“ nach. Geht der Zeiger von hier zu einem Nachbarn, ist der aktiv. Kommt er zurück oder
// wird dieser Rechner gesteuert, ist es dieser Rechner und er sagt es allen anderen (jeder meldet nur sich selbst).
// Endet ein Besuch hier, ohne dass der Zeiger zurückkam (der Sender ist verschwunden), bleibt es bei dem Stand, bis ihn
// der nächste Ping oder `resetActiveIfLost` korrigiert.
func (n *Node) onVisit(st visit.State) {
	n.mu.Lock()
	prev := n.visPrev
	n.visPrev = st
	n.mu.Unlock()
	switch {
	case st.SendingTo != "":
		n.setActive(st.SendingTo)
		n.edge.Release()
	case st.ReceivingFrom != "":
		// Dieser Rechner wird gesteuert. Der Sender weiß es selbst; die übrigen Nachbarn erfahren es von hier, und nur
		// solange der Besuch läuft: eine verspätete Meldung darf den Rückweg nicht überschreiben.
		n.setActive(n.cfg.Name)
		n.edge.Release()
		if prev.ReceivingFrom == "" {
			from := st.ReceivingFrom
			go func() {
				n.mu.Lock()
				still := n.visPrev.ReceivingFrom == from
				n.mu.Unlock()
				if still {
					n.announceActive(context.Background(), from)
				}
			}()
		}
	case prev.SendingTo != "":
		n.setActive(n.cfg.Name) // die Maus ist zurück; die Tastatur auch: ein gehaltener Knopf gilt nicht mehr
		n.edge.Release()
		go n.announceActive(context.Background(), "")
	}
	n.publish()
}

// ---- Kantenmodus ----

// EdgeCommand verarbeitet `seamwalk kante …`.
func (n *Node) EdgeCommand(what string) error {
	switch what {
	case config.EdgeSeamless, config.EdgeHold, config.EdgeToggle:
		if err := n.edge.Set(what); err != nil {
			return err
		}
	case "druecken":
		n.edge.Press()
	case "loslassen":
		n.edge.Release()
	case "wechseln":
		if n.edge.Kind() == config.EdgeSeamless && !n.anyOwnToggle() {
			// Im nahtlosen Modus heißt „wechseln“: sperren (umschalten, zu). Ein zweiter Druck öffnet wieder.
			// Hat ein einzelner Übergang „umschalten“, gilt die Taste nur ihm; die übrigen bleiben nahtlos.
			n.edge.Set(config.EdgeToggle)
		} else {
			n.edge.Toggle()
		}
	default:
		return fmt.Errorf("unbekannt: %q (nahtlos, halten, umschalten, druecken, loslassen, wechseln)", what)
	}
	n.refreshEdges()
	n.publish()
	return nil
}

// anyOwnToggle sagt, ob ein Übergang einen eigenen Modus „umschalten“ hat.
func (n *Node) anyOwnToggle() bool {
	for _, p := range n.store.List() {
		if p.Edge == config.EdgeToggle {
			return true
		}
	}
	return false
}

// SetPeerEdge gibt dem Übergang zu name einen eigenen Modus (nahtlos, halten, umschalten, gesperrt) oder nimmt ihn
// mit "standard" bzw. "" zurück (dann gilt der allgemeine). Er steht in peers.json und gilt nur auf diesem Rechner.
func (n *Node) SetPeerEdge(name, kind string) error {
	if kind == PeerEdgeDefault {
		kind = ""
	}
	if !config.ValidPeerEdge(kind) {
		return fmt.Errorf("unbekannt: %q (nahtlos, halten, umschalten, gesperrt, %s)", kind, PeerEdgeDefault)
	}
	if err := n.store.Update(name, func(p *trust.Peer) { p.Edge = kind }); err != nil {
		return err
	}
	n.refreshEdges()
	n.publish()
	return nil
}

// PeerEdgeDefault nimmt den eigenen Modus eines Übergangs zurück.
const PeerEdgeDefault = "standard"

// ---- Diktat ----

// micNode liefert, auf welchem Rechner aufgenommen wird ("" = hier).
func (n *Node) micNode() string {
	switch m := n.cfg.Dictation.Mic; m {
	case "", config.MicTarget, n.cfg.Name:
		return ""
	case config.MicSeat:
		if n.cfg.Seat {
			return ""
		}
		for _, p := range n.store.List() {
			if p.Seat {
				return p.Name
			}
		}
		return ""
	default:
		return m
	}
}

// DictationResult ist, was ein Umschalten bewirkt hat.
type DictationResult struct {
	Phase    string `json:"phase"`
	Text     string `json:"text,omitempty"`
	Mic      string `json:"mikro"`
	Server   string `json:"server,omitempty"`
	Fallback bool   `json:"rueckfall,omitempty"`
	Note     string `json:"hinweis,omitempty"`
}

// ToggleDictation startet die Aufnahme oder beendet sie, lässt transkribieren und fügt den Text hier ein.
func (n *Node) ToggleDictation(ctx context.Context) (DictationResult, error) {
	n.mu.Lock()
	phase := n.dict.phase
	n.mu.Unlock()
	switch phase {
	case DictReady:
		return n.startDictation(ctx)
	case DictRecording:
		return n.finishDictation(ctx)
	default:
		return DictationResult{Phase: phase}, errors.New("Diktat wird gerade transkribiert – kurz warten")
	}
}

func (n *Node) startDictation(ctx context.Context) (DictationResult, error) {
	// Ohne Transkriptions-Rechner und ohne eigenes Backend wäre die Aufnahme umsonst: gar nicht erst anfangen.
	if srv := n.cfg.Dictation.Server; n.backend == nil && (srv == "" || srv == n.cfg.Name) {
		reason := n.backErr
		if reason == nil {
			reason = errors.New("kein Diktat-Backend")
		}
		return DictationResult{Phase: DictReady}, fmt.Errorf("Diktat nicht möglich, die Aufnahme wurde gar nicht erst gestartet: %v", reason)
	}
	mic := n.micNode()
	res := DictationResult{Phase: DictRecording, Mic: n.cfg.Name}
	n.mu.Lock()
	defer n.publish()
	defer n.mu.Unlock()
	if mic == "" {
		if n.desk == nil || n.desk.Recorder == nil {
			return res, errors.New("kein Aufnahme-Programm (pw-record oder parecord)")
		}
		path := filepath.Join(n.tmp, fmt.Sprintf("seamwalk-diktat-%d.wav", time.Now().UnixNano()))
		stop, err := n.desk.Recorder.Start(ctx, path)
		if err != nil {
			return res, fmt.Errorf("Aufnahme starten: %w", err)
		}
		stop = n.limitRecording(stop)
		n.dict = dictState{phase: DictRecording, stopSelf: stop, path: path}
		return res, nil
	}
	p, ok := n.store.Get(mic)
	if !ok {
		return res, fmt.Errorf("Mikro-Rechner %q ist nicht gekoppelt", mic)
	}
	n.mu.Unlock()
	_, _, err := n.client.Call(ctx, p, "aufnahme", map[string]string{"aktion": "start"}, nil, 0, 1<<10)
	n.mu.Lock()
	if err != nil {
		return res, fmt.Errorf("Aufnahme auf %s: %w", mic, err)
	}
	n.dict = dictState{phase: DictRecording, micNode: mic}
	res.Mic = mic
	return res, nil
}

// limitRecording beendet eine Aufnahme nach dictation.MaxRecording von selbst, damit ein vergessenes Diktat nicht
// über die Grenze des Transkriptions-Rechners wächst. stop darf danach beliebig oft aufgerufen werden.
func (n *Node) limitRecording(stop func() error) func() error {
	var once sync.Once
	var err error
	run := func() error {
		once.Do(func() { err = stop() })
		return err
	}
	limit := n.maxRecord
	if limit <= 0 {
		limit = dictation.MaxRecording
	}
	time.AfterFunc(limit, func() {
		first := false
		once.Do(func() { first = true; err = stop() })
		if first {
			n.log.Printf("Aufnahme nach %s beendet – beim nächsten Druck wird transkribiert", limit.Round(time.Second))
			if n.desk != nil {
				n.desk.Notify("Aufnahme beendet", "Zehn Minuten sind voll – der nächste Druck transkribiert, was bis jetzt aufgenommen ist.")
			}
		}
	})
	return run
}

func (n *Node) finishDictation(ctx context.Context) (DictationResult, error) {
	n.mu.Lock()
	st := n.dict
	n.dict.phase = DictTranscribing
	n.mu.Unlock()
	n.publish()
	defer func() {
		n.mu.Lock()
		n.dict = dictState{phase: DictReady}
		n.mu.Unlock()
		n.publish()
	}()
	res := DictationResult{Phase: DictReady, Mic: n.cfg.Name}
	var wav []byte
	if st.micNode == "" {
		err := st.stopSelf()
		if err == nil {
			wav, err = os.ReadFile(st.path)
		}
		os.Remove(st.path)
		if err != nil {
			return res, fmt.Errorf("Aufnahme beenden: %w", err)
		}
	} else {
		res.Mic = st.micNode
		p, ok := n.store.Get(st.micNode)
		if !ok {
			return res, fmt.Errorf("Mikro-Rechner %q nicht mehr gekoppelt", st.micNode)
		}
		var err error
		_, wav, err = n.client.Call(ctx, p, "aufnahme", map[string]string{"aktion": "stopp"}, nil, 0, dictation.MaxWAV)
		if err != nil {
			return res, fmt.Errorf("Aufnahme von %s holen: %w", st.micNode, err)
		}
	}
	text, server, fallback, err := n.transcribe(ctx, wav)
	res.Server, res.Fallback = server, fallback
	if err != nil {
		if n.desk != nil {
			n.desk.Notify("Diktat fehlgeschlagen", err.Error())
		}
		return res, err
	}
	res.Text = text
	if fallback {
		res.Note = "Transkriptions-Rechner nicht erreichbar – lokal transkribiert"
		if n.desk != nil {
			n.desk.Notify("Diktat", res.Note)
		}
	}
	if text == "" {
		res.Note = "nichts verstanden"
		return res, nil
	}
	if n.desk == nil || n.desk.Typer == nil {
		return res, errors.New("kein Programm zum Einfügen (wtype, ydotool oder xdotool)")
	}
	if err := n.desk.Typer.Type(ctx, text); err != nil {
		return res, fmt.Errorf("einfügen: %w", err)
	}
	return res, nil
}

// transcribe schickt die Aufnahme an den Transkriptions-Rechner; ist er weg, nimmt es das eigene Backend.
func (n *Node) transcribe(ctx context.Context, wav []byte) (text, server string, fallback bool, err error) {
	srv := n.cfg.Dictation.Server
	if srv != "" && srv != n.cfg.Name {
		p, ok := n.store.Get(srv)
		if ok {
			_, out, cerr := n.client.Call(ctx, p, "transkribieren", nil, strings.NewReader(string(wav)), int64(len(wav)), 1<<20)
			if cerr == nil {
				return string(out), srv, false, nil
			}
			n.log.Printf("Transkription auf %s: %v", srv, cerr)
			err = cerr
		} else {
			err = fmt.Errorf("Transkriptions-Rechner %q ist nicht gekoppelt", srv)
		}
		fallback = true
	}
	if n.backend == nil {
		reason := n.backErr
		if reason == nil {
			reason = errors.New("kein Backend")
		}
		if err != nil {
			return "", srv, fallback, fmt.Errorf("%v; lokal geht es auch nicht: %v", err, reason)
		}
		return "", "", false, fmt.Errorf("Diktat: %v", reason)
	}
	t, lerr := n.transcribeLocal(ctx, wav)
	return t, n.cfg.Name, fallback, lerr
}

func (n *Node) transcribeLocal(ctx context.Context, wav []byte) (string, error) {
	f, err := os.CreateTemp(n.tmp, "seamwalk-transkript-*.wav")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(wav); err != nil {
		f.Close()
		return "", err
	}
	f.Close()
	return n.backend.Transcribe(ctx, f.Name())
}

func (n *Node) handleTranscribe(ctx context.Context, r *channel.Request) channel.Response {
	if n.backend == nil {
		reason := n.backErr
		if reason == nil {
			reason = errors.New("kein Diktat-Backend")
		}
		return channel.Response{Err: reason}
	}
	wav, err := readAll(r, dictation.MaxWAV)
	if err != nil {
		return channel.Response{Err: err}
	}
	text, err := n.transcribeLocal(ctx, wav)
	if err != nil {
		return channel.Response{Err: err}
	}
	n.log.Printf("Diktat für %s transkribiert (%d Zeichen)", r.From.Name, len(text))
	return channel.Response{Body: []byte(text)}
}

// lendsMic sagt, ob Nachbarn hier aufnehmen dürfen (diktat.mikro_verleihen): „alle“, „aus“, oder „platz“ (Standard):
// nur der Platz-Rechner verleiht sein Mikrofon, passend zu diktat.mikro = platz auf den anderen Rechnern.
func (n *Node) lendsMic() bool {
	switch n.cfg.Dictation.Lend {
	case config.LendAll:
		return true
	case config.LendOff:
		return false
	default:
		return n.cfg.Seat
	}
}

func (n *Node) handleRecord(ctx context.Context, r *channel.Request) channel.Response {
	if n.desk == nil || n.desk.Recorder == nil {
		return channel.Response{Err: errors.New("hier gibt es kein Aufnahme-Programm")}
	}
	who := r.From.Name
	switch r.Meta["aktion"] {
	case "start":
		if !n.lendsMic() {
			return channel.Response{Err: fmt.Errorf("das Mikrofon von %s ist für Nachbarn ausgeschaltet (Einstellung diktat.mikro_verleihen)", n.cfg.Name)}
		}
		n.recMu.Lock() // Prüfen, Starten und Eintragen sind ein Schritt: höchstens ein Rekorder je Nachbar
		defer n.recMu.Unlock()
		if p, ok := n.store.Get(who); !ok || p.Fingerprint != r.From.Fingerprint {
			return channel.Response{Err: errors.New("nicht mehr gekoppelt")}
		}
		n.dropRecording(who)
		path := filepath.Join(n.tmp, fmt.Sprintf("seamwalk-fuer-%s-%d.wav", who, time.Now().UnixNano()))
		stop, err := n.desk.Recorder.Start(context.WithoutCancel(ctx), path)
		if err != nil {
			return channel.Response{Err: err}
		}
		stop = n.limitRecording(stop)
		n.mu.Lock()
		n.recordings[who] = &recording{path: path, stop: stop}
		n.mu.Unlock()
		n.log.Printf("Mikrofon nimmt für %s auf", who)
		n.desk.Notify("Mikrofon", who+" nimmt über dieses Mikrofon auf")
		return channel.Response{}
	case "stopp":
		n.recMu.Lock()
		defer n.recMu.Unlock()
		n.mu.Lock()
		rec := n.recordings[who]
		delete(n.recordings, who)
		n.mu.Unlock()
		if rec == nil {
			return channel.Response{Err: errors.New("keine laufende Aufnahme")}
		}
		defer os.Remove(rec.path)
		if err := rec.stop(); err != nil {
			return channel.Response{Err: err}
		}
		wav, err := os.ReadFile(rec.path)
		if err != nil {
			return channel.Response{Err: err}
		}
		return channel.Response{Body: wav}
	}
	return channel.Response{Err: fmt.Errorf("unbekannte Aktion %q", r.Meta["aktion"])}
}

func (n *Node) handleInsert(ctx context.Context, r *channel.Request) channel.Response {
	text, err := readAll(r, 1<<20)
	if err != nil {
		return channel.Response{Err: err}
	}
	if n.desk == nil || n.desk.Typer == nil {
		return channel.Response{Err: errors.New("kein Programm zum Einfügen")}
	}
	return channel.Response{Err: n.desk.Typer.Type(ctx, string(text))}
}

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
	before := n.store.List()
	if err := n.store.Reload(); err != nil {
		return err
	}
	// Wer seit dem letzten Lesen verschwunden ist – auch über ein Neulesen bei einer eigenen Änderung (TakeGone) –,
	// verliert alles, was er noch offen hat.
	gone := n.store.TakeGone()
	for _, p := range before {
		if cur, ok := n.store.Get(p.Name); !ok || cur.Fingerprint != p.Fingerprint {
			gone = append(gone, p)
		}
	}
	for _, p := range gone {
		if cur, ok := n.store.Get(p.Name); !ok || cur.Fingerprint != p.Fingerprint {
			n.forget(p, "entkoppelt")
		}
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
	n.log.Printf("gesperrt auf Wunsch von %s", r.From.Name)
	if err := n.desk.Lock(ctx); err != nil {
		return channel.Response{Err: fmt.Errorf("sperren: %w", err)}
	}
	return channel.Response{}
}
