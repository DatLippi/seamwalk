// Package visit führt den Zeiger über die Kante zu einem Nachbarn und zurück.
//
// Ein Besuch ist ein Strom zwischen zwei Rechnern. Der Sender fängt Maus und Tastatur ab (Backend, Kante im Modus
// EdgeGrab) und schickt die Ereignisse; der Empfänger setzt den Zeiger an die Eintrittskante und spielt sie ein. Der
// Empfänger hat an der Eintrittskante einen Wächterstreifen (EdgeWatch): Erreicht der Zeiger ihn, schickt der Empfänger
// "Rückweg", und der Sender gibt frei. Wer die Maus hat, steht damit an genau einer Stelle: im Besuch, nicht in
// zwei Zählern auf zwei Rechnern.
//
// Die Rückrufe Neighbors und Allowed laufen unter einer internen Sperre und dürfen den Controller nicht aufrufen.
//
// Ein Rechner kann gleichzeitig Empfänger (von A) und Sender (an C) sein: Die eingespielte Bewegung trifft auf den
// Streifen zu C, das Backend fängt sie ab und der Controller reicht sie weiter.
//
// Der Empfänger kann einen Nachbarn abweisen (Refuse): Der laufende Besuch von dort endet, und Accept nimmt bis zum
// genannten Zeitpunkt keinen neuen an. Der Rückweg allein sperrt nichts, denn am Empfänger lässt sich die eingespielte
// Bewegung des Besuchers nicht von der eigenen Maus unterscheiden.
package visit

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/datlippi/seamwalk/internal/input"
	"github.com/datlippi/seamwalk/internal/wire"
)

// Zeiten des Besuchs.
const (
	pingEvery   = 500 * time.Millisecond
	deadAfter   = 2 * time.Second         // ohne Lebenszeichen so lange: Besuch zu Ende, Maus und Tasten zurück
	dialTimeout = 1500 * time.Millisecond // so lange darf der Verbindungsaufbau beim Hinübergehen dauern
	writeWait   = deadAfter               // so lange darf ein Schreiben des Empfängers zum Sender hängen
)

// Config verbindet den Controller mit dem Rest.
type Config struct {
	Backend input.Backend
	// Neighbors liefert den Nachbarn je Kante (Name), wie angeordnet.
	Neighbors func() map[input.Side]string
	// Allowed sagt, ob die Kante gerade offen ist (Kantenmodus samt Taste).
	Allowed func(side input.Side) bool
	// Dial öffnet den Strom zum Nachbarn.
	Dial func(ctx context.Context, name string) (net.Conn, error)
	// Log darf nil sein.
	Log func(format string, args ...any)
	// Notify wird nach jeder Änderung des Besuchsstands aufgerufen (ohne gehaltene Sperre). Darf nil sein.
	Notify func(State)
	// ReleaseKey ist ein evdev-Code, der beim Senden nicht weitergereicht wird, sondern den Besuch beendet
	// (Notbremse, wenn drüben etwas hängt). 0 = aus.
	ReleaseKey uint32
	// ReleaseEsc: dreimal Esc binnen einer Sekunde beendet den Besuch ebenfalls.
	ReleaseEsc bool
	// SendKeymap sagt, ob der Nachbar die Tastaturbelegung annimmt (Ping „belegung=ja“). Nur dann schickt der Sender
	// sie direkt nach dem Eintritt mit; ältere Empfänger würden den Strom an der unbekannten Rahmenart beenden. Darf nil sein.
	SendKeymap func(peer string) bool
}

// State beschreibt, wo die Maus gerade ist.
type State struct {
	SendingTo     string     // Nachbar, zu dem diese Maus gerade abgefangen und gesendet wird; "" = hier
	Via           input.Side // Kante, über die gesendet wird
	ReceivingFrom string     // Nachbar, der diesen Rechner gerade steuert; "" = niemand
	Entry         input.Side // Kante, an der er eingetreten ist
}

// Dreimal Esc als zweite Notbremse (evdev-Code und Zeitfenster).
const (
	keyEsc    = 1
	escWindow = time.Second
)

type sender struct {
	side input.Side
	peer string
	conn net.Conn
	out  chan wire.Frame
	last float64     // letzter bekannter Anteil an der Kante
	esc  []time.Time // Zeitpunkte der letzten Esc-Drücke (nur die Eingabeschleife liest und schreibt sie)
	once sync.Once
	done chan struct{}
}

