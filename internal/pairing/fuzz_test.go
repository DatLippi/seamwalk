package pairing

// Fuzz-Ziele für die Nachrichten der Kopplung ohne Netzwerk: das Rahmenformat (readFrame) und der ganze Ablauf des
// wartenden Rechners (serveOne) über eine Leitung im Speicher (net.Pipe), mit fremden Bytes an jeder Stelle. Ohne
// -fuzz laufen sie nur mit dem Saat-Korpus. Länger laufen lassen:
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

// FuzzReadFrame: readFrame übersteht beliebige Bytes, liefert nie mehr als maxFrame Bytes, und was es liest, kommt
// über writeFrame gleich zurück.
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
			t.Fatalf("Rahmen mit %d Bytes", len(b))
		}
		var w bytes.Buffer
		if err := writeFrame(&w, b); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(w.Bytes(), data[:4+len(b)]) {
			t.Fatal("hin und zurück verändert")
		}
	})
}

// Arten des Beitretenden in FuzzServeOne (Bits von mode).
const (
	fuzzKnowsCode = 1 << iota // kennt den Code: echter CPace-Austausch, versiegelt mit dem richtigen Schlüssel
	fuzzSigns                 // füllt Zertifikat, Fingerabdruck und Besitznachweis von helloB ins fremde Hello
	fuzzOwnPrint              // behält dabei den Fingerabdruck aus dem fremden Hello
	fuzzCheck                 // der wartende Rechner prüft Name und Seite wie der Dienst
)

const fuzzCode = "481207"

// FuzzServeOne spielt den wartenden Rechner gegen einen Beitretenden, dessen Nachrichten aus dem Fuzzer kommen:
// erste Nachricht (msgA), Hello und Bestätigung. Ohne Code sind es rohe Bytes; mit Code versiegelt der Beitretende das
// fremde Hello und die fremde Bestätigung richtig, sodass auch JSON, Besitznachweis und Prüfung fremde Werte sehen.
// Gekoppelt wird nur mit Code, gültigem Nachweis von helloB und einer Bestätigung mit ok; der Zustand der Sitzung bleibt
// in seinen Grenzen.
func FuzzServeOne(f *testing.F) {
	hb, _ := json.Marshal(helloWire{Hello: bare(helloB)})
	ok, _ := json.Marshal(confirm{OK: true})
	no, _ := json.Marshal(confirm{Reason: "\x1b[2Jnein"})
	f.Add([]byte{}, hb, ok, uint8(fuzzKnowsCode|fuzzSigns))
	f.Add([]byte{}, hb, no, uint8(fuzzKnowsCode|fuzzSigns|fuzzCheck))
	f.Add([]byte{}, []byte(`{"name":"rechner-b","fingerabdruck":"aa","port":0,"seite":"quer"}`), ok, uint8(fuzzKnowsCode|fuzzSigns|fuzzCheck|fuzzOwnPrint))
	f.Add([]byte{}, []byte(`{"name":"Rechner B","port":4243,"seite":"links","platz":true}`), ok, uint8(fuzzKnowsCode|fuzzSigns|fuzzCheck))
	f.Add([]byte{}, hb, ok, uint8(fuzzKnowsCode))
	f.Add([]byte{}, []byte("kein json"), []byte("{"), uint8(fuzzKnowsCode))
	f.Add(make([]byte, 32), hb, ok, uint8(0))
	f.Add([]byte("\xff\xff\xff\xff"), []byte{}, []byte{}, uint8(0))
	f.Fuzz(func(t *testing.T, msgA, hello, conf []byte, mode uint8) { serveFuzzed(t, msgA, hello, conf, mode) })
}

// Der Ablauf von FuzzServeOne trägt: Mit Code, Nachweis und Zustimmung koppelt er, sonst nicht.
func TestServeFuzzedHarnessPairs(t *testing.T) {
	hb, _ := json.Marshal(helloWire{Hello: bare(helloB)})
	ok, _ := json.Marshal(confirm{OK: true})
	if res := serveFuzzed(t, nil, hb, ok, fuzzKnowsCode|fuzzSigns|fuzzCheck); res == nil {
		t.Fatal("ehrlicher Beitretender nicht gekoppelt")
	}
	if res := serveFuzzed(t, nil, hb, ok, fuzzKnowsCode); res != nil {
		t.Fatal("gekoppelt ohne Nachweis")
	}
}

// serveFuzzed ist ein Lauf von FuzzServeOne; liefert das Ergebnis des wartenden Rechners.
func serveFuzzed(t *testing.T, msgA, hello, conf []byte, mode uint8) *Result {
	s := NewSessionWithCode(fuzzCode, nil)
	var check func(Hello) error
	if mode&fuzzCheck != 0 {
		check = func(h Hello) error {
			if !trust.ValidName(h.Name) {
				return errors.New("ungültiger Name")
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
		go io.Copy(io.Discard, client) // Antworten abholen, sonst wartet net.Pipe
		for _, m := range [][]byte{msgA, hello, conf} {
			if writeFrame(client, m) != nil {
				break
			}
		}
	} else {
		confirmOK = joinFuzzed(client, hello, conf, mode)
	}
	client.Close() // der wartende Rechner wartet sonst bis zur Frist auf eine Nachricht, die nicht mehr kommt
	o := <-done

	if o.res != nil {
		if mode&fuzzKnowsCode == 0 || mode&fuzzSigns == 0 || !confirmOK {
			t.Fatalf("gekoppelt ohne Code, Nachweis oder Zustimmung (mode %d)", mode)
		}
		if o.res.Peer.Fingerprint != helloB.Fingerprint {
			t.Fatalf("gekoppelt mit fremdem Fingerabdruck %q", o.res.Peer.Fingerprint)
		}
		if o.res.Peer.Name == "" || o.res.Peer.Port < 1 || o.res.Peer.Port > 65535 {
			t.Fatalf("gekoppelt mit %+v", o.res.Peer)
		}
		if check != nil && check(o.res.Peer) != nil {
			t.Fatal("gekoppelt trotz Ablehnung der Prüfung")
		}
		if s.State() != Paired {
			t.Fatalf("Zustand %v nach Kopplung", s.State())
		}
	} else if s.State() == Paired {
		t.Fatal("Sitzung gekoppelt ohne Ergebnis")
	}
	if s.Failures() > MaxFailures {
		t.Fatalf("%d Fehlversuche", s.Failures())
	}
	var rj *Rejected
	if errors.As(o.err, &rj) && rj.Error() == "" {
		t.Fatal("Ablehnung ohne Text")
	}
	return o.res
}

// joinFuzzed ist der Beitretende mit dem richtigen Code. Er versiegelt hello (bei fuzzSigns ergänzt um einen echten
// Besitznachweis von helloB) und, wenn der wartende Rechner zustimmt, conf. Liefert, ob conf eine Zustimmung ist.
func joinFuzzed(conn net.Conn, hello, conf []byte, mode uint8) bool {
	msgA, st, err := cpace.Start([]byte(fuzzCode), channelID, nil)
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
		json.Unmarshal(hello, &w) // was nicht passt, bleibt leer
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
	readFrame(conn) // Quittung
	var c confirm
	return json.Unmarshal(conf, &c) == nil && c.OK
}
