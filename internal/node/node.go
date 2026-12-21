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
	"github.com/datlippi/seamwalk/internal/netz"
	"github.com/datlippi/seamwalk/internal/trust"
	"github.com/datlippi/seamwalk/internal/visit"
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
	pingEvery time.Duration // Takt von pingLoop (PingEvery; Tests setzen ihn vor Run kürzer)
	brakes    *brakes       // Ratenbegrenzung je Nachbar und gedrosselte Protokollzeilen (bremse.go)
	layoutMu  sync.Mutex    // eine Karte nach der anderen: zwei Züge zugleich planten auf derselben alten Sicht
	net       *netz.View    // das ganze Netz: Einträge, die andere Rechner im Ping melden (netzkarte.go)
	netStand  int64         // letzter Stand des eigenen Eintrags (Unix-Millisekunden, steigt immer)
	netKick   chan struct{} // eine sichtbare Änderung im Netz: pingLoop pingt gleich (höchstens alle netKickEvery)

	client *channel.Client
	server *channel.Server
	clip   *clip.Sync
	edge   *edge.Mode

	mu         sync.Mutex
	active     string
	dict       dictState
	online     map[string]bool
	why        map[string]string // Grund, warum ein Nachbar nicht erreichbar ist
	canInput   map[string]bool   // Nachbar meldet im Ping, dass er die Maus empfangen kann
	canKeymap  map[string]bool   // Nachbar meldet im Ping, dass er die Tastaturbelegung des Senders annimmt
	canCorner  map[string]bool   // Nachbar meldet im Ping, dass er Übergänge über Eck kennt (ueber_eck=ja)
	subs       map[chan Status]struct{}
	recordings map[string]*recording
	recMu      sync.Mutex // macht Prüfen, Starten und Eintragen einer Nachbar-Aufnahme zu einem Schritt

	transcribeIn  chan struct{}   // Plätze für Transkriptionen von Nachbarn: eine läuft, TranscribeQueue warten
	transcribeRun chan struct{}   // eine Transkription zur Zeit, eigene und die von Nachbarn
	transcribeMu  sync.Mutex      // macht Prüfen und Nehmen eines Platzes in transcribeIn zu einem Schritt
	transcribeBy  map[string]bool // Nachbarn, die gerade einen Platz in transcribeIn halten (höchstens einen je Nachbar)

	diskMu   sync.Mutex             // macht Prüfen und Vormerken einer ankommenden Datei zu einem Schritt
	incoming map[*incomingFile]bool // laufende Dateiübertragungen hierher
	clipSent int
	clipRecv int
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
		online: map[string]bool{}, why: map[string]string{}, canInput: map[string]bool{}, canKeymap: map[string]bool{}, canCorner: map[string]bool{}, subs: map[chan Status]struct{}{}, recordings: map[string]*recording{},
		transcribeIn: make(chan struct{}, 1+TranscribeQueue), transcribeRun: make(chan struct{}, 1), transcribeBy: map[string]bool{},
		incoming:  map[*incomingFile]bool{},
		pingEvery: PingEvery, brakes: newBrakes(),
		net:     netz.NewView(o.Cfg.Name),
		netKick: make(chan struct{}, 1),
	}
	n.net.SetDirect(func(name string) bool { _, ok := n.store.Get(name); return ok })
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
			// Abseits heißt in beide Richtungen zu: Ein Nachbar mit älterem seamwalk kennt „abseits“ nicht und hält
			// seine Kante offen, seine Maus kommt hier trotzdem nicht herein.
			if p, ok := n.store.Get(from.Name); ok && p.Away {
				conn.Close()
				n.log.Printf("Besuch von %s abgewiesen: steht abseits (Übergang zu)", from.Name)
				return
			}
			n.vis.Accept(ctx, from.Name, conn)
		})
	}
	n.server.Rejected = n.logRejected
	n.server.Handle("ping", n.handlePing)
	n.server.Handle("zwischenablage", n.handleClip)
	n.server.Handle("datei", n.handleFile)
	n.server.Handle("transkribieren", n.handleTranscribe)
	n.server.Handle("aufnahme", n.handleRecord)
	n.server.Handle("aktiv", n.handleActive)
	n.server.Handle("anordnen", n.handleArrange)
	n.server.Handle("sperren", n.handleLock)
	n.server.Handle("abmelden", n.handleFarewell)
	n.server.Handle("netzauftrag", n.handleOrder)
	return n, nil
}

// Name liefert den Rechnernamen.
func (n *Node) Name() string { return n.cfg.Name }

// Store liefert die Vertrauensliste.
func (n *Node) Store() *trust.Store { return n.store }

