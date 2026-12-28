package pairing

// Fuzz targets for the messages of the pairing without a network: the frame format (readFrame) and the whole run of
// the waiter (serveOne) over a line in memory (net.Pipe), with foreign bytes at every point. Without -fuzz they run
// only with the seed corpus. To run them longer:
//
//	go test -run '^$' -fuzz '^FuzzServeOne$' -fuzztime 10m ./internal/pairing/

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/cpace"
	"github.com/datlippi/seamwalk/internal/trust"
)

// FuzzReadFrame: readFrame survives arbitrary bytes, never returns more than maxFrame bytes, and what it reads comes
// back the same through writeFrame.
func FuzzReadFrame(f *testing.F) {
	for _, b := range [][]byte{{}, {0, 0, 0, 0}, {0, 0, 0, 1, replyOK}, {0, 0, 0x10, 1}, {0xff, 0xff, 0xff, 0xff, 1}, []byte("GET / HTTP/1.1\r\n")} {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		b, err := readFrame(bytes.NewReader(data))
		if err != nil {
			return
		}
		if len(b) > maxFrame {
			t.Fatalf("frame with %d bytes", len(b))
		}
		var w bytes.Buffer
		if err := writeFrame(&w, b); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(w.Bytes(), data[:4+len(b)]) {
			t.Fatal("changed on the round trip")
		}
	})
}

// Kinds of joiner in FuzzServeOne (bits of mode).
const (
	fuzzKnowsCode = 1 << iota // knows the code: real CPace exchange, sealed with the right key
	fuzzSigns                 // fills certificate, fingerprint and proof of key of helloB into the foreign hello
	fuzzOwnPrint              // keeps the fingerprint from the foreign hello while doing so
	fuzzCheck                 // the waiter checks name and side like the service
)

const fuzzCode = "481207"

// FuzzServeOne plays the waiter against a joiner whose messages come from the fuzzer: first message (msgA), hello
// and confirmation. Without the code they are raw bytes; with the code the joiner seals the foreign hello and the
// foreign confirmation correctly, so JSON, proof of key and check see foreign values too. A pairing happens only with
// the code, a valid proof of helloB and a confirmation with ok; the state of the session stays within its limits.
func FuzzServeOne(f *testing.F) {
	hb, _ := json.Marshal(helloWire{Hello: bare(helloB)})
	ok, _ := json.Marshal(confirm{OK: true})
	no, _ := json.Marshal(confirm{Reason: "\x1b[2Jno"})
	f.Add([]byte{}, hb, ok, uint8(fuzzKnowsCode|fuzzSigns))
	f.Add([]byte{}, hb, no, uint8(fuzzKnowsCode|fuzzSigns|fuzzCheck))
	f.Add([]byte{}, []byte(`{"name":"machine-b","fingerprint":"aa","port":0,"side":"across"}`), ok, uint8(fuzzKnowsCode|fuzzSigns|fuzzCheck|fuzzOwnPrint))
	f.Add([]byte{}, []byte(`{"name":"Machine B","port":4243,"side":"left","seat":true}`), ok, uint8(fuzzKnowsCode|fuzzSigns|fuzzCheck))
	f.Add([]byte{}, hb, ok, uint8(fuzzKnowsCode))
	f.Add([]byte{}, []byte("not json"), []byte("{"), uint8(fuzzKnowsCode))
	f.Add(make([]byte, 32), hb, ok, uint8(0))
	f.Add([]byte("\xff\xff\xff\xff"), []byte{}, []byte{}, uint8(0))
	f.Fuzz(func(t *testing.T, msgA, hello, conf []byte, mode uint8) { serveFuzzed(t, msgA, hello, conf, mode) })
}

// The run of FuzzServeOne holds up: with code, proof and agreement it pairs, otherwise not.
func TestServeFuzzedHarnessPairs(t *testing.T) {
	hb, _ := json.Marshal(helloWire{Hello: bare(helloB)})
	ok, _ := json.Marshal(confirm{OK: true})
	if res := serveFuzzed(t, nil, hb, ok, fuzzKnowsCode|fuzzSigns|fuzzCheck); res == nil {
		t.Fatal("honest joiner not paired")
	}
	if res := serveFuzzed(t, nil, hb, ok, fuzzKnowsCode); res != nil {
		t.Fatal("paired without a proof")
	}
}

