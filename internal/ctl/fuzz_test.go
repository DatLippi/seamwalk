package ctl

// Fuzz target for a request at the control socket: arbitrary bytes to serveConn over a connection in memory. Without
// -fuzz it runs only with the seed corpus. To run it longer:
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

// memConn is a connection in memory: reads in, writes to out.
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

// FuzzServeConn: serveConn survives arbitrary bytes. Every answer line is a valid Response; the handler sees exactly
// the request of the first line (or none at all if it is unreadable), and an error of the handler arrives as an
// error.
func FuzzServeConn(f *testing.F) {
	for _, s := range []string{
		`{"command":"status"}` + "\n",
		`{"command":"edge","args":["locked","machine-b"]}` + "\n",
		`{"command":"send","args":["/etc/passwd"],"to":"machine-b"}` + "\n",
		`{"command":"map","args":["{\"machine-a\":{\"x\":0,\"y\":0}}","[\"machine-a\"]"]}` + "\n",
		`{"command":"error"}` + "\n",
		`{"command":"many","args":["a","b","c"]}` + "\n" + "more",
		`{"command":1}` + "\n",
		`{"command":"status"}`,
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
			case "error":
				return errors.New("error of the handler")
			case "many":
				for _, a := range req.Args {
					if err := emit(a); err != nil {
						return err
					}
				}
				return nil
			case "quiet":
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
			t.Fatalf("handler called: %v, line readable: %v (%q)", got != nil, parsed, data)
		}
		if parsed && !reflect.DeepEqual(*got, want) {
			t.Fatalf("handler saw %+v instead of %+v", *got, want)
		}
		var resps []Response
		sc := bufio.NewScanner(bytes.NewReader(c.written()))
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			var r Response
			if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
				t.Fatalf("answer line %q is not a Response: %v", sc.Bytes(), err)
			}
			resps = append(resps, r)
		}
		switch {
		case !hasLine:
			if len(resps) != 0 {
				t.Fatalf("answer without a request line: %+v", resps)
			}
		case !parsed:
			if len(resps) != 1 || resps[0].OK || resps[0].Error == "" {
				t.Fatalf("unreadable request: %+v", resps)
			}
		case want.Cmd == "error":
			if len(resps) != 1 || resps[0].OK || resps[0].Error == "" {
				t.Fatalf("error of the handler: %+v", resps)
			}
		case want.Cmd == "many" && len(want.Args) > 0:
			if len(resps) != len(want.Args) {
				t.Fatalf("%d answers for %d values", len(resps), len(want.Args))
			}
		default:
			if len(resps) != 1 || !resps[0].OK {
				t.Fatalf("answers %+v", resps)
			}
		}
	})
}