type receiver struct {
	peer    string
	side    input.Side
	conn    net.Conn
	wmu     sync.Mutex
	kmu     sync.Mutex
	keys    map[uint32]bool
	buttons map[uint32]bool
	// ended: endReceive hat die Tasten losgelassen; unter kmu. Danach spielt inject nichts mehr ein, sonst bliebe eine
	// Taste gedrückt, die zwischen Prüfung und Einspielen noch durchkam.
	ended bool
	once  sync.Once
	asm   wire.KeymapAssembler // nur die Leseschleife in Accept benutzt ihn
	// kmShut: Die Belegung dieses Besuchs ist durch (eingespielt, verworfen oder nicht gekommen); nur die Leseschleife.
	kmShut bool
}

// Controller steuert Kanten, Besuche und die Rückkehr.
type Controller struct {
	cfg Config
	mu  sync.Mutex
	snd *sender
	rcv *receiver
	// kmMu ordnet alle Belegungswechsel; foreign: eine fremde Belegung ist eingespielt. Reihenfolge: kmMu vor mu.
	kmMu    sync.Mutex
	foreign bool
	// refused: Nachbarn, deren Besuche bis zum Zeitpunkt abgewiesen werden (Refuse); unter mu.
	refused map[string]time.Time
}

// New baut einen Controller.
func New(cfg Config) *Controller { return &Controller{cfg: cfg} }

func (c *Controller) logf(f string, a ...any) {
	if c.cfg.Log != nil {
		c.cfg.Log(f, a...)
	}
}

func (c *Controller) notify() {
	if c.cfg.Notify != nil {
		c.cfg.Notify(c.State())
	}
}

// State liefert den aktuellen Stand.
func (c *Controller) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	var s State
	if c.snd != nil {
		s.SendingTo, s.Via = c.snd.peer, c.snd.side
	}
	if c.rcv != nil {
		s.ReceivingFrom, s.Entry = c.rcv.peer, c.rcv.side
	}
	return s
}

// Refresh setzt die Randstreifen nach Nachbarn, Kantenmodus und Besuch neu. Aufrufen, wenn sich eines davon ändert.
func (c *Controller) Refresh() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.refreshLocked()
}

func (c *Controller) refreshLocked() error {
	kinds := map[input.Side]input.EdgeKind{}
	for side := range c.cfg.Neighbors() {
		if c.cfg.Allowed == nil || c.cfg.Allowed(side) {
			kinds[side] = input.EdgeGrab
		}
	}
	if c.snd != nil { // laufendes Abfangen bleibt an seiner Kante
		kinds[c.snd.side] = input.EdgeGrab
	}
	if c.rcv != nil { // Rückweg ist nie gesperrt
		kinds[c.rcv.side] = input.EdgeWatch
	}
	return c.cfg.Backend.SetEdges(kinds)
}

// Run verarbeitet Ereignisse des Backends, bis ctx endet oder das Backend schließt.
func (c *Controller) Run(ctx context.Context) error {
	if err := c.Refresh(); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			c.ReleaseAll("beendet")
			return nil
		case e, ok := <-c.cfg.Backend.Events():
			if !ok {
				c.ReleaseAll("Eingabe geschlossen")
				return errors.New("Eingabe-Backend beendet")
			}
			c.handle(ctx, e)
		}
	}
}

func (c *Controller) handle(ctx context.Context, e input.Event) {
	switch e.Kind {
	case input.Cross:
		c.onCross(ctx, e)
	case input.Lost:
		c.mu.Lock()
		s := c.snd
		c.mu.Unlock()
		if s != nil {
			c.endSend(s, "Abfangen vom Desktop beendet", s.last)
		}
	default:
		c.forward(e)
	}
}

