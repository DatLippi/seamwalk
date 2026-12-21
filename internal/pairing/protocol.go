package pairing

import (
	"bytes"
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

// Hello is what both sides exchange after the key exchange.
type Hello struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	Port        int    `json:"port"`
	// Side is sent only by the joiner: where the waiter stands from the joiner's point of view.
	Side string `json:"side,omitempty"`
	// Seat: this machine is the seat machine (where one sits).
	Seat bool `json:"seat,omitempty"`
	// Cert is the own certificate with its key, only in the own hello: with it this machine proves possession of the
	// key to Fingerprint. It does not go over the network; without Cert the proof is missing, and the other side
	// refuses (that is how a version before the proof behaves).
	Cert *tls.Certificate `json:"-"`
}

// helloWire is the hello on the line: with it the certificate (DER) and the signature over a value from the CPace
// key of this attempt. Older peers send neither and do not read them.
type helloWire struct {
	Hello
	CertDER []byte `json:"certificate,omitempty"`
	Proof   []byte `json:"proof,omitempty"`
}

// Roles in the proof of key: each side signs its own value, so no proof fits the other direction.
const (
	roleJoiner = "joiner"
	roleWaiter = "waiter"
)

// proofBinding derives from the CPace key the value a side signs. It is valid only for this attempt: whoever passes
// on a foreign proof has a different key.
func proofBinding(key []byte, role string) []byte {
	r := hkdf.New(sha256.New, key, nil, []byte("seamwalk pair proof "+role))
	b := make([]byte, 32)
	io.ReadFull(r, b)
	return b
}

// proofMessage is what a side signs.
func proofMessage(binding []byte) []byte {
	return append([]byte("seamwalk pair proof/1\n"), binding...)
}

// marshalHello packs the own hello with its proof of key (without Cert without proof).
func marshalHello(h Hello, binding []byte) ([]byte, error) {
	w := helloWire{Hello: h}
	if h.Cert != nil && len(h.Cert.Certificate) > 0 {
		signer, ok := h.Cert.PrivateKey.(crypto.Signer)
		if !ok {
			return nil, errors.New("own key cannot sign")
		}
		digest := sha256.Sum256(proofMessage(binding))
		sig, err := signer.Sign(rand.Reader, digest[:], crypto.SHA256)
		if err != nil {
			return nil, fmt.Errorf("proof of key: %w", err)
		}
		w.CertDER, w.Proof = h.Cert.Certificate[0], sig
	}
	return json.Marshal(w)
}

// verify checks the peer's hello: port valid, fingerprint belongs to the certificate sent along, not the own one,
// and the signature over binding comes from the key of that certificate. who names the peer.
func (w helloWire) verify(binding []byte, own, who string) error {
	if len(w.CertDER) == 0 || len(w.Proof) == 0 {
		return fmt.Errorf("%s does not prove possession of its key – probably an older seamwalk version; update seamwalk on both machines and pair again", who)
	}
	if w.Port < 1 || w.Port > 65535 {
		return fmt.Errorf("%s names an invalid port (%d)", who, w.Port)
	}
	cert, err := x509.ParseCertificate(w.CertDER)
	if err != nil {
		return fmt.Errorf("%s sends an unreadable certificate", who)
	}
	if identity.Fingerprint(w.CertDER) != w.Fingerprint {
		return fmt.Errorf("%s names a fingerprint that does not match its certificate", who)
	}
	if w.Fingerprint == own {
		return fmt.Errorf("%s has the same certificate as this machine (copied settings folder?) – delete cert.pem and key.pem there, then pair again", who)
	}
	if err := checkProof(cert, binding, w.Proof); err != nil {
		return fmt.Errorf("%s does not prove possession of its key (signature invalid)", who)
	}
	return nil
}

func checkProof(cert *x509.Certificate, binding, sig []byte) error {
	switch cert.PublicKeyAlgorithm {
	case x509.ECDSA:
		return cert.CheckSignature(x509.ECDSAWithSHA256, proofMessage(binding), sig)
	}
	return errors.New("unknown key type")
}

// Answers of the waiter (first byte of the last frame).
const (
	replyOK      byte = 1
	replyWrong   byte = 2
	replyLocked  byte = 3
	replyExpired byte = 4
	replyUsed    byte = 5
	// replyRejected: the code is right, but the waiter refuses the joiner (name). The sealed reason follows.
	replyRejected byte = 6
)

// Rejected means: the code was right, but one side refuses the pairing (because of the name, for example). Neither
// side has stored anything, the code stays valid.
type Rejected struct {
	By     string // "" (this machine) or the name of the peer
	Reason string
}

