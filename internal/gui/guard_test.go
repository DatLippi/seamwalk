package gui

// Headers and time limits that shield the interface from foreign web pages in the browser and from other accounts on
// the machine: Cross-Origin-Resource-Policy on every answer, and idle connections get closed.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/config"
)

// Every answer – page, script, icon and all refusals – carries Cross-Origin-Resource-Policy same-origin and nosniff,
// otherwise a foreign web page tells from loading an <img> or <script> that seamwalk runs here.
func TestGuardHeadersOnEveryAnswer(t *testing.T) {
	_, _, ts := newTest(t)
	crossSite := map[string]string{
		"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Dest": "image",
		"Origin": "https://foreign.example", "Referer": "https://foreign.example/",
	}
	cases := []struct {
		name, method, path string
		hdr                map[string]string
	}{
		{"page", "GET", "/", crossSite},
		{"script", "GET", "/app.js", crossSite},
		{"icon", "GET", "/icon.svg", crossSite},
		{"missing", "GET", "/does-not-exist", crossSite},
		{"state without session", "GET", "/api/state", crossSite},
		{"old ticket", "GET", "/?t=expired", crossSite},
		{"ticket without proof", "POST", "/api/ticket", crossSite},
		{"wrong host", "GET", "/icon.svg", map[string]string{"Host": "foreign.example"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := do(t, ts, c.method, c.path, nil, c.hdr)
			io.Copy(io.Discard, res.Body)
			if got := res.Header.Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
				t.Errorf("%s %s (%d): Cross-Origin-Resource-Policy = %q, want same-origin", c.method, c.path, res.StatusCode, got)
			}
			if got := res.Header.Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("%s %s (%d): X-Content-Type-Options = %q, want nosniff", c.method, c.path, res.StatusCode, got)
			}
		})
	}
}

// The server that `seamwalk gui` starts has a limit for the header and for idle connections.
func TestHTTPServerHasTimeouts(t *testing.T) {
	srv := New(&fake{cfg: config.Default("machine-a"), follow: make(chan State, 4)}, testToken, "127.0.0.1:1", t.TempDir())
	hs := srv.HTTPServer()
	if hs.ReadHeaderTimeout <= 0 || hs.ReadHeaderTimeout > time.Minute {
		t.Errorf("ReadHeaderTimeout = %v, want above 0 and at most one minute", hs.ReadHeaderTimeout)
	}
	if hs.IdleTimeout <= 0 || hs.IdleTimeout > 5*time.Minute {
		t.Errorf("IdleTimeout = %v, want above 0 and at most five minutes", hs.IdleTimeout)
	}
	if hs.ReadTimeout != 0 || hs.WriteTimeout != 0 {
		t.Errorf("ReadTimeout %v / WriteTimeout %v would cut off uploads and the event stream", hs.ReadTimeout, hs.WriteTimeout)
	}
}

// The server closes a connection that stays open and idle after a refused request after the idle limit; one that sends
// nothing at all after the header limit. The limits are short here; the read deadline is only the upper bound for the
// failure case, on success Read returns as soon as the server closes.
func TestHTTPServerClosesIdleConnections(t *testing.T) {
	const short = 100 * time.Millisecond
	const failAfter = 5 * time.Second
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	srv := New(&fake{cfg: config.Default("machine-a"), follow: make(chan State, 4)}, testToken, addr, t.TempDir())
	hs := srv.httpServer(short, short)
	go hs.Serve(ln)
	t.Cleanup(func() { hs.Shutdown(context.Background()) })

	closedByServer := func(t *testing.T, c net.Conn, br *bufio.Reader) {
		t.Helper()
		c.SetReadDeadline(time.Now().Add(failAfter))
		_, err := br.ReadByte()
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() || errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("connection still open after %v: the server does not close idle connections", failAfter)
		}
		if err == nil {
			t.Fatal("unexpected data from the server")
		}
	}

	t.Run("after refused request", func(t *testing.T) {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		fmt.Fprintf(c, "GET /api/state HTTP/1.1\r\nHost: %s\r\n\r\n", addr)
		br := bufio.NewReader(c)
		res, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden || res.Close {
			t.Fatalf("want 403 on an open keep-alive connection, got %d (Close=%v)", res.StatusCode, res.Close)
		}
		closedByServer(t, c, br)
	})
	t.Run("without request", func(t *testing.T) {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		closedByServer(t, c, bufio.NewReader(c))
	})
}
