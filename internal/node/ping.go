// Ping, „wer ist aktiv“ (ein Zähler ohne Ende, Seriennummern-Arithmetik) und der Abgleich der Anordnung mit den
// Nachbarn; Angaben aus dem Ping speichert der Dienst gedrosselt (learnFromPing). Dazu Hilfen der Handler (readAll,
// stillPaired).

package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"

	"github.com/datlippi/seamwalk/internal/channel"
	"github.com/datlippi/seamwalk/internal/trust"
)

// ---- Anfragen ----

func (n *Node) handlePing(_ context.Context, r *channel.Request) channel.Response {
	n.setReachable(r.From.Name, nil) // er hat sich gemeldet: erreichbar, ein alter Grund gilt nicht mehr
	// Ein Dienst schickt immer „eingabe“ mit. Fehlt es, fragt ein Befehl (`seamwalk pruefen`, `nachbarn`) nur nach:
	// Dann bleibt alles, was der Dienst dort zuletzt gemeldet hat – sonst schlössen sich hier die Kanten zu ihm.
	if _, service := r.Meta["eingabe"]; service {
		n.learnFromPing(r.From.Name, r.RemoteHost, r.Meta["port"], r.Meta["platz"])
		n.learnActive(r.Meta["aktiv"], r.Meta["aktiv_zaehler"])
		n.setCanInput(r.From.Name, r.Meta["eingabe"] == "ja")
		n.setCanKeymap(r.From.Name, r.Meta["belegung"] == "ja")
		n.setCanCorner(r.From.Name, r.Meta["ueber_eck"] == "ja")
		n.learnNet(r.From.Name, r.Meta["netz"])
	}
	meta := n.pingMeta(r.From.Name)
	meta["name"] = n.cfg.Name
	n.mu.Lock()
	if strings.Contains(n.drift[r.From.Name], "nicht übernommen") {
		meta["seite_abgelehnt"] = "ja" // der Anfragende soll wissen, dass seine neuere Anordnung hier nicht gilt
	}
	n.mu.Unlock()
	// Wo ich den Anfragenden sehe: Er gleicht es mit seiner eigenen Anordnung ab.
	if p, ok := n.store.Get(r.From.Name); ok {
		meta["seite_von_dir"] = string(p.Side)
		meta["seite_bei_dir"] = string(p.There()) // wo ich mich bei dir sehe (über Eck nicht die Gegenseite)
		meta["seite_zeit"] = strconv.FormatInt(p.SideSet, 10)
		if p.SideByMap {
			meta["seite_karte"] = "ja" // die Seite kam von einer Karte: ein gesperrter Rechner übernimmt sie nicht
		}
		if p.Away {
			meta["abseits_bei_dir"] = "ja" // der Übergang steht abseits (auf der Karte nicht benachbart)
		}
	}
	return channel.Response{Meta: meta}
}

// pingMeta sind die Angaben im Ping an to und in der Antwort an to. Einem abgewiesenen Nachbarn sagt „eingabe=nein“, dass
// er seine Kante hierher schließen soll.
func (n *Node) pingMeta(to string) map[string]string {
	n.mu.Lock()
	active, seq := n.active, n.activeSeq
	n.mu.Unlock()
	takes := n.vis != nil && n.vis.RefusedUntil(to).IsZero() // nimmt dieser Rechner die Maus von to an?
	m := map[string]string{
		"aktiv":         active,
		"aktiv_zaehler": strconv.FormatUint(seq, 10),
		"platz":         strconv.FormatBool(n.cfg.Seat),
		"port":          strconv.Itoa(n.cfg.Port),
		"eingabe":       map[bool]string{true: "ja", false: "nein"}[takes],
		"ueber_eck":     "ja", // kennt Übergänge über Eck (seite_bei_dir, anordnen drueben)
	}
	if n.keymaps && n.vis != nil {
		m["belegung"] = "ja" // nimmt die Tastaturbelegung des Senders an (wire.TKeymap)
	}
	if r := n.netReport(to); r != "" {
		m["netz"] = r // eigener Eintrag und gehörte: das ganze Netz (netzkarte.go)
	}
	return m
}