func (r *Rejected) Error() string {
	reason := ui.Clean(r.Reason) // comes from the other machine on a refusal
	if r.By == "" {
		return "refused: " + reason
	}
	return r.By + " refuses: " + reason
}

// confirm is the joiner's last message: it has checked the waiter's answer.
type confirm struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
}

const (
	maxFrame  = 4096
	ioTimeout = 10 * time.Second
)

// firstFrameTimeout limits how long a silent connection holds its place at the pairing port.
const firstFrameTimeout = 2 * time.Second

// pendingKey is the key a sender counts under: IPv4 per address, IPv6 per /64.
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

// DialTimeout limits waiting for a machine that drops packets (firewall).
const DialTimeout = 5 * time.Second

// Probe checks whether someone at addr waits for a pairing, without using up an attempt.
func Probe(ctx context.Context, addr string) error {
	d := net.Dialer{Timeout: DialTimeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("cannot reach %s: %w", addr, err)
	}
	return conn.Close()
}

// version is the pairing protocol version. It is the last part of CI, and both sides put it into CPace's associated
// data as well (ADa of the joiner, ADb of the waiter), where the other side can read it before it derives a key.
var version = []byte("seamwalk/3")

// channelID is CPace's CI: both roles and the protocol version (draft-irtf-cfrg-cpace-21, section 10.1). seamwalk
// 0.6.0 used a CI with German role labels and „seamwalk/2“, and empty associated data; up to 0.5.0 seamwalk paired
// with filippo.io/cpace (draft-haase-cpace-01, version „seamwalk/1“), whose first message is exactly oldMsgALen
// bytes long. Both are recognized here (checkVersion), so the message names the cause instead of „wrong code“.
var channelID = cpace.LVCat([]byte("seamwalk-pair-a"), []byte("seamwalk-pair-b"), version)

const oldMsgALen = 16 + 32

// Field sizes in front of the associated data: msgA = lv_cat(sid, Ya, ADa), msgB = lv_cat(Yb, ADb).
const (
	sidSize  = 16
	elemSize = 32
)

// errOldPeer: the peer speaks the pairing of seamwalk 0.6.0 or older (no version in the associated data, or the
// 0.5.0 format).
var errOldPeer = errors.New("the other machine runs seamwalk 0.6 or older – update seamwalk on both machines, then pair again")

// adOf returns the associated data of a CPace message whose fixed fields have the given sizes (each below 128
// bytes, so its length is one byte), and whether the message has that shape. It reads only the shape; whether the
// fields are valid is checked by cpace.
func adOf(msg []byte, sizes ...int) ([]byte, bool) {
	for _, n := range sizes {
		if len(msg) < 1+n || int(msg[0]) != n {
			return nil, false
		}
		msg = msg[1+n:]
	}
	if len(msg) < 1 || msg[0] >= 0x80 || len(msg) != 1+int(msg[0]) {
		return nil, false
	}
	return msg[1:], true
}

// checkVersion checks the associated data of the other side's CPace message before any key is derived: nil if it
// is exactly this version, errOldPeer if the message has the shape of a CPace message without it (seamwalk 0.6.0
// sends empty associated data), cpace.ErrInvalid otherwise. sizes are the fixed fields in front of it (sid and Ya
// for msgA, Yb for msgB).
func checkVersion(msg []byte, sizes ...int) error {
	ad, ok := adOf(msg, sizes...)
	switch {
	case !ok:
		return cpace.ErrInvalid
	case !bytes.Equal(ad, version):
		return errOldPeer
	}
	return nil
}

// Result is a successful pairing from this machine's point of view.
type Result struct {
	Peer       Hello
	RemoteAddr string // address of the peer without port
}

// Serve takes pairing attempts on ln until one succeeds, the code expires, the session locks or ctx ends.
// onAttempt (may be nil) learns about failed guesses and refusals.
func Serve(ctx context.Context, ln net.Listener, s *Session, self Hello, onAttempt func(remote string, err error)) (*Result, error) {
	return ServeCheck(ctx, ln, s, self, nil, onAttempt)
}

// Limits for connections to the pairing port. Up to the first message connections run side by side, so a silent
// stranger holds up nobody; after it only one guesses at a time (turn).
const (
	// MaxPendingPerHost: simultaneous connections per sender (IPv4 address, IPv6 per /64).
	MaxPendingPerHost = 8
	// MaxPending: simultaneous connections in total.
	MaxPending = 64
	// maxNoiseReports: reports about connections that guessed no code (silent, garbage, other protocol), per
	// session; at most one per sender. With at most MaxFailures failed guesses, MaxRejections refusals and one report
	// at the end, the list of attempts (terminal, interface) stays short.
	maxNoiseReports = 8
)