func (c *Controller) onCross(ctx context.Context, e input.Event) {
	c.mu.Lock()
	r, s := c.rcv, c.snd
	if r != nil && e.Side == r.side {
		c.mu.Unlock()
		c.sendReturn(r, e.Frac) // Rückweg zum Sender; wartet nie auf die Leitung
		return
	}
	if s != nil { // schon unterwegs: zweite Berührung ignorieren
		c.mu.Unlock()
		return
	}
	peer := c.cfg.Neighbors()[e.Side]
	allowed := c.cfg.Allowed == nil || c.cfg.Allowed(e.Side)
	c.mu.Unlock()
	if peer == "" || !allowed {
		c.cfg.Backend.Ungrab(e.Side, e.Frac)
		return
	}
	ns := &sender{side: e.Side, peer: peer, out: make(chan wire.Frame, 4096), last: e.Frac, done: make(chan struct{})}
	c.mu.Lock()
	c.snd = ns
	c.mu.Unlock()
	c.notify()
	go c.runSender(ctx, ns, e)
}

// forward reicht ein Eingabeereignis an den Nachbarn weiter.
func (c *Controller) forward(e input.Event) {
	c.mu.Lock()
	s := c.snd
	c.mu.Unlock()
	if s == nil {
		return
	}
	if e.Kind == input.Key && c.cfg.ReleaseKey != 0 && e.Code == c.cfg.ReleaseKey {
		if e.State == 1 {
			c.endSend(s, "Notbremse", s.last)
		}
		return
	}
	// Zweite Notbremse für Tastaturen ohne Pause-Taste: dreimal Esc binnen einer Sekunde. Die ersten beiden Drücke
	// gehen normal weiter, der dritte beendet den Besuch.
	if e.Kind == input.Key && e.Code == keyEsc && e.State == 1 && c.cfg.ReleaseEsc {
		now := time.Now()
		s.esc = append(s.esc, now)
		for len(s.esc) > 0 && now.Sub(s.esc[0]) > escWindow {
			s.esc = s.esc[1:]
		}
		if len(s.esc) >= 3 {
			c.endSend(s, "Notbremse (dreimal Esc)", s.last)
			return
		}
	}
	f, ok := wire.FromEvent(e)
	if !ok {
		return
	}
	select {
	case s.out <- f:
	default:
		// Strom zu langsam. Bewegung verwerfen wir; bei allem anderen ist die Leitung hängengeblieben: Besuch beenden,
		// nie auf die Leitung warten, sonst erreicht die Notbremse-Taste die Schleife nicht mehr.
		if e.Kind != input.Move {
			go c.endSend(s, "Leitung hängt", s.last)
		}
	}
}

func (c *Controller) runSender(ctx context.Context, s *sender, enter input.Event) {
	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	conn, err := c.cfg.Dial(dctx, s.peer)
	if err != nil {
		c.logf("%s nicht erreichbar: %v", s.peer, err)
		c.endSend(s, "nicht erreichbar", enter.Frac)
		return
	}
	select {
	case <-s.done: // zwischendurch beendet (Notbremse, Verlust)
		conn.Close()
		return
	default:
	}
	c.mu.Lock()
	s.conn = conn
	c.mu.Unlock()
	if err := wire.Write(conn, wire.Frame{Type: wire.TEnter, Event: input.Event{Side: enter.Side.Opposite(), Frac: enter.Frac}}); err != nil {
		c.endSend(s, "Eintritt nicht gesendet", enter.Frac)
		return
	}
	if err := c.sendKeymap(conn, s.peer); err != nil {
		c.endSend(s, "Belegung nicht gesendet", enter.Frac)
		return
	}
	c.logf("Zeiger zu %s (%s, %.0f %%)", s.peer, enter.Side, enter.Frac*100)
	go c.readSender(s, conn)
	tick := time.NewTicker(pingEvery)
	defer tick.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-ctx.Done():
			c.endSend(s, "beendet", s.last)
			return
		case <-tick.C:
			if wire.Write(conn, wire.Frame{Type: wire.TPing}) != nil {
				c.endSend(s, "Verbindung verloren", s.last)
				return
			}
		case f := <-s.out:
			if err := wire.Write(conn, f); err != nil {
				c.endSend(s, "Verbindung verloren", s.last)
				return
			}
		}
	}
}

