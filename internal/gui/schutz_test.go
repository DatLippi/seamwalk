package gui

// Köpfe und Zeitgrenzen, die die Oberfläche gegen fremde Webseiten im Browser und gegen andere Konten auf der Maschine
// abschirmen: Cross-Origin-Resource-Policy auf jeder Antwort, und untätige Verbindungen werden geschlossen.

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

// Jede Antwort – Seite, Skript, Symbol und alle Absagen – trägt Cross-Origin-Resource-Policy same-origin und nosniff,
// sonst erkennt eine fremde Webseite am Laden eines <img> oder <script>, dass hier seamwalk läuft.
func TestGuardHeadersOnEveryAnswer(t *testing.T) {
	_, _, ts := newTest(t)
	crossSite := map[string]string{
		"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Dest": "image",
		"Origin": "https://fremd.example", "Referer": "https://fremd.example/",
	}
	cases := []struct {
		name, method, path string
		hdr                map[string]string
	}{
		{"Seite", "GET", "/", crossSite},
		{"Skript", "GET", "/app.js", crossSite},
		{"Symbol", "GET", "/icon.svg", crossSite},
		{"fehlt", "GET", "/gibt-es-nicht", crossSite},
		{"Status ohne Sitzung", "GET", "/api/zustand", crossSite},
		{"altes Ticket", "GET", "/?t=abgelaufen", crossSite},
		{"Ticket ohne Beleg", "POST", "/api/ticket", crossSite},
		{"falscher Host", "GET", "/icon.svg", map[string]string{"Host": "fremd.example"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := do(t, ts, c.method, c.path, nil, c.hdr)
			io.Copy(io.Discard, res.Body)
			if got := res.Header.Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
				t.Errorf("%s %s (%d): Cross-Origin-Resource-Policy = %q, erwartet same-origin", c.method, c.path, res.StatusCode, got)
			}
			if got := res.Header.Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("%s %s (%d): X-Content-Type-Options = %q, erwartet nosniff", c.method, c.path, res.StatusCode, got)
			}
		})
	}
}

// Der Server, den `seamwalk gui` startet, hat eine Grenze für den Kopf und für untätige Verbindungen.
func TestHTTPServerHasTimeouts(t *testing.T) {
	srv := New(&fake{cfg: config.Default("rechner-a"), follow: make(chan State, 4)}, testToken, "127.0.0.1:1", t.TempDir())
	hs := srv.HTTPServer()
	if hs.ReadHeaderTimeout <= 0 || hs.ReadHeaderTimeout > time.Minute {
		t.Errorf("ReadHeaderTimeout = %v, erwartet über 0 und höchstens eine Minute", hs.ReadHeaderTimeout)
	}
	if hs.IdleTimeout <= 0 || hs.IdleTimeout > 5*time.Minute {
		t.Errorf("IdleTimeout = %v, erwartet über 0 und höchstens fünf Minuten", hs.IdleTimeout)
	}
	if hs.ReadTimeout != 0 || hs.WriteTimeout != 0 {
		t.Errorf("ReadTimeout %v / WriteTimeout %v brächen Hochladen und Ereignisstrom ab", hs.ReadTimeout, hs.WriteTimeout)
	}
}

// Eine Verbindung, die nach einer abgewiesenen Anfrage untätig offen bleibt, schließt der Server nach der Leerlaufgrenze;
// eine, die gar nichts schickt, nach der Kopfgrenze. Die Grenzen sind hier kurz; die Lesefrist ist nur die Obergrenze
// für den Fehlerfall, im Erfolgsfall kehrt Read zurück, sobald der Server schließt.
func TestHTTPServerClosesIdleConnections(t *testing.T) {
	const short = 100 * time.Millisecond
	const failAfter = 5 * time.Second
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	srv := New(&fake{cfg: config.Default("rechner-a"), follow: make(chan State, 4)}, testToken, addr, t.TempDir())
	hs := srv.httpServer(short, short)
	go hs.Serve(ln)
	t.Cleanup(func() { hs.Shutdown(context.Background()) })

	closedByServer := func(t *testing.T, c net.Conn, br *bufio.Reader) {
		t.Helper()
		c.SetReadDeadline(time.Now().Add(failAfter))
		_, err := br.ReadByte()
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() || errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("Verbindung nach %v noch offen: der Server schließt untätige Verbindungen nicht", failAfter)
		}
		if err == nil {
			t.Fatal("unerwartete Daten vom Server")
		}
	}

	t.Run("nach abgewiesener Anfrage", func(t *testing.T) {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		fmt.Fprintf(c, "GET /api/zustand HTTP/1.1\r\nHost: %s\r\n\r\n", addr)
		br := bufio.NewReader(c)
		res, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden || res.Close {
			t.Fatalf("erwartet 403 auf offener Keep-alive-Verbindung, bekam %d (Close=%v)", res.StatusCode, res.Close)
		}
		closedByServer(t, c, br)
	})
	t.Run("ohne Anfrage", func(t *testing.T) {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		closedByServer(t, c, bufio.NewReader(c))
	})
}