// Run bedient den eigenen Kanal auf ln und beobachtet die Zwischenablage, bis ctx endet.
func (n *Node) Run(ctx context.Context, ln net.Listener) error {
	// Vor dem ersten Empfang: Teildateien eines abgebrochenen Laufs sind nie fertig geworden.
	if k := RemoveStaleParts(n.cfg.DownloadDir()); k > 0 {
		n.log.Printf("%d unvollständige Dateien eines früheren Laufs gelöscht", k)
	}
	errc := make(chan error, 1)
	go func() { errc <- n.server.Serve(ctx, ln) }()
	if n.cfg.ClipSync && n.desk != nil && n.desk.Clipboard != nil {
		go func() {
			// Was schon vor dem Start in der Zwischenablage liegt, wird nicht geschickt, auch wenn der Desktop es beim
			// Start einmal als „neu“ meldet.
			if it, err := n.desk.Clipboard.Read(ctx, n.cfg.ClipMaxBytes); err == nil {
				n.clip.Baseline(it)
			}
			err := n.desk.Clipboard.Watch(ctx, n.cfg.ClipMaxBytes, func() { n.onLocalClipboard(ctx) })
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

// PingEvery ist der Takt, in dem der Dienst alle Nachbarn anpingt und die Vertrauensliste von der Platte neu liest.
const PingEvery = 15 * time.Second

// pingLoop liest in jedem Takt die Vertrauensliste neu (syncStore): Hat ein Befehl einen Nachbarn entkoppelt und kam
// sein `neuladen` nicht an, verliert der Nachbar den Zugang spätestens hier. Danach pingt er alle Nachbarn.
func (n *Node) pingLoop(ctx context.Context) {
	t := time.NewTicker(n.pingEvery)
	defer t.Stop()
	first := true
	for {
		if gone, err := n.syncStore(); err != nil {
			n.log.Printf("Vertrauensliste neu lesen: %v", err)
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
			// Das Netz hat sich sichtbar geändert: gleich weitersagen, damit eine Umstellung in Sekunden auf allen
			// Rechnern ankommt statt nach PingEvery je Station. Die Pause fasst mehrere Meldungen zusammen.
			select {
			case <-ctx.Done():
				return
			case <-time.After(netKickEvery):
			}
		}
	}
}

// netKickEvery ist der kürzeste Abstand zweier Ping-Runden, die eine Änderung im Netz anstößt.
const netKickEvery = 700 * time.Millisecond

// kickNet stößt eine Ping-Runde an, ohne zu warten.
func (n *Node) kickNet() {
	select {
	case n.netKick <- struct{}{}:
	default:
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

// pingPeer pingt einen Nachbarn, übernimmt seine Angaben und merkt sich, ob er erreichbar ist. Liefert die Antwortzeit.
func (n *Node) pingPeer(ctx context.Context, p trust.Peer) (time.Duration, error) {
	start := time.Now()
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	hdr, _, err := n.client.Call(cctx, p, "ping", n.pingMeta(p.Name), nil, 0, 1<<10)
	cancel()
	d := time.Since(start)
	if err == nil {
		n.learnSeat(p.Name, hdr.Meta["platz"])
		n.learnActive(hdr.Meta["aktiv"], hdr.Meta["aktiv_zaehler"])
		n.noteSideDrift(p, hdr.Meta["seite_von_dir"], hdr.Meta["seite_bei_dir"], hdr.Meta["seite_zeit"], hdr.Meta["seite_abgelehnt"], hdr.Meta["abseits_bei_dir"] == "ja", hdr.Meta["seite_karte"] == "ja")
		n.learnNet(p.Name, hdr.Meta["netz"])
		n.setCanCorner(p.Name, hdr.Meta["ueber_eck"] == "ja")
		n.setCanInput(p.Name, hdr.Meta["eingabe"] == "ja")
		n.setCanKeymap(p.Name, hdr.Meta["belegung"] == "ja")
	}
	n.setReachable(p.Name, err)
	n.noteMiss(ctx, p, err != nil)
	return d, err
}

// noteMiss zählt verpasste Pings. Nach drei in Folge (und dann alle drei) sucht der Dienst den Nachbarn im Netz
// unter seinem Namen neu: Haben beide Rechner eine neue Adresse bekommen, kennt keiner den Weg zum anderen, und
// ein Ping kann sie nicht mehr nachtragen. Gespeichert wird nur ein Fund, der einen Ping mit dem gespeicherten
// Fingerabdruck beantwortet (probeFound); falsche mDNS-Einträge unter demselben Namen verdrängen den echten nicht.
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
	pctx, pcancel := context.WithTimeout(ctx, probeTimeout) // eigene Frist: die Suche darf die Proben nicht aufbrauchen
	defer pcancel()
	addr, port, ok := n.probeFound(pctx, p, found)
	if !ok {
		return
	}
	n.log.Printf("%s antwortet nicht mehr unter %s, im Netz gefunden unter %s", p.Name, p.Addr, addr)
	n.learnEndpoint(p.Name, addr, port)
}

// maxProbes ist die Zahl der Funde je Name, die noteMiss höchstens prüft; probeTimeout die Frist für alle Proben.
const (
	maxProbes    = 16
	probeTimeout = 3 * time.Second
)

// probeFound pingt alle Funde unter dem Namen von p (andere Adresse als die gespeicherte, höchstens maxProbes) zugleich
// an und liefert die Adresse des ersten, der mit dem gespeicherten Fingerabdruck antwortet, samt dem Port aus seiner
// Antwort. Wer einen falschen Eintrag ins Netz stellt, scheitert am Handschlag und hält den echten nicht auf.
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

// setReachable hält Erreichbarkeit und Grund nach einem Aufruf fest. Eine Absage des Nachbarn (RemoteError) heißt:
// er ist da; nur Verbindungsfehler machen ihn unerreichbar.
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
		n.refreshEdges() // die Kante zu diesem Nachbarn öffnet oder schließt mit seiner Erreichbarkeit
	}
}