// sendKeymap schickt die eigene Tastaturbelegung, wenn der Nachbar sie annimmt und das Backend sie kennt. Ohne sie tippt
// drüben die Belegung des Empfängers.
func (c *Controller) sendKeymap(conn net.Conn, peer string) error {
	km, ok := c.cfg.Backend.(input.Keymapper)
	if !ok || c.cfg.SendKeymap == nil || !c.cfg.SendKeymap(peer) {
		return nil
	}
	own := km.Keymap()
	if own == nil {
		return nil
	}
	fs, err := wire.KeymapFrames(own)
	if err != nil {
		c.logf("Belegung nicht mitgeschickt: %v", err)
		return nil
	}
	for _, f := range fs {
		if err := wire.Write(conn, f); err != nil {
			return err
		}
	}
	return nil
}

// sideOf sucht die Kante, an der name steht.
func sideOf(m map[input.Side]string, name string) (input.Side, bool) {
	for s, n := range m {
		if n == name {
			return s, true
		}
	}
	return 0, false
}

func (c *Controller) readSender(s *sender, conn net.Conn) {
	for {
		conn.SetReadDeadline(time.Now().Add(deadAfter))
		f, err := wire.Read(conn)
		if err != nil {
			c.endSend(s, "Verbindung verloren", s.last)
			return
		}
		if f.Type == wire.TReturn {
			c.endSend(s, "zurück", f.Event.Frac)
			return
		}
	}
}

// endSend beendet den Besuch auf der Senderseite und gibt Maus und Tastatur an dieser Seite frei.
func (c *Controller) endSend(s *sender, why string, frac float64) {
	s.once.Do(func() {
		close(s.done)
		c.mu.Lock()
		if c.snd == s {
			c.snd = nil
		}
		conn := s.conn
		c.mu.Unlock()
		if conn != nil {
			conn.Close()
		}
		c.cfg.Backend.Ungrab(s.side, frac)
		c.logf("Besuch bei %s beendet: %s", s.peer, why)
		c.Refresh()
		c.notify()
	})
}

// ReleaseAll beendet alle Besuche (Notbremse, Beenden).
func (c *Controller) ReleaseAll(why string) {
	c.mu.Lock()
	s, r := c.snd, c.rcv
	c.mu.Unlock()
	if s != nil {
		c.endSend(s, why, s.last)
	}
	if r != nil {
		c.endReceive(r, why)
	}
}

// Drop beendet jeden Besuch mit peer, zum Beispiel nach dem Entkoppeln: Der Empfang von dort endet sofort (Verbindung
// zu, gedrückte Tasten losgelassen), das Senden dorthin auch.
func (c *Controller) Drop(peer, why string) {
	c.mu.Lock()
	s, r := c.snd, c.rcv
	c.mu.Unlock()
	if r != nil && r.peer == peer {
		c.endReceive(r, why)
		r.conn.Close() // nicht erst nach einer Sekunde: der Nachbar ist nicht mehr gekoppelt
	}
	if s != nil && s.peer == peer {
		c.endSend(s, why, s.last)
	}
}

// Refuse weist Besuche von peer bis until ab und beendet einen laufenden Besuch von dort sofort (Verbindung zu, Tasten
// losgelassen). Ein Zeitpunkt, der nicht in der Zukunft liegt, hebt die Abweisung auf. Liefert, ob ein Besuch endete.
func (c *Controller) Refuse(peer string, until time.Time) bool {
	c.mu.Lock()
	if c.refused == nil {
		c.refused = map[string]time.Time{}
	}
	refuse := until.After(time.Now())
	if refuse {
		c.refused[peer] = until
	} else {
		delete(c.refused, peer)
	}
	r := c.rcv
	c.mu.Unlock()
	if !refuse || r == nil || r.peer != peer {
		return false
	}
	c.endReceive(r, "abgewiesen")
	r.conn.Close()
	return true
}

// RefusedUntil sagt, bis wann Besuche von peer abgewiesen werden; der Nullwert heißt: gerade nicht.
func (c *Controller) RefusedUntil(peer string) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if until, ok := c.refused[peer]; ok && time.Now().Before(until) {
		return until
	}
	return time.Time{}
}