// Der Zähler für „wer ist aktiv“ hat kein Ende: Er läuft über, und „neuer“ heißt weniger als seqAhead voraus
// (Seriennummern-Arithmetik wie RFC 1982). Ein Nachbar kann ihn darum nicht an eine Grenze treiben, hinter der kein
// Wechsel mehr gewinnt; ein Wert weiter voraus gilt als älter. Genau seqAhead auseinander, wo RFC 1982 offen lässt,
// ist keiner neuer; der nächste echte Wechsel zählt weiter und löst das auf.
const seqAhead = 1 << 63

// parseSeq liest einen gemeldeten Zähler.
func parseSeq(s string) (uint64, bool) {
	seq, err := strconv.ParseUint(s, 10, 64)
	return seq, err == nil
}

// newerSeq sagt, ob der Zähler a neuer ist als b.
func newerSeq(a, b uint64) bool {
	d := a - b // läuft absichtlich über
	return d != 0 && d < seqAhead
}

// raiseSeq hebt den Zähler auf den Wert des Absenders, wenn der neuer ist, damit der nächste Wechsel höher zählt als
// alles, was er schon kannte.
func (n *Node) raiseSeq(seqStr string) {
	if seq, ok := parseSeq(seqStr); ok {
		n.mu.Lock()
		if newerSeq(seq, n.activeSeq) {
			n.activeSeq = seq
		}
		n.mu.Unlock()
	}
}

