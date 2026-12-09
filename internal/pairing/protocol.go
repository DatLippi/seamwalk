package pairing

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"filippo.io/cpace"
	"github.com/lippistudio/seamwalk/internal/ui"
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

// firstFrameTimeout begrenzt, wie lange eine stumme Verbindung den Kopplungs-Port blockiert.
const firstFrameTimeout = 2 * time.Second

var errEmpty = errors.New("leere Verbindung")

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

var contextInfo = cpace.NewContextInfo("seamwalk-koppeln-a", "seamwalk-koppeln-b", []byte("seamwalk/1"))

// Result ist eine gelungene Kopplung aus Sicht dieses Rechners.
type Result struct {
	Peer       Hello
	RemoteAddr string // Adresse der Gegenstelle ohne Port
}

// Serve nimmt auf ln nacheinander Kopplungsversuche an, bis einer gelingt, der Code abläuft, die Sitzung sperrt
// oder ctx endet. Versuche laufen nie parallel, damit niemand den Code gleichzeitig mehrfach raten kann.
// onAttempt (darf nil sein) erfährt jeden Fehlversuch.
func Serve(ctx context.Context, ln net.Listener, s *Session, self Hello, onAttempt func(remote string, err error)) (*Result, error) {
	return ServeCheck(ctx, ln, s, self, nil, onAttempt)
}

// ServeCheck ist Serve mit einer Prüfung: check (darf nil sein) sieht das Hello des Beitretenden, nachdem der Code
// bewiesen ist, und kann ablehnen. Gespeichert wird erst, wenn beide Seiten einverstanden sind: Der Beitretende
// prüft seinerseits das Hello dieses Rechners und bestätigt; erst dann ist der Code verbraucht. Eine Ablehnung
// verbraucht weder den Code noch einen Versuch.
func ServeCheck(ctx context.Context, ln net.Listener, s *Session, self Hello, check func(Hello) error, onAttempt func(remote string, err error)) (*Result, error) {
	defer ln.Close() // auch nach Erfolg: sonst bleibt der Port belegt, bis Go den Hörer wegräumt (zweites Koppeln aus der Oberfläche)
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	go func() {
		// Ablauf: Listener schließen, damit Accept zurückkehrt.
		select {
		case <-time.After(time.Until(s.Expires())):
			ln.Close()
		case <-ctx.Done():
		}
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if st := s.State(); st != Waiting {
				return nil, stateErr(st)
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, err
		}
		res, err := serveOne(conn, s, self, check)
		conn.Close()
		if err == nil {
			return res, nil
		}
		if errors.Is(err, errEmpty) {
			continue
		}
		if onAttempt != nil {
			onAttempt(conn.RemoteAddr().String(), err)
		}
		if st := s.State(); st != Waiting {
			return nil, stateErr(st)
		}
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

func serveOne(conn net.Conn, s *Session, self Hello, check func(Hello) error) (*Result, error) {
	// Die erste Nachricht schickt der Beitretende sofort; wer schweigt, hält die Warteschlange nur kurz auf.
	conn.SetDeadline(time.Now().Add(firstFrameTimeout))
	msgA, err := readFrame(conn)
	conn.SetDeadline(time.Now().Add(ioTimeout))
	if errors.Is(err, io.EOF) {
		return nil, errEmpty
	}
	if err != nil {
		return nil, fmt.Errorf("Kopplung abgebrochen: %w", err)
	}
	code, err := s.Begin()
	if err != nil {
		writeFrame(conn, []byte{replyFor(err)})
		return nil, err
	}
	msgB, key, err := cpace.Exchange(code, contextInfo, msgA)
	if err != nil {
		s.Finish(false)
		return nil, fmt.Errorf("ungültige Nachricht: %w", err)
	}
	if err := writeFrame(conn, msgB); err != nil {
		return nil, err
	}
	sealedB, err := readFrame(conn)
	if err != nil {
		// Wer nach dem Austausch abbricht, hat einen Versuch verbraucht.
		s.Finish(false)
		return nil, fmt.Errorf("Kopplung abgebrochen: %w", err)
	}
	toServer, toClient, toServerConfirm := deriveKeys(key)
	var peer Hello
	plain, err := open(toServer, sealedB)
	if err == nil {
		err = json.Unmarshal(plain, &peer)
	}
	if err != nil || peer.Name == "" || peer.Fingerprint == "" {
		st := s.Finish(false)
		reply := replyWrong
		if st == Locked {
			reply = replyLocked
		}
		writeFrame(conn, []byte{reply})
		return nil, ErrWrongCode
	}
	// Der Code ist bewiesen. Ab hier zählt nichts mehr als Fehlversuch.
	if check != nil {
		if err := check(peer); err != nil {
			writeFrame(conn, append([]byte{replyRejected}, seal(toClient, []byte(err.Error()))...))
			return nil, &Rejected{By: "", Reason: err.Error()}
		}
	}
	body, _ := json.Marshal(self)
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
		return nil, &Rejected{By: peer.Name, Reason: c.Reason}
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
// beide Seiten zugestimmt haben; dann speichert auch der wartende Rechner.
func JoinCheck(ctx context.Context, addr, code string, self Hello, check func(Hello) error) (*Result, error) {
	d := net.Dialer{Timeout: DialTimeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("%s nicht erreichbar: %w", addr, err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(ioTimeout))
	msgA, st, err := cpace.Start(code, contextInfo)
	if err != nil {
		return nil, err
	}
	if err := writeFrame(conn, msgA); err != nil {
		return nil, err
	}
	msgB, err := readFrame(conn)
	if err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, errors.New("dort antwortet kein Kopplungsdienst – vermutlich ist der Kanal-Port angegeben, nicht der Kopplungs-Port (steht in der Anzeige von `seamwalk koppeln`)")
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
	body, _ := json.Marshal(self)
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
		return nil, &Rejected{By: "der andere Rechner", Reason: string(reason)}
	}
	if reply[0] != replyOK {
		return nil, errFromReply(reply[0])
	}
	plain, err := open(toClient, reply[1:])
	if err != nil {
		return nil, ErrWrongCode
	}
	var peer Hello
	if err := json.Unmarshal(plain, &peer); err != nil || peer.Name == "" || peer.Fingerprint == "" {
		return nil, errors.New("unlesbare Antwort des anderen Rechners")
	}
	c := confirm{OK: true}
	if check != nil {
		if err := check(peer); err != nil {
			c = confirm{Reason: err.Error()}
		}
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