// Accept bedient einen eingehenden Strom von from (Handler für channel.Server.HandleStream).
func (c *Controller) Accept(ctx context.Context, from string, conn net.Conn) {
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(deadAfter))
	f, err := wire.Read(conn)
	if err != nil || f.Type != wire.TEnter {
		return
	}
	// Eintreten an der Kante, an der dieser Rechner den Sender selbst angeordnet hat. Der Sender schickt die Gegenseite
	// seiner Austrittskante; über Eck (dort links hinaus, hier unten hinein) weicht die eigene Anordnung davon ab.
	side := f.Event.Side
	c.mu.Lock()
	if s, ok := sideOf(c.cfg.Neighbors(), from); ok {
		side = s
	}
	if c.cfg.Neighbors()[side] != from { // der Nachbar steht nicht an dieser Kante
		c.mu.Unlock()
		c.logf("Besuch von %s abgewiesen: steht nicht an der Kante %s", from, side)
		return
	}
	if until, ok := c.refused[from]; ok && time.Now().Before(until) {
		c.mu.Unlock()
		c.logf("Besuch von %s abgewiesen: hier abgewiesen bis %s", from, until.Format("15:04:05"))
		return
	}
	if c.snd != nil && c.rcv == nil { // die eigene Maus ist unterwegs
		c.mu.Unlock()
		c.logf("Besuch von %s abgewiesen: die Maus ist gerade woanders", from)
		return
	}
	old := c.rcv
	r := &receiver{peer: from, side: side, conn: conn, keys: map[uint32]bool{}, buttons: map[uint32]bool{}}
	c.rcv = r
	err = c.refreshLocked()
	c.mu.Unlock()
	if old != nil {
		c.endReceive(old, "ersetzt")
	}
	// Ein neuer Besuch beginnt mit der eigenen Belegung; bringt er eine mit, kommt sie gleich nach dem Eintritt.
	c.resetKeymap(func() bool { return true })
	if err != nil {
		c.logf("Kanten nicht gesetzt: %v", err)
	}
	if err := c.cfg.Backend.Warp(side, f.Event.Frac); err != nil {
		c.endReceive(r, "Zeiger nicht gesetzt")
		return
	}
	c.logf("Zeiger von %s an der Kante %s (%.0f %%)", from, side, f.Event.Frac*100)
	c.notify()
	go c.pingReceiver(ctx, r)
	for {
		conn.SetReadDeadline(time.Now().Add(deadAfter))
		f, err := wire.Read(conn)
		if err != nil {
			c.endReceive(r, "Verbindung beendet")
			return
		}
		c.mu.Lock()
		current := c.rcv == r
		still := c.cfg.Neighbors()[r.side] == r.peer
		c.mu.Unlock()
		if !current {
			return
		}
		if !still { // entkoppelt oder umgestellt: der Strom hat keine Berechtigung mehr
			c.endReceive(r, "steht nicht mehr an der Kante")
			return
		}
		switch f.Type {
		case wire.TMove, wire.TKey, wire.TMods, wire.TButton, wire.TAxis:
			r.kmShut = true
			c.inject(r, f.Event)
		case wire.TKeymap, wire.TKeymapEnd:
			c.takeKeymap(r, f)
		default:
			r.kmShut = true
		}
	}
}

// inject spielt ein Ereignis des Besuchers ein. Merken und Einspielen laufen unter derselben Sperre wie das Loslassen in
// endReceive: Ist der Besuch zu Ende, kommt nichts mehr durch, und was durchkam, lässt endReceive danach los.
func (c *Controller) inject(r *receiver, e input.Event) {
	r.kmu.Lock()
	defer r.kmu.Unlock()
	if r.ended {
		return
	}
	switch e.Kind {
	case input.Key:
		r.keys[e.Code] = e.State == 1
	case input.Button:
		r.buttons[e.Code] = e.State == 1
	}
	c.cfg.Backend.Inject(e)
}

// takeKeymap sammelt die Belegung des Senders und spielt sie ein, sobald sie vollständig ist. Je Besuch gilt eine
// Belegung, und nur direkt nach dem Eintritt (der Sender schickt sie vor allem anderen): Ist sie durch oder kam schon
// ein anderer Rahmen, bleiben weitere Belegungsrahmen ohne Wirkung. Eine kaputte Belegung beendet den Besuch nicht:
// Dann tippt eben die eigene.
func (c *Controller) takeKeymap(r *receiver, f wire.Frame) {
	if r.kmShut {
		return
	}
	km, done, err := r.asm.Add(f)
	if !done && err == nil {
		return
	}
	r.kmShut = true
	if err != nil {
		c.logf("Belegung von %s verworfen: %v", r.peer, err)
		return
	}
	kmr, ok := c.cfg.Backend.(input.Keymapper)
	if !ok {
		return
	}
	c.kmMu.Lock()
	defer c.kmMu.Unlock()
	c.mu.Lock()
	current := c.rcv == r
	c.mu.Unlock()
	if !current { // der Besuch ist schon vorbei oder ersetzt: seine Belegung gilt nicht mehr
		return
	}
	if err := kmr.UseKeymap(km); err != nil {
		c.logf("Belegung von %s nicht eingespielt: %v", r.peer, err)
		return
	}
	c.foreign = true
}

