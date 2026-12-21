package pairing

import (
	"context"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/datlippi/seamwalk/internal/cpace"
	"github.com/datlippi/seamwalk/internal/identity"
	"github.com/datlippi/seamwalk/internal/ui"
	"golang.org/x/crypto/hkdf"
)

// Hello ist das, was beide Seiten nach dem Schlüsseltausch austauschen.
type Hello struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerabdruck"`
	Port        int    `json:"port"`
	// Side schickt nur der beitretende Rechner: wo der wartende Rechner aus seiner Sicht steht.
	Side string `json:"seite,omitempty"`
	// Seat: Dieser Rechner ist der Platz-Rechner (dort sitzt man).
	Seat bool `json:"platz,omitempty"`
	// Cert ist das eigene Zertifikat samt Schlüssel, nur im eigenen Hello: Damit weist dieser Rechner den Besitz
	// des Schlüssels zu Fingerprint nach. Es geht nicht übers Netz; ohne Cert fehlt der Nachweis, und die
	// Gegenseite lehnt ab (so verhält sich eine Version vor dem Nachweis).
	Cert *tls.Certificate `json:"-"`
}

// helloWire ist das Hello auf der Leitung: dazu das Zertifikat (DER) und die Signatur über einen Wert aus dem
// CPace-Schlüssel dieses Versuchs. Ältere Gegenstellen schicken beides nicht und lesen es nicht.
type helloWire struct {
	Hello
	CertDER []byte `json:"zertifikat,omitempty"`
	Proof   []byte `json:"beleg,omitempty"`
}

// Rollen im Besitznachweis: Jede Seite signiert ihren eigenen Wert, so passt kein Nachweis zur anderen Richtung.
const (
	roleJoiner = "beitretend"
	roleWaiter = "wartend"
)

// proofBinding leitet aus dem CPace-Schlüssel den Wert ab, den eine Seite signiert. Er gilt nur für diesen Versuch:
// Wer einen fremden Nachweis weiterreicht, hat einen anderen Schlüssel.
func proofBinding(key []byte, role string) []byte {
	r := hkdf.New(sha256.New, key, nil, []byte("seamwalk koppeln beleg "+role))
	b := make([]byte, 32)
	io.ReadFull(r, b)
	return b
}

// proofMessage ist, was eine Seite signiert.
func proofMessage(binding []byte) []byte {
	return append([]byte("seamwalk koppeln beleg/1\n"), binding...)
}

// marshalHello verpackt das eigene Hello samt Besitznachweis (ohne Cert ohne Nachweis).
func marshalHello(h Hello, binding []byte) ([]byte, error) {
	w := helloWire{Hello: h}
	if h.Cert != nil && len(h.Cert.Certificate) > 0 {
		signer, ok := h.Cert.PrivateKey.(crypto.Signer)
		if !ok {
			return nil, errors.New("eigener Schlüssel kann nicht signieren")
		}
		digest := sha256.Sum256(proofMessage(binding))
		sig, err := signer.Sign(rand.Reader, digest[:], crypto.SHA256)
		if err != nil {
			return nil, fmt.Errorf("Besitznachweis: %w", err)
		}
		w.CertDER, w.Proof = h.Cert.Certificate[0], sig
	}
	return json.Marshal(w)
}

// verify prüft das Hello der Gegenstelle: Port gültig, Fingerabdruck gehört zum mitgeschickten Zertifikat, nicht
// der eigene, und die Signatur über binding stammt vom Schlüssel dieses Zertifikats. who nennt die Gegenstelle.
func (w helloWire) verify(binding []byte, own, who string) error {
	if len(w.CertDER) == 0 || len(w.Proof) == 0 {
		return fmt.Errorf("%s weist den Besitz seines Schlüssels nicht nach – vermutlich eine ältere seamwalk-Version; seamwalk auf beiden Rechnern aktualisieren und neu koppeln", who)
	}
	if w.Port < 1 || w.Port > 65535 {
		return fmt.Errorf("%s nennt einen ungültigen Port (%d)", who, w.Port)
	}
	cert, err := x509.ParseCertificate(w.CertDER)
	if err != nil {
		return fmt.Errorf("%s schickt ein unlesbares Zertifikat", who)
	}
	if identity.Fingerprint(w.CertDER) != w.Fingerprint {
		return fmt.Errorf("%s nennt einen Fingerabdruck, der nicht zu seinem Zertifikat passt", who)
	}
	if w.Fingerprint == own {
		return fmt.Errorf("%s hat dasselbe Zertifikat wie dieser Rechner (kopierter Einstellungsordner?) – dort cert.pem und key.pem löschen, dann neu koppeln", who)
	}
	if err := checkProof(cert, binding, w.Proof); err != nil {
		return fmt.Errorf("%s weist den Besitz seines Schlüssels nicht nach (Signatur ungültig)", who)
	}
	return nil
}

