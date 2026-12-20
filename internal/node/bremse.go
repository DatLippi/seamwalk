// Bremsen gegen Fluten: Ratenbegrenzung je Nachbar (sperren, Änderungen aus dem Ping), zusammengefasste Meldungen
// „Datei von …“ und gedrosselte Protokollzeilen für abgewiesene Handschläge.

package node

import (
	"fmt"
	"net"
	"sync"
	"time"
)

// Grenzen der Bremsen. LockEvery: so oft nimmt der Dienst höchstens ein „sperren“ je Nachbar an. PingLearnEvery: so oft
// speichert er höchstens Änderungen aus dem Ping eines Nachbarn (Adresse, Port, Platz); ein Dienst pingt alle 15 s, eine
// gedrosselte Änderung kommt also mit dem nächsten Ping. FileNoteEvery: so lange fasst er weitere Meldungen „Datei von …“
// eines Nachbarn zu einer zusammen. RejectLogEvery: so oft schreibt er höchstens eine Zeile „abgewiesen“ je Absender;
// rejectLogHosts Absender merkt er sich, alle weiteren zählen gemeinsam.
const (
	LockEvery      = 3 * time.Second
	PingLearnEvery = 10 * time.Second
	FileNoteEvery  = 5 * time.Second
	RejectLogEvery = time.Minute
	rejectLogHosts = 256
)

// otherHosts ist der gemeinsame Schlüssel der Drossel, wenn sie sich keinen weiteren Absender merken kann.
const otherHosts = "weitere Absender"

// brakes hält den Zustand aller Bremsen eines Knotens. Die Schlüssel von last und files sind Namen gekoppelter Rechner
// (begrenzt durch die Vertrauensliste); rejects ist auf rejectLogHosts Einträge begrenzt.
type brakes struct {
	mu        sync.Mutex
	now       func() time.Time
	fileEvery time.Duration
	last      map[string]time.Time  // Art und Nachbar → letzte angenommene Anfrage
	files     map[string]int        // Nachbar → Dateien seit der letzten Meldung, solange sein Fenster offen ist
	rejects   map[string]*rejectLog // Absender → letzte Zeile und seither gedrosselte Versuche
	windows   map[string]*burstWin  // Art und Nachbar → Fenster für allowN
}

type rejectLog struct {
	at      time.Time
	skipped int
}

func newBrakes() *brakes {
	return &brakes{now: time.Now, fileEvery: FileNoteEvery, last: map[string]time.Time{}, files: map[string]int{}, rejects: map[string]*rejectLog{}}
}

// allow sagt, ob der Nachbar peer eine Anfrage der Art kind wieder stellen darf (die letzte angenommene liegt mindestens
// every zurück), und merkt sie sich dann.
func (b *brakes) allow(kind, peer string, every time.Duration) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	key := kind + "\x00" + peer
	now := b.now()
	if at, ok := b.last[key]; ok && now.Sub(at) < every {
		return false
	}
	b.last[key] = now
	return true
}

// allowN sagt, ob der Nachbar peer eine Anfrage der Art kind stellen darf: höchstens burst in einem Fenster von window
// (das Fenster beginnt mit der ersten Anfrage danach). Die Schlüssel sind Namen gekoppelter Rechner.
func (b *brakes) allowN(kind, peer string, burst int, window time.Duration) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.windows == nil {
		b.windows = map[string]*burstWin{}
	}
	key := kind + "\x00" + peer
	now := b.now()
	w := b.windows[key]
	if w == nil || now.Sub(w.start) >= window {
		w = &burstWin{start: now}
		b.windows[key] = w
	}
	if w.count >= burst {
		return false
	}
	w.count++
	return true
}

type burstWin struct {
	start time.Time
	count int
}