// noGuess is the error of a connection that guessed no code. It costs no failed guess and is reported only once per
// sender.
type noGuess struct{ err error }

func (e *noGuess) Error() string { return e.err.Error() }
func (e *noGuess) Unwrap() error { return e.err }

// ServeCheck is Serve with a check: check (may be nil) sees the joiner's hello after the code and the possession of
// its key are proven, and can refuse. Nothing is stored until both sides agree: the joiner in turn checks this
// machine's hello and confirms; only then is the code used up. A refusal uses up neither the code nor a failed guess,
// but counts toward MaxRejections. If ctx ends, a running attempt ends too; before the joiner's confirmation neither
// side stores (if it cancels only after sending its confirmation, this machine may have stored already). Once
// ServeCheck returns, no attempt runs any more and onAttempt is no longer called.
func ServeCheck(parent context.Context, ln net.Listener, s *Session, self Hello, check func(Hello) error, onAttempt func(remote string, err error)) (*Result, error) {
	ctx, cancel := context.WithCancel(parent)
	sv := &serveRun{s: s, self: self, check: check, onAttempt: onAttempt, end: cancel,
		turn: make(chan struct{}, 1), pending: map[string]int{}, noisy: map[string]bool{}}
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	expiry := time.AfterFunc(time.Until(s.Expires()), func() { ln.Close() }) // expiry: Accept returns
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
	ln.Close() // after success too: otherwise the port stays taken until Go cleans up the listener (second pairing from the interface)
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

// serveRun is the state of one ServeCheck run.
type serveRun struct {
	s         *Session
	self      Hello
	check     func(Hello) error
	onAttempt func(remote string, err error)
	end       context.CancelFunc // ends the run (success, final state)
	turn      chan struct{}      // whoever holds it is guessing right now
	wg        sync.WaitGroup

	mu           sync.Mutex
	res          *Result
	pending      map[string]int // open connections per sender
	pendingTotal int
	noisy        map[string]bool // senders whose connection without a guess has already been reported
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

// report reports an attempt to onAttempt, one after the other; connections without a guess only once per sender and
// at most maxNoiseReports times.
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
	stop := context.AfterFunc(ctx, func() { conn.Close() }) // cancelling also ends a running attempt
	defer stop()
	remote := conn.RemoteAddr().String()
	// The joiner sends the first message at once; whoever stays silent only takes its own place.
	conn.SetDeadline(time.Now().Add(firstFrameTimeout))
	msgA, err := readFrame(conn)
	if errors.Is(err, io.EOF) {
		return // probe
	}
	if err != nil {
		if ctx.Err() == nil {
			sv.report(remote, &noGuess{fmt.Errorf("pairing broke off: %w", err)})
		}
		return
	}
	// Guesses run one after the other, so nobody can guess the code several times at once.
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
		return // cancelled or already ended: no attempt any more that someone would need to see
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
	// An older seamwalk gets no answer it could use: the connection closes without msgB, and no guess is counted.
	err = checkVersion(msgA, sidSize, elemSize)
	if len(msgA) == oldMsgALen || errors.Is(err, errOldPeer) {
		return nil, &noGuess{errOldPeer}
	}
	var msgB, key []byte
	if err == nil {
		msgB, key, err = cpace.Exchange([]byte(code), channelID, msgA, version)
	}
	if err != nil {
		// Without a valid first message no key comes about: whoever sends garbage guesses no code and uses up no
		// failed guess.
		return nil, &noGuess{fmt.Errorf("invalid message: %w", err)}
	}
	if err := writeFrame(conn, msgB); err != nil {
		// The answer did not arrive (RST right after the first message, for example): without it the other side
		// cannot check the code, so it has not guessed.
		return nil, &noGuess{fmt.Errorf("pairing broke off: %w", err)}
	}
	sealedB, err := readFrame(conn)
	if err != nil {
		// Whoever breaks off after the exchange has used up an attempt.
		s.Finish(false)
		return nil, fmt.Errorf("pairing broke off: %w", err)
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
	// The code is proven. From here on nothing counts as a failed guess any more, but a refusal counts toward
	// MaxRejections.
	err = w.verify(proofBinding(key, roleJoiner), self.Fingerprint, "the joining machine")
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
		return nil, fmt.Errorf("pairing broke off: %w", err)
	}
	sealedC, err := readFrame(conn)
	if err != nil {
		return nil, fmt.Errorf("no confirmation from %s: %w", peer.Name, err)
	}
	var c confirm
	plain, err = open(toServerConfirm, sealedC)
	if err == nil {
		err = json.Unmarshal(plain, &c)
	}
	if err != nil {
		return nil, fmt.Errorf("unreadable confirmation from %s", peer.Name)
	}
	if !c.OK {
		s.Reject()
		return nil, &Rejected{By: peer.Name, Reason: ui.Clean(c.Reason)}
	}
	if err := ctx.Err(); err != nil {
		return nil, err // cancelled: no longer agree, the joiner gets no receipt
	}
	if st := s.Finish(true); st != Paired {
		writeFrame(conn, []byte{replyFor(stateErr(st))})
		return nil, stateErr(st)
	}
	if err := writeFrame(conn, []byte{replyOK}); err != nil {
		return nil, fmt.Errorf("pairing broke off: %w", err)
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

// Join pairs with the waiter at addr (host:port).
func Join(ctx context.Context, addr, code string, self Hello) (*Result, error) {
	return JoinCheck(ctx, addr, code, self, nil)
}

// JoinCheck is Join with a check of the waiter (check may be nil). There is a result only when both sides have
// agreed; then the waiter stores too. If ctx ends before the agreement, this machine no longer agrees.
func JoinCheck(ctx context.Context, addr, code string, self Hello, check func(Hello) error) (*Result, error) {
	d := net.Dialer{Timeout: DialTimeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("cannot reach %s: %w", addr, err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetDeadline(time.Now().Add(ioTimeout))
	msgA, st, err := cpace.Start([]byte(code), channelID, version)
	if err != nil {
		return nil, err
	}
	if err := writeFrame(conn, msgA); err != nil {
		return nil, err
	}
	msgB, err := readFrame(conn)
	if err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, errors.New("no pairing service answers there – probably the channel port was given, not the pairing port (it is in the display of `seamwalk pair`), or seamwalk 0.6 or older runs there (then update both machines)")
		}
		return nil, fmt.Errorf("no answer: %w", err)
	}
	if len(msgB) == 1 {
		return nil, errFromReply(msgB[0])
	}
	// Before the sealed hello: an older waiter learns nothing about this machine.
	if err := checkVersion(msgB, elemSize); errors.Is(err, errOldPeer) {
		return nil, err
	} else if err != nil {
		return nil, fmt.Errorf("invalid answer: %w", err)
	}
	key, err := st.Finish(msgB)
	if err != nil {
		return nil, fmt.Errorf("invalid answer: %w", err)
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
		return nil, fmt.Errorf("no confirmation: %w", err)
	}
	if len(reply) == 0 {
		return nil, ErrWrongCode
	}
	if reply[0] == replyRejected {
		reason, err := open(toClient, reply[1:])
		if err != nil {
			return nil, ErrWrongCode
		}
		return nil, &Rejected{By: "the other machine", Reason: ui.Clean(string(reason))}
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
		return nil, errors.New("unreadable answer from the other machine")
	}
	peer := w.Hello
	c := confirm{OK: true}
	err = w.verify(proofBinding(key, roleWaiter), self.Fingerprint, "the waiting machine")
	if err == nil && check != nil {
		err = check(peer)
	}
	if err != nil {
		c = confirm{Reason: err.Error()}
	}
	if c.OK && ctx.Err() != nil {
		return nil, ctx.Err() // cancelled: no longer agree, then the waiter does not store either
	}
	cb, _ := json.Marshal(c)
	if err := writeFrame(conn, seal(toServerConfirm, cb)); err != nil {
		return nil, fmt.Errorf("pairing broke off: %w", err)
	}
	if !c.OK {
		return nil, &Rejected{Reason: c.Reason}
	}
	ack, err := readFrame(conn)
	if err != nil {
		return nil, fmt.Errorf("no confirmation: %w", err)
	}
	if len(ack) != 1 || ack[0] != replyOK {
		if len(ack) == 1 {
			return nil, errFromReply(ack[0])
		}
		return nil, errors.New("unreadable answer from the other machine")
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
	r := hkdf.New(sha256.New, key, nil, []byte("seamwalk pair keys"))
	toServer = make([]byte, 32)
	toClient = make([]byte, 32)
	toServerConfirm = make([]byte, 32)
	io.ReadFull(r, toServer)
	io.ReadFull(r, toClient)
	io.ReadFull(r, toServerConfirm)
	return
}

// Every key seals exactly one message, so a fixed nonce is enough.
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
		return nil, fmt.Errorf("not a seamwalk machine (unknown protocol, %d bytes announced)", n)
	}
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}