func checkProof(cert *x509.Certificate, binding, sig []byte) error {
	switch cert.PublicKeyAlgorithm {
	case x509.ECDSA:
		return cert.CheckSignature(x509.ECDSAWithSHA256, proofMessage(binding), sig)
	}
	return errors.New("unbekannter Schlüsseltyp")
}

// Antworten des wartenden Rechners (erstes Byte des letzten Rahmens).
const (
	replyOK      byte = 1
	replyWrong   byte = 2
	replyLocked  byte = 3
	replyExpired byte = 4
	replyUsed    byte = 5
	// replyRejected: Code stimmt, aber der wartende Rechner lehnt den Beitretenden ab (Name). Danach folgt der
	// versiegelte Grund.
	replyRejected byte = 6
)

// Rejected heißt: Der Code stimmte, aber eine Seite lehnt die Kopplung ab (etwa wegen des Namens). Keine Seite hat
// etwas gespeichert, der Code bleibt gültig.
type Rejected struct {
	By     string // "hier" oder der Name der Gegenstelle
	Reason string
}

func (r *Rejected) Error() string {
	reason := ui.Clean(r.Reason) // kommt bei einer Ablehnung vom anderen Rechner
	if r.By == "" {
		return "abgelehnt: " + reason
	}
	return r.By + " lehnt ab: " + reason
}

// confirm ist die letzte Nachricht des Beitretenden: Er hat die Antwort des wartenden Rechners geprüft.
type confirm struct {
	OK     bool   `json:"ok"`
	Reason string `json:"grund,omitempty"`
}

const (
	maxFrame  = 4096
	ioTimeout = 10 * time.Second
)

// firstFrameTimeout begrenzt, wie lange eine stumme Verbindung ihren Platz am Kopplungs-Port hält.
const firstFrameTimeout = 2 * time.Second