// serveFuzzed is one run of FuzzServeOne; returns the waiter's result.
func serveFuzzed(t *testing.T, msgA, hello, conf []byte, mode uint8) *Result {
	s := NewSessionWithCode(fuzzCode, nil)
	var check func(Hello) error
	if mode&fuzzCheck != 0 {
		check = func(h Hello) error {
			if !trust.ValidName(h.Name) {
				return errors.New("invalid name")
			}
			if h.Side != "" {
				if _, err := trust.ParseSide(h.Side); err != nil {
					return err
				}
			}
			return nil
		}
	}
	server, client := net.Pipe()
	deadline := time.Now().Add(5 * time.Second)
	server.SetDeadline(deadline)
	client.SetDeadline(deadline)
	type out struct {
		res *Result
		err error
	}
	done := make(chan out, 1)
	go func() {
		defer server.Close()
		first, err := readFrame(server)
		if err != nil {
			done <- out{err: err}
			return
		}
		res, err := serveOne(context.Background(), server, first, s, helloA, check)
		done <- out{res, err}
	}()

	confirmOK := false
	if mode&fuzzKnowsCode == 0 {
		go io.Copy(io.Discard, client) // collect the answers, otherwise net.Pipe waits
		for _, m := range [][]byte{msgA, hello, conf} {
			if writeFrame(client, m) != nil {
				break
			}
		}
	} else {
		confirmOK = joinFuzzed(client, hello, conf, mode)
	}
	client.Close() // otherwise the waiter waits until the deadline for a message that no longer comes
	o := <-done

	if o.res != nil {
		if mode&fuzzKnowsCode == 0 || mode&fuzzSigns == 0 || !confirmOK {
			t.Fatalf("paired without code, proof or agreement (mode %d)", mode)
		}
		if o.res.Peer.Fingerprint != helloB.Fingerprint {
			t.Fatalf("paired with a foreign fingerprint %q", o.res.Peer.Fingerprint)
		}
		if o.res.Peer.Name == "" || o.res.Peer.Port < 1 || o.res.Peer.Port > 65535 {
			t.Fatalf("paired with %+v", o.res.Peer)
		}
		if check != nil && check(o.res.Peer) != nil {
			t.Fatal("paired although the check refused")
		}
		if s.State() != Paired {
			t.Fatalf("state %v after pairing", s.State())
		}
	} else if s.State() == Paired {
		t.Fatal("session paired without a result")
	}
	if s.Failures() > MaxFailures {
		t.Fatalf("%d failed guesses", s.Failures())
	}
	var rj *Rejected
	if errors.As(o.err, &rj) && rj.Error() == "" {
		t.Fatal("refusal without text")
	}
	return o.res
}

// joinFuzzed is the joiner with the right code. It seals hello (with fuzzSigns completed by a real proof of key of
// helloB) and, if the waiter agrees, conf. Returns whether conf is an agreement.
func joinFuzzed(conn net.Conn, hello, conf []byte, mode uint8) bool {
	msgA, st, err := cpace.Start([]byte(fuzzCode), channelID, version)
	if err != nil {
		return false
	}
	if writeFrame(conn, msgA) != nil {
		return false
	}
	msgB, err := readFrame(conn)
	if err != nil || len(msgB) == 1 {
		return false
	}
	key, err := st.Finish(msgB)
	if err != nil {
		return false
	}
	toServer, toClient, toServerConfirm := deriveKeys(key)
	body := hello
	if mode&fuzzSigns != 0 {
		var w helloWire
		json.Unmarshal(hello, &w) // what does not fit stays empty
		h := w.Hello
		fp := h.Fingerprint
		h.Cert = helloB.Cert
		if mode&fuzzOwnPrint == 0 {
			h.Fingerprint = helloB.Fingerprint
		} else {
			h.Fingerprint = fp
		}
		if body, err = marshalHello(h, proofBinding(key, roleJoiner)); err != nil {
			return false
		}
	}
	if writeFrame(conn, seal(toServer, body)) != nil {
		return false
	}
	reply, err := readFrame(conn)
	if err != nil || len(reply) == 0 || reply[0] != replyOK {
		return false
	}
	if _, err := open(toClient, reply[1:]); err != nil {
		return false
	}
	if writeFrame(conn, seal(toServerConfirm, conf)) != nil {
		return false
	}
	readFrame(conn) // receipt
	var c confirm
	return json.Unmarshal(conf, &c) == nil && c.OK
}