// rejected sagt, ob für einen abgewiesenen Handschlag von remote eine Zeile ins Protokoll gehört, und wie viele
// Versuche seit der letzten Zeile für denselben Absender gedrosselt wurden (other: sie zählen unter otherHosts).
func (b *brakes) rejected(remote string) (write bool, skipped int, other bool) {
	key := rejectKey(remote)
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	if _, ok := b.rejects[key]; !ok && len(b.rejects) >= rejectLogHosts {
		b.pruneRejects(now)
		if len(b.rejects) >= rejectLogHosts {
			key = otherHosts
		}
	}
	e := b.rejects[key]
	if e == nil {
		e = &rejectLog{}
		b.rejects[key] = e
	} else if now.Sub(e.at) < RejectLogEvery {
		e.skipped++
		return false, 0, key == otherHosts
	}
	skipped, e.at, e.skipped = e.skipped, now, 0
	return true, skipped, key == otherHosts
}

// pruneRejects vergisst Absender, deren letzte Zeile länger als RejectLogEvery zurückliegt. Gedrosselte Versuche, die
// dabei noch nicht gemeldet waren, wandern zu otherHosts und kommen mit dessen nächster Zeile.
func (b *brakes) pruneRejects(now time.Time) {
	lost := 0
	for k, e := range b.rejects {
		if k != otherHosts && now.Sub(e.at) >= RejectLogEvery {
			lost += e.skipped
			delete(b.rejects, k)
		}
	}
	if lost > 0 {
		if b.rejects[otherHosts] == nil {
			b.rejects[otherHosts] = &rejectLog{at: now}
		}
		b.rejects[otherHosts].skipped += lost
	}
}

// rejectKey ist der Schlüssel eines Absenders: seine IP ohne Port, IPv6 je /64 (wie die Plätze vor dem Kopf im Kanal).
func rejectKey(remote string) string {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() != nil {
		return host
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

// logRejected schreibt einen abgewiesenen Handschlag gedrosselt ins Protokoll (Server.Rejected): je Absender höchstens
// eine Zeile in RejectLogEvery, mit der Zahl der seither gedrosselten Versuche.
func (n *Node) logRejected(remote string, err error) {
	write, skipped, other := n.brakes.rejected(remote)
	if !write {
		return
	}
	switch {
	case skipped > 0 && other:
		n.log.Printf("abgewiesen: %s – %v (seit der letzten Zeile %d weitere von anderen Absendern)", remote, err, skipped)
	case skipped > 0:
		n.log.Printf("abgewiesen: %s – %v (seit der letzten Zeile %d weitere von dort)", remote, err, skipped)
	default:
		n.log.Printf("abgewiesen: %s – %v", remote, err)
	}
}

// noteFile meldet eine angekommene Datei auf dem Desktop. Die erste eines Nachbarn kommt sofort; weitere, die binnen
// FileNoteEvery folgen, fasst eine Meldung am Ende des Fensters zusammen (flushFileNotes).
func (n *Node) noteFile(from, name string) {
	if n.desk == nil {
		return
	}
	b := n.brakes
	b.mu.Lock()
	if _, open := b.files[from]; open {
		b.files[from]++
		b.mu.Unlock()
		return
	}
	b.files[from] = 0
	every := b.fileEvery
	b.mu.Unlock()
	n.desk.Notify("Datei von "+from, name)
	time.AfterFunc(every, func() { n.flushFileNotes(from) })
}

// flushFileNotes schließt das Fenster eines Nachbarn und meldet, wie viele Dateien darin noch kamen.
func (n *Node) flushFileNotes(from string) {
	b := n.brakes
	b.mu.Lock()
	more := b.files[from]
	delete(b.files, from)
	b.mu.Unlock()
	if n.desk == nil {
		return
	}
	switch {
	case more == 1:
		n.desk.Notify("Datei von "+from, "1 weitere Datei")
	case more > 1:
		n.desk.Notify("Dateien von "+from, fmt.Sprintf("%d weitere Dateien", more))
	}
}
