package ctl

// Fuzz-Ziel für eine Anfrage am Steuer-Socket: beliebige Bytes an serveConn über eine Verbindung im Speicher. Ohne
// -fuzz läuft es nur mit dem Saat-Korpus. Länger laufen lassen:
//
//	go test -run '^$' -fuzz '^FuzzServeConn$' -fuzztime 10m ./internal/ctl/

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"reflect"
	"sync"
	"testing"
	"time"
)

// memConn ist eine Verbindung im Speicher: liest in, schreibt nach out.
type memConn struct {
	mu  sync.Mutex
	in  *bytes.Reader
	out bytes.Buffer
}

func (c *memConn) Read(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.in.Len() == 0 {
		return 0, io.EOF
	}
	return c.in.Read(b)
}

func (c *memConn) Write(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.out.Write(b)
}

func (c *memConn) written() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.out.Bytes()...)
}

func (c *memConn) Close() error                     { return nil }
func (c *memConn) LocalAddr() net.Addr              { return &net.UnixAddr{Name: "s.sock", Net: "unix"} }
func (c *memConn) RemoteAddr() net.Addr             { return &net.UnixAddr{Net: "unix"} }
func (c *memConn) SetDeadline(time.Time) error      { return nil }
func (c *memConn) SetReadDeadline(time.Time) error  { return nil }
func (c *memConn) SetWriteDeadline(time.Time) error { return nil }

// FuzzServeConn: serveConn übersteht beliebige Bytes. Jede Antwortzeile ist eine gültige Response; der Handler sieht
// genau die Anfrage der ersten Zeile (oder gar keine, wenn sie unlesbar ist), und ein Fehler des Handlers kommt als
// Fehler an.
func FuzzServeConn(f *testing.F) {
	for _, s := range []string{
		`{"befehl":"status"}` + "\n",
		`{"befehl":"kante","args":["gesperrt","rechner-b"]}` + "\n",
		`{"befehl":"senden","args":["/etc/passwd"],"an":"rechner-b"}` + "\n",
		`{"befehl":"karte","args":["{\"rechner-a\":{\"x\":0,\"y\":0}}","[\"rechner-a\"]"]}` + "\n",
		`{"befehl":"fehler"}` + "\n",
		`{"befehl":"viele","args":["a","b","c"]}` + "\n" + "weiter",
		`{"befehl":1}` + "\n",
		`{"befehl":"status"}`,
		"\n",
		"[]\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var got *Request
		h := func(_ context.Context, req Request, emit func(any) error) error {
			got = &req
			switch req.Cmd {
			case "fehler":
				return errors.New("Fehler des Handlers")
			case "viele":
				for _, a := range req.Args {
					if err := emit(a); err != nil {
						return err
					}
				}
				return nil
			case "still":
				return nil
			}
			return emit(req)
		}
		c := &memConn{in: bytes.NewReader(data)}
		serveConn(context.Background(), c, h, func(net.Conn) (int, bool) { return os.Getuid(), true })

		line, _, hasLine := bytes.Cut(data, []byte("\n"))
		var want Request
		parsed := hasLine && json.Unmarshal(line, &want) == nil
		if parsed != (got != nil) {
			t.Fatalf("Handler gerufen: %v, Zeile lesbar: %v (%q)", got != nil, parsed, data)
		}
		if parsed && !reflect.DeepEqual(*got, want) {
			t.Fatalf("Handler sah %+v statt %+v", *got, want)
		}
		var resps []Response
		sc := bufio.NewScanner(bytes.NewReader(c.written()))
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			var r Response
			if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
				t.Fatalf("Antwortzeile %q ist keine Response: %v", sc.Bytes(), err)
			}
			resps = append(resps, r)
		}
		switch {
		case !hasLine:
			if len(resps) != 0 {
				t.Fatalf("Antwort ohne Anfragezeile: %+v", resps)
			}
		case !parsed:
			if len(resps) != 1 || resps[0].OK || resps[0].Error == "" {
				t.Fatalf("unlesbare Anfrage: %+v", resps)
			}
		case want.Cmd == "fehler":
			if len(resps) != 1 || resps[0].OK || resps[0].Error == "" {
				t.Fatalf("Fehler des Handlers: %+v", resps)
			}
		case want.Cmd == "viele" && len(want.Args) > 0:
			if len(resps) != len(want.Args) {
				t.Fatalf("%d Antworten für %d Werte", len(resps), len(want.Args))
			}
		default:
			if len(resps) != 1 || !resps[0].OK {
				t.Fatalf("Antworten %+v", resps)
			}
		}
	})
}