// pendingKey ist der Schlüssel, unter dem ein Absender zählt: IPv4 je Adresse, IPv6 je /64.
func pendingKey(host string) string {
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() != nil {
		return host
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

func hostOnly(addr string) string {
	h, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return h
}

// DialTimeout begrenzt das Warten auf einen Rechner, der Pakete verwirft (Firewall).
const DialTimeout = 5 * time.Second

// Probe prüft, ob unter addr jemand auf eine Kopplung wartet, ohne einen Versuch zu verbrauchen.
func Probe(ctx context.Context, addr string) error {
	d := net.Dialer{Timeout: DialTimeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("%s nicht erreichbar: %w", addr, err)
	}
	return conn.Close()
}

// channelID ist CPaces CI: beide Rollen und die Protokollversion (draft-irtf-cfrg-cpace-21, Abschnitt 10.1). Bis
// 0.5.0 koppelte seamwalk mit filippo.io/cpace (draft-haase-cpace-01, Version „seamwalk/1“); dessen erste Nachricht
// ist genau oldMsgALen Bytes lang und wird hier erkannt, damit die Meldung die Ursache nennt.
var channelID = cpace.LVCat([]byte("seamwalk-koppeln-a"), []byte("seamwalk-koppeln-b"), []byte("seamwalk/2"))

const oldMsgALen = 16 + 32

// errOldPeer: Die Gegenstelle spricht die Kopplung von seamwalk 0.5.0 oder älter.
var errOldPeer = errors.New("der andere Rechner hat ein älteres seamwalk (0.5.0 oder früher) – seamwalk auf beiden Rechnern aktualisieren, dann neu koppeln")

// Result ist eine gelungene Kopplung aus Sicht dieses Rechners.
type Result struct {
	Peer       Hello
	RemoteAddr string // Adresse der Gegenstelle ohne Port
}

// Serve nimmt auf ln Kopplungsversuche an, bis einer gelingt, der Code abläuft, die Sitzung sperrt oder ctx endet.
// onAttempt (darf nil sein) erfährt Fehlversuche und Ablehnungen.
func Serve(ctx context.Context, ln net.Listener, s *Session, self Hello, onAttempt func(remote string, err error)) (*Result, error) {
	return ServeCheck(ctx, ln, s, self, nil, onAttempt)
}

// Grenzen für Verbindungen zum Kopplungs-Port. Bis zur ersten Nachricht laufen Verbindungen nebeneinander, damit
// ein stummer Fremder niemanden aufhält; danach rät immer nur einer (turn).
const (
	// MaxPendingPerHost: gleichzeitige Verbindungen je Absender (IPv4-Adresse, IPv6 je /64).
	MaxPendingPerHost = 8
	// MaxPending: gleichzeitige Verbindungen insgesamt.
	MaxPending = 64
	// maxNoiseReports: Meldungen über Verbindungen, die keinen Code geraten haben (stumm, Müll, anderes Protokoll),
	// je Sitzung; je Absender höchstens eine. Mit höchstens MaxFailures Fehlversuchen, MaxRejections Ablehnungen und
	// einer Meldung zum Ende bleibt die Liste der Versuche (Terminal, Oberfläche) damit kurz.
	maxNoiseReports = 8
)

// noGuess ist der Fehler einer Verbindung, die keinen Code geraten hat. Er kostet keinen Fehlversuch und wird je
// Absender nur einmal gemeldet.
type noGuess struct{ err error }

func (e *noGuess) Error() string { return e.err.Error() }
func (e *noGuess) Unwrap() error { return e.err }

// ServeCheck ist Serve mit einer Prüfung: check (darf nil sein) sieht das Hello des Beitretenden, nachdem der Code
// und der Besitz seines Schlüssels bewiesen sind, und kann ablehnen. Gespeichert wird erst, wenn beide Seiten
// einverstanden sind: Der Beitretende prüft seinerseits das Hello dieses Rechners und bestätigt; erst dann ist der
// Code verbraucht. Eine Ablehnung verbraucht weder den Code noch einen Fehlversuch, zählt aber gegen MaxRejections.
// Endet ctx, endet auch ein laufender Versuch; vor der Bestätigung des Beitretenden speichert keine Seite (bricht er
// erst nach dem Absenden seiner Bestätigung ab, kann dieser Rechner schon gespeichert haben). Kehrt ServeCheck zurück, läuft kein
// Versuch mehr und onAttempt wird nicht mehr gerufen.
func ServeCheck(parent context.Context, ln net.Listener, s *Session, self Hello, check func(Hello) error, onAttempt func(remote string, err error)) (*Result, error) {
	ctx, cancel := context.WithCancel(parent)
	sv := &serveRun{s: s, self: self, check: check, onAttempt: onAttempt, end: cancel,
		turn: make(chan struct{}, 1), pending: map[string]int{}, noisy: map[string]bool{}}
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	expiry := time.AfterFunc(time.Until(s.Expires()), func() { ln.Close() }) // Ablauf: Accept kehrt zurück
	var acceptErr error
	for {
		conn, err := ln.Accept()
		if err != nil {
			acceptErr = err
			break
		}
		key, ok := sv.take(conn.RemoteAddr().String())
		if !ok {
			conn.Close()
			continue
		}
		sv.wg.Add(1)
		go sv.handle(ctx, conn, key)
	}
	cancel()
	sv.wg.Wait()
	stop()
	expiry.Stop()
	ln.Close() // auch nach Erfolg: sonst bleibt der Port belegt, bis Go den Hörer wegräumt (zweites Koppeln aus der Oberfläche)
	if sv.res != nil {
		return sv.res, nil
	}
	if parent.Err() != nil {
		return nil, parent.Err()
	}
	if st := s.State(); st != Waiting {
		return nil, stateErr(st)
	}
	return nil, acceptErr
}

// serveRun ist der Zustand eines ServeCheck-Laufs.
type serveRun struct {
	s         *Session
	self      Hello
	check     func(Hello) error
	onAttempt func(remote string, err error)
	end       context.CancelFunc // beendet den Lauf (Erfolg, Endzustand)
	turn      chan struct{}      // wer ihn hält, rät gerade
	wg        sync.WaitGroup

	mu           sync.Mutex
	res          *Result
	pending      map[string]int // offene Verbindungen je Absender
	pendingTotal int
	noisy        map[string]bool // Absender, deren Verbindung ohne Rateversuch schon gemeldet ist
}

func (sv *serveRun) take(remote string) (string, bool) {
	key := pendingKey(hostOnly(remote))
	sv.mu.Lock()
	defer sv.mu.Unlock()
	if sv.pending[key] >= MaxPendingPerHost || sv.pendingTotal >= MaxPending {
		return "", false
	}
	sv.pending[key]++
	sv.pendingTotal++
	return key, true
}

func (sv *serveRun) free(key string) {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	if sv.pending[key]--; sv.pending[key] <= 0 {
		delete(sv.pending, key)
	}
	sv.pendingTotal--
}

// report meldet einen Versuch an onAttempt, nacheinander; Verbindungen ohne Rateversuch nur einmal je Absender und
// höchstens maxNoiseReports-mal.
func (sv *serveRun) report(remote string, err error) {
	if sv.onAttempt == nil {
		return
	}
	sv.mu.Lock()
	defer sv.mu.Unlock()
	var ng *noGuess
	if errors.As(err, &ng) {
		key := pendingKey(hostOnly(remote))
		if sv.noisy[key] || len(sv.noisy) >= maxNoiseReports {
			return
		}
		sv.noisy[key] = true
	}
	sv.onAttempt(remote, err)
}

func (sv *serveRun) handle(ctx context.Context, conn net.Conn, key string) {
	defer sv.wg.Done()
	defer sv.free(key)
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() }) // Abbrechen beendet auch einen laufenden Versuch
	defer stop()
	remote := conn.RemoteAddr().String()
	// Die erste Nachricht schickt der Beitretende sofort; wer schweigt, belegt nur seinen eigenen Platz.
	conn.SetDeadline(time.Now().Add(firstFrameTimeout))
	msgA, err := readFrame(conn)
	if errors.Is(err, io.EOF) {
		return // Probe
	}
	if err != nil {
		if ctx.Err() == nil {
			sv.report(remote, &noGuess{fmt.Errorf("Kopplung abgebrochen: %w", err)})
		}
		return
	}
	// Rateversuche laufen nacheinander, damit niemand den Code gleichzeitig mehrfach raten kann.
	select {
	case sv.turn <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer func() { <-sv.turn }()
	if ctx.Err() != nil {
		return
	}
	conn.SetDeadline(time.Now().Add(ioTimeout))
	res, err := serveOne(ctx, conn, msgA, sv.s, sv.self, sv.check)
	if err == nil {
		sv.mu.Lock()
		sv.res = res
		sv.mu.Unlock()
		sv.end()
		return
	}
	if ctx.Err() != nil {
		return // abgebrochen oder schon beendet: kein Versuch mehr, den jemand sehen müsste
	}
	sv.report(remote, err)
	if sv.s.State() != Waiting {
		sv.end()
	}
}

func stateErr(st State) error {
	switch st {
	case Expired:
		return ErrExpired
	case Locked:
		return ErrLocked
	case Paired:
		return ErrUsed
	}
	return nil
}

func serveOne(ctx context.Context, conn net.Conn, msgA []byte, s *Session, self Hello, check func(Hello) error) (*Result, error) {
	code, err := s.Begin()
	if err != nil {
		writeFrame(conn, []byte{replyFor(err)})
		return nil, err
	}
	msgB, key, err := cpace.Exchange([]byte(code), channelID, msgA, nil)
	if err != nil && len(msgA) == oldMsgALen {
		return nil, &noGuess{errOldPeer}
	}
	if err != nil {
		// Ohne gültige erste Nachricht entsteht kein Schlüssel: Wer Müll schickt, rät keinen Code und verbraucht
		// keinen Fehlversuch.
		return nil, &noGuess{fmt.Errorf("ungültige Nachricht: %w", err)}
	}
	if err := writeFrame(conn, msgB); err != nil {
		// Die Antwort kam nicht an (etwa RST gleich nach der ersten Nachricht): Ohne sie kann der andere den Code
		// nicht prüfen, er hat also nicht geraten.
		return nil, &noGuess{fmt.Errorf("Kopplung abgebrochen: %w", err)}
	}
	sealedB, err := readFrame(conn)
	if err != nil {
		// Wer nach dem Austausch abbricht, hat einen Versuch verbraucht.
		s.Finish(false)
		return nil, fmt.Errorf("Kopplung abgebrochen: %w", err)
	}
	toServer, toClient, toServerConfirm := deriveKeys(key)
	var w helloWire
	plain, err := open(toServer, sealedB)
	if err == nil {
		err = json.Unmarshal(plain, &w)
	}
	peer := w.Hello
	if err != nil || peer.Name == "" || peer.Fingerprint == "" {
		st := s.Finish(false)
		reply := replyWrong
		if st == Locked {
			reply = replyLocked
		}
		writeFrame(conn, []byte{reply})
		return nil, ErrWrongCode
	}
	// Der Code ist bewiesen. Ab hier zählt nichts mehr als Fehlversuch, eine Ablehnung aber gegen MaxRejections.
	err = w.verify(proofBinding(key, roleJoiner), self.Fingerprint, "der beitretende Rechner")
	if err == nil && check != nil {
		err = check(peer)
	}
	if err != nil {
		writeFrame(conn, append([]byte{replyRejected}, seal(toClient, []byte(err.Error()))...))
		s.Reject()
		return nil, &Rejected{By: "", Reason: err.Error()}
	}
	body, err := marshalHello(self, proofBinding(key, roleWaiter))
	if err != nil {
		return nil, err
	}
	if err := writeFrame(conn, append([]byte{replyOK}, seal(toClient, body)...)); err != nil {
		return nil, fmt.Errorf("Kopplung abgebrochen: %w", err)
	}
	sealedC, err := readFrame(conn)
	if err != nil {
		return nil, fmt.Errorf("keine Bestätigung von %s: %w", peer.Name, err)
	}
	var c confirm
	plain, err = open(toServerConfirm, sealedC)
	if err == nil {
		err = json.Unmarshal(plain, &c)
	}
	if err != nil {
		return nil, fmt.Errorf("unlesbare Bestätigung von %s", peer.Name)
	}
	if !c.OK {
		s.Reject()
		return nil, &Rejected{By: peer.Name, Reason: ui.Clean(c.Reason)}
	}
	if err := ctx.Err(); err != nil {
		return nil, err // abgebrochen: nicht mehr zustimmen, der Beitretende bekommt keine Quittung
	}
	if st := s.Finish(true); st != Paired {
		writeFrame(conn, []byte{replyFor(stateErr(st))})
		return nil, stateErr(st)
	}
	if err := writeFrame(conn, []byte{replyOK}); err != nil {
		return nil, fmt.Errorf("Kopplung abgebrochen: %w", err)
	}
	host, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
	return &Result{Peer: peer, RemoteAddr: host}, nil
}

func replyFor(err error) byte {
	switch {
	case errors.Is(err, ErrExpired):
		return replyExpired
	case errors.Is(err, ErrLocked):
		return replyLocked
	case errors.Is(err, ErrUsed):
		return replyUsed
	}
	return replyWrong
}

// Join koppelt sich mit dem wartenden Rechner unter addr (host:port).
func Join(ctx context.Context, addr, code string, self Hello) (*Result, error) {
	return JoinCheck(ctx, addr, code, self, nil)
}

// JoinCheck ist Join mit einer Prüfung des wartenden Rechners (check darf nil sein). Ein Ergebnis gibt es nur, wenn
// beide Seiten zugestimmt haben; dann speichert auch der wartende Rechner. Endet ctx vor der Zustimmung, stimmt
// dieser Rechner nicht mehr zu.
func JoinCheck(ctx context.Context, addr, code string, self Hello, check func(Hello) error) (*Result, error) {
	d := net.Dialer{Timeout: DialTimeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("%s nicht erreichbar: %w", addr, err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetDeadline(time.Now().Add(ioTimeout))
	msgA, st, err := cpace.Start([]byte(code), channelID, nil)
	if err != nil {
		return nil, err
	}
	if err := writeFrame(conn, msgA); err != nil {
		return nil, err
	}
	msgB, err := readFrame(conn)
	if err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, errors.New("dort antwortet kein Kopplungsdienst – vermutlich ist der Kanal-Port angegeben, nicht der Kopplungs-Port (steht in der Anzeige von `seamwalk koppeln`), oder dort läuft seamwalk 0.5.0 oder älter (dann beide Rechner aktualisieren)")
		}
		return nil, fmt.Errorf("keine Antwort: %w", err)
	}
	if len(msgB) == 1 {
		return nil, errFromReply(msgB[0])
	}
	key, err := st.Finish(msgB)
	if err != nil {
		return nil, fmt.Errorf("ungültige Antwort: %w", err)
	}
	toServer, toClient, toServerConfirm := deriveKeys(key)
	body, err := marshalHello(self, proofBinding(key, roleJoiner))
	if err != nil {
		return nil, err
	}
	if err := writeFrame(conn, seal(toServer, body)); err != nil {
		return nil, err
	}
	reply, err := readFrame(conn)
	if err != nil {
		return nil, fmt.Errorf("keine Bestätigung: %w", err)
	}
	if len(reply) == 0 {
		return nil, ErrWrongCode
	}
	if reply[0] == replyRejected {
		reason, err := open(toClient, reply[1:])
		if err != nil {
			return nil, ErrWrongCode
		}
		return nil, &Rejected{By: "der andere Rechner", Reason: ui.Clean(string(reason))}
	}
	if reply[0] != replyOK {
		return nil, errFromReply(reply[0])
	}
	plain, err := open(toClient, reply[1:])
	if err != nil {
		return nil, ErrWrongCode
	}
	var w helloWire
	if err := json.Unmarshal(plain, &w); err != nil || w.Name == "" || w.Fingerprint == "" {
		return nil, errors.New("unlesbare Antwort des anderen Rechners")
	}
	peer := w.Hello
	c := confirm{OK: true}
	err = w.verify(proofBinding(key, roleWaiter), self.Fingerprint, "der wartende Rechner")
	if err == nil && check != nil {
		err = check(peer)
	}
	if err != nil {
		c = confirm{Reason: err.Error()}
	}
	if c.OK && ctx.Err() != nil {
		return nil, ctx.Err() // abgebrochen: nicht mehr zustimmen, dann speichert auch der wartende Rechner nicht
	}
	cb, _ := json.Marshal(c)
	if err := writeFrame(conn, seal(toServerConfirm, cb)); err != nil {
		return nil, fmt.Errorf("Kopplung abgebrochen: %w", err)
	}
	if !c.OK {
		return nil, &Rejected{Reason: c.Reason}
	}
	ack, err := readFrame(conn)
	if err != nil {
		return nil, fmt.Errorf("keine Bestätigung: %w", err)
	}
	if len(ack) != 1 || ack[0] != replyOK {
		if len(ack) == 1 {
			return nil, errFromReply(ack[0])
		}
		return nil, errors.New("unlesbare Antwort des anderen Rechners")
	}
	host, _, _ := net.SplitHostPort(addr)
	return &Result{Peer: peer, RemoteAddr: host}, nil
}

func errFromReply(b byte) error {
	switch b {
	case replyExpired:
		return ErrExpired
	case replyLocked:
		return ErrLocked
	case replyUsed:
		return ErrUsed
	}
	return ErrWrongCode
}

func deriveKeys(key []byte) (toServer, toClient, toServerConfirm []byte) {
	r := hkdf.New(sha256.New, key, nil, []byte("seamwalk koppeln schluessel"))
	toServer = make([]byte, 32)
	toClient = make([]byte, 32)
	toServerConfirm = make([]byte, 32)
	io.ReadFull(r, toServer)
	io.ReadFull(r, toClient)
	io.ReadFull(r, toServerConfirm)
	return
}

// Jeder Schlüssel versiegelt genau eine Nachricht, deshalb genügt eine feste Nonce.
func seal(key, plain []byte) []byte {
	a := aead(key)
	return a.Seal(nil, make([]byte, a.NonceSize()), plain, nil)
}

func open(key, sealed []byte) ([]byte, error) {
	a := aead(key)
	return a.Open(nil, make([]byte, a.NonceSize()), sealed, nil)
}

func aead(key []byte) cipher.AEAD {
	b, _ := aes.NewCipher(key)
	g, _ := cipher.NewGCM(b)
	return g
}

func writeFrame(w io.Writer, b []byte) error {
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(b)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(b)
	return err
}

func readFrame(r io.Reader) ([]byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n > maxFrame {
		return nil, fmt.Errorf("kein seamwalk-Rechner (unbekanntes Protokoll, %d Bytes angekündigt)", n)
	}
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}