// learnActive übernimmt, wer laut Nachbar aktiv ist, wenn dessen Zähler höher ist als der eigene. So erfährt auch
// ein Rechner, der nicht direkt mit dem neuen Rechner gekoppelt ist (b in b–a–c), wo die Maus ist.
func (n *Node) learnActive(name, seqStr string) {
	seq, ok := parseSeq(seqStr)
	if !ok || !trust.ValidName(name) {
		return
	}
	n.mu.Lock()
	if !newerSeq(seq, n.activeSeq) && (seq != n.activeSeq || name <= n.active) {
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

// learnEndpoint hält Adresse und Ports eines Nachbarn aktuell: Ein gekoppelter Rechner, der sich mit gültigem
// Zertifikat meldet, ist unter seiner Absender-IP und den Ports aus seinem Ping erreichbar – auch wenn der Router
// ihm eine neue Adresse gegeben hat.
func (n *Node) learnEndpoint(name, host, port string) {
	p, ok := n.store.Get(name)
	if !ok {
		return
	}
	q := withEndpoint(p, host, port)
	if q.Addr == p.Addr && q.Port == p.Port {
		return
	}
	if err := n.store.Update(name, func(x *trust.Peer) { x.Addr, x.Port = q.Addr, q.Port }); err != nil {
		n.log.Printf("neue Adresse von %s speichern: %v", name, err)
		return
	}
	n.log.Printf("%s ist jetzt unter %s erreichbar", name, net.JoinHostPort(q.Addr, strconv.Itoa(q.Port)))
}

// withEndpoint liefert p mit Absender-IP host und Port port, soweit beide gültig sind.
func withEndpoint(p trust.Peer, host, port string) trust.Peer {
	if ip := net.ParseIP(host); ip != nil && !ip.IsUnspecified() {
		p.Addr = host
	}
	if v, err := strconv.Atoi(port); err == nil && v > 0 && v < 65536 {
		p.Port = v
	}
	return p
}

// learnFromPing übernimmt Adresse, Port und Platz-Angabe aus dem Ping eines Nachbarn in einem Schreibvorgang, und
// höchstens einmal in PingLearnEvery je Nachbar: Ein Nachbar, der in jedem Ping andere Angaben schickt, schreibt
// peers.json nicht bei jedem Ping neu. Eine gedrosselte Änderung kommt mit seinem nächsten Ping.
func (n *Node) learnFromPing(name, host, port, seatStr string) {
	p, ok := n.store.Get(name)
	if !ok {
		return
	}
	q := withEndpoint(p, host, port)
	if seat, err := strconv.ParseBool(seatStr); err == nil {
		q.Seat = seat
	}
	if q.Addr == p.Addr && q.Port == p.Port && q.Seat == p.Seat {
		return
	}
	if !n.brakes.allow("ping", name, PingLearnEvery) {
		return
	}
	if err := n.store.Update(name, func(x *trust.Peer) { x.Addr, x.Port, x.Seat = q.Addr, q.Port, q.Seat }); err != nil {
		n.log.Printf("Angaben von %s speichern: %v", name, err)
		return
	}
	if q.Addr != p.Addr || q.Port != p.Port {
		n.log.Printf("%s ist jetzt unter %s erreichbar", name, net.JoinHostPort(q.Addr, strconv.Itoa(q.Port)))
	}
	if q.Seat != p.Seat {
		if msg := SeatConflict(n.cfg.Name, n.cfg.Seat, n.store.List()); q.Seat && msg != "" {
			n.log.Print(msg)
		}
		n.publish()
	}
}

// SideMismatch sagt auf Deutsch, wenn der Nachbar p die Anordnung anders sieht als dieser Rechner (self). theirView
// ist die Seite, auf der p diesen Rechner sieht (passend: p.There()); theirThere die Seite, auf der p sich hier sieht
// (passend: p.Side; leer bei älteren Versionen, die nur die Gegenseite kennen). "" = stimmt oder unbekannt.
// peers sind die Nachbarn hier: Ist die Seite, auf die der Vorschlag p stellen würde, schon belegt, nennt der Hinweis
// den Befehl für p, der dort die Sicht von hier übernimmt.
func SideMismatch(self string, p trust.Peer, peers []trust.Peer, theirView, theirThere string) string {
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
	what := fmt.Sprintf("%s sieht die Anordnung anders: dort %s, hier %s", p.Name, sidePhrase(self, p.Name, their), sidePhrase(p.Name, self, p.Side))
	for _, q := range peers {
		if q.Name != p.Name && q.Side == mine { // hier belegt: p übernimmt die Sicht von hier
			cmd := fmt.Sprintf("seamwalk anordnen %s %s", self, p.There())
			if p.There().Opposite() != p.Side {
				cmd += " --drueben " + string(p.Side)
			}
			return fmt.Sprintf("%s – hier steht %s schon %s; abgleichen auf %s mit `%s`", what, q.Name, mine, p.Name, cmd)
		}
	}
	cmd := fmt.Sprintf("seamwalk anordnen %s %s", p.Name, mine)
	if mine.Opposite() != their {
		cmd += " --drueben " + string(their)
	}
	return fmt.Sprintf("%s – abgleichen mit `%s`", what, cmd)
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

// wherePhrase sagt es als Satz mit dem Rechner vorn: "a steht oberhalb von b".
func wherePhrase(who, other string, side trust.Side) string {
	return who + " " + strings.Replace(sidePhrase(who, other, side), "steht "+who+" ", "steht ", 1)
}

// noteSideDrift gleicht die Anordnung mit einem Nachbarn ab, der sie anders sieht (etwa weil er beim Umstellen aus
// war): Die neuere Einstellung gilt. Ist die des Nachbarn neuer, übernimmt dieser Rechner sie; ist die eigene neuer,
// übernimmt der Nachbar sie bei seinem nächsten Ping. Ohne Zeitangabe (ältere Version) bleibt es bei einem Hinweis.
// refused ist „ja“, wenn der Nachbar die neuere Anordnung von hier nicht übernehmen konnte (Seite dort belegt).
// byMap: Die Einstellung des Nachbarn kam von einer Karte. Mit „anordnung_sperren“ übernimmt dieser Rechner sie nicht,
// sonst ginge eine Kartenänderung, die ein Dritter machte, während dieser Rechner aus war, an der Sperre vorbei.
func (n *Node) noteSideDrift(p trust.Peer, theirView, theirThere, theirTime, refused string, theirAway, byMap bool) {
	msg := SideMismatch(n.cfg.Name, p, n.store.List(), theirView, theirThere)
	at, _ := strconv.ParseInt(theirTime, 10, 64)
	locked := byMap && n.cfg.ArrangeLocked && at > p.SideSet
	const lockedNote = " (nicht übernommen: sie kam von einer Karte, und das Umstellen über andere Karten ist hier gesperrt)"
	if msg == "" && theirView != "" && theirAway != p.Away && at > p.SideSet {
		// Gleiche Seiten, aber nur einer sieht den Übergang abseits: Die neuere Einstellung gilt.
		if locked {
			msg = fmt.Sprintf("%s sieht den Übergang %s", p.Name, map[bool]string{true: "abseits", false: "offen"}[theirAway]) + lockedNote
		} else if err := n.store.Update(p.Name, func(x *trust.Peer) { x.Away, x.SideSet, x.SideByMap = theirAway, at, byMap }); err == nil {
			n.refreshEdges()
			n.publish()
		}
	} else if msg == "" && theirView != "" && theirAway != p.Away && refused == "ja" {
		msg = fmt.Sprintf("%s konnte die Anordnung von hier nicht übernehmen (Umstellen über Karten dort gesperrt): hier steht der Übergang %s", p.Name, map[bool]string{true: "abseits", false: "offen"}[p.Away])
	} else if locked && msg != "" {
		msg += lockedNote
	} else if msg != "" {
		their, _ := trust.ParseSide(theirView)
		mine := their.Opposite()
		if t, err := trust.ParseSide(theirThere); err == nil {
			mine = t
		}
		if at > p.SideSet {
			// SetLink prüft unter der Dateisperre, dass hier kein anderer an dieser Seite steht.
			err := n.store.SetLink(p.Name, mine, their, at, theirAway, byMap)
			var taken *trust.SideTakenError
			switch {
			case err == nil:
				q, _ := n.store.Get(p.Name)
				n.refreshEdges()
				n.publish()
				n.log.Printf("%s hat die Anordnung geändert – übernommen: %s", p.Name, wherePhrase(p.Name, n.cfg.Name, q.Side))
				if n.desk != nil {
					n.desk.Notify("Anordnung übernommen", wherePhrase(p.Name, n.cfg.Name, q.Side))
				}
				msg = ""
			case errors.As(err, &taken):
				msg += fmt.Sprintf(" (nicht übernommen: hier steht %s schon %s)", taken.Holder, mine)
			}
		} else if at != 0 && at < p.SideSet && refused != "ja" {
			msg = "" // der Nachbar zieht beim nächsten Ping nach
		} else if refused == "ja" {
			msg = p.Name + " konnte die Anordnung von hier nicht übernehmen (dort ist die Seite belegt oder das Umstellen über Karten gesperrt). " + msg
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

// learnSeat übernimmt, ob ein Nachbar sich als Platz-Rechner meldet; die Einstellung kann sich nach dem Koppeln ändern.
// Das ist seine eigene Angabe: Sie öffnet keine Kante und bringt ihm kein Mikrofon (micNode, edge.Allowed), sie wird
// nur angezeigt. Melden sich mehrere als Platz-Rechner, steht es im Protokoll (und in `seamwalk pruefen`).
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
		if msg := SeatConflict(n.cfg.Name, n.cfg.Seat, n.store.List()); seat && msg != "" {
			n.log.Print(msg)
		}
		n.publish()
	}
}

// SeatConflict meldet, wenn sich mehr als ein Rechner Platz-Rechner nennt (dieser selbst eingeschlossen): Platz-Rechner
// gibt es einen. Dann ist eine Einstellung falsch, oder ein Nachbar behauptet es. "" = kein Widerspruch.
func SeatConflict(selfName string, selfSeat bool, peers []trust.Peer) string {
	var names []string
	if selfSeat {
		names = append(names, selfName+" (dieser Rechner)")
	}
	for _, p := range peers {
		if p.Seat {
			names = append(names, p.Name)
		}
	}
	if len(names) < 2 {
		return ""
	}
	return fmt.Sprintf("mehrere Rechner melden sich als Platz-Rechner: %s – „platz: true“ gehört nur auf den Rechner, an dem du sitzt; das Mikrofon „Platz-Rechner“ nimmt nur bei dem auf, der diesen Rechner gerade steuert",
		strings.Join(names, ", "))
}

// errNotPaired ist die Antwort an einen Absender, der entkoppelt wurde, während seine Nutzdaten kamen.
var errNotPaired = errors.New("nicht mehr gekoppelt")

// stillPaired sagt, ob der Absender von r noch gekoppelt ist. Handler fragen das unmittelbar vor ihrer Wirkung
// (Zwischenablage setzen, Datei ablegen): Sind die Nutzdaten ganz da, schließt DropPeer die Anfrage nicht mehr.
func (n *Node) stillPaired(r *channel.Request) bool {
	p, ok := n.store.ByFingerprint(r.From.Fingerprint)
	return ok && p.Name == r.From.Name
}

func readAll(r *channel.Request, max int64) ([]byte, error) {
	if r.Length > max {
		return nil, fmt.Errorf("zu groß: %d Bytes (Grenze %d)", r.Length, max)
	}
	return io.ReadAll(io.LimitReader(r.Body, max))
}