// resetKeymap spielt die eigene Belegung zurück, wenn eine fremde eingespielt ist und when() unter kmMu zustimmt.
func (c *Controller) resetKeymap(when func() bool) {
	kmr, ok := c.cfg.Backend.(input.Keymapper)
	if !ok {
		return
	}
	c.kmMu.Lock()
	defer c.kmMu.Unlock()
	if !c.foreign || !when() {
		return
	}
	if err := kmr.UseKeymap(nil); err != nil {
		c.logf("eigene Belegung nicht zurückgesetzt: %v", err)
		return
	}
	c.foreign = false
}

func (c *Controller) pingReceiver(ctx context.Context, r *receiver) {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.mu.Lock()
			current := c.rcv == r
			c.mu.Unlock()
			if !current {
				return
			}
			err := c.writeReceiver(r, wire.Frame{Type: wire.TPing})
			if err != nil {
				return
			}
		}
	}
}

// writeReceiver schreibt einen Rahmen zum Sender, mit Frist: Ein Sender, der nicht liest, hält die Leitung höchstens
// writeWait lang auf.
func (c *Controller) writeReceiver(r *receiver, f wire.Frame) error {
	r.wmu.Lock()
	defer r.wmu.Unlock()
	r.conn.SetWriteDeadline(time.Now().Add(writeWait))
	return wire.Write(r.conn, f)
}

// sendReturn schickt den Rückweg zum Sender und beendet den Besuch hier. Das Schreiben läuft nebenher: Die Run-Schleife
// wartet nie auf einen Sender, der nicht liest (sonst blieben Rückweg, Notbremse und alle Ereignisse des Backends liegen).
// endReceive schließt die Leitung erst nach einer Sekunde, der Rahmen kommt also vorher an, wenn der Sender liest.
func (c *Controller) sendReturn(r *receiver, frac float64) {
	go c.writeReceiver(r, wire.Frame{Type: wire.TReturn, Event: input.Event{Side: r.side, Frac: frac}})
	c.endReceive(r, "Zeiger zurückgegeben")
}

func (c *Controller) endReceive(r *receiver, why string) {
	r.once.Do(func() {
		c.mu.Lock()
		if c.rcv == r {
			c.rcv = nil
		}
		next := c.snd
		c.mu.Unlock()
		// Kette A → B → C: Ist der Besuch von A hier zu Ende, hat auch das Weitersenden nach C keinen Sinn mehr, sonst
		// bliebe die Maus an B hängen und A käme nie wieder nach B.
		if next != nil {
			c.endSend(next, "Vorgänger weg", next.last)
		}
		// Hängende Tasten und Maustasten loslassen, damit drüben nichts gedrückt bleibt; danach spielt inject nichts mehr ein.
		r.kmu.Lock()
		r.ended = true
		for code, down := range r.keys {
			if down {
				c.cfg.Backend.Inject(input.Event{Kind: input.Key, Code: code, State: 0})
			}
		}
		for code, down := range r.buttons {
			if down {
				c.cfg.Backend.Inject(input.Event{Kind: input.Button, Code: code, State: 0})
			}
		}
		r.kmu.Unlock()
		c.cfg.Backend.Inject(input.Event{Kind: input.Mods})
		// Eigene Belegung zurück, wenn kein Besuch mehr läuft. Einen neueren Besuch setzt Accept selbst zurück.
		c.resetKeymap(func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			return c.rcv == nil
		})
		time.AfterFunc(time.Second, func() { r.conn.Close() }) // dem Sender Zeit geben, den Rückweg zu lesen
		c.logf("Besuch von %s beendet: %s", r.peer, why)
		c.Refresh()
		c.notify()
	})
}
