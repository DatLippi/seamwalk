package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/lippistudio/seamwalk/internal/config"
	"github.com/lippistudio/seamwalk/internal/pairing"
	"github.com/lippistudio/seamwalk/internal/trust"
)

func fpx(b string) string { return strings.TrimSuffix(strings.Repeat(b+":", 32), ":") }

// Der Nabel a hat b links. Ein dritter Rechner c, der sich auf a ebenfalls links einordnen würde (er schlägt
// „rechts“ vor und steht damit links von a), wird abgelehnt – mit dem Flag, das passt.
func TestWaitingSideRefusesTakenSide(t *testing.T) {
	st := trust.Memory()
	if err := st.Add(trust.Peer{Name: "b", Fingerprint: fpx("bb"), Addr: "10.0.0.2", Side: trust.Left}); err != nil {
		t.Fatal(err)
	}
	e := &env{cfg: config.Default("a"), store: st}
	check := pairCheck(e, false)
	err := check(pairing.Hello{Name: "c", Fingerprint: fpx("cc"), Side: string(trust.Right)}) // c: „a steht rechts von mir“
	if err == nil || !strings.Contains(err.Error(), "auf a liegt b schon links") || !strings.Contains(err.Error(), "--seite") {
		t.Fatalf("Kollision nicht abgelehnt: %v", err)
	}
	// Freie Seite: a steht oben von c, also steht c unten von a.
	if err := check(pairing.Hello{Name: "c", Fingerprint: fpx("cc"), Side: string(trust.Top)}); err != nil {
		t.Fatalf("freie Seite abgelehnt: %v", err)
	}
	// Der Rechner b selbst darf neu koppeln (--ersetzen / gleicher Name auf derselben Seite).
	if err := check(pairing.Hello{Name: "b", Fingerprint: fpx("bb"), Side: string(trust.Right)}); err != nil {
		t.Fatalf("b gegen sich selbst abgelehnt: %v", err)
	}
	// Die beitretende Seite (Hello ohne Seite) wird nicht nach einer Seite gefragt.
	if err := check(pairing.Hello{Name: "c", Fingerprint: fpx("cc")}); err != nil {
		t.Fatalf("Hello ohne Seite: %v", err)
	}
}

// Im Tailscale-Modus lauscht seamwalk nie auf allen Schnittstellen, auch wenn Tailscale keine Adresse liefert.
func TestListenHostNeverFallsBackToAll(t *testing.T) {
	old := tailscaleIP
	t.Cleanup(func() { tailscaleIP = old })
	cfg := config.Default("rechner-a")
	cfg.Net = config.NetTailscale
	for _, tc := range []struct {
		out string
		err error
	}{{"", errors.New("tailscale: not running")}, {"", nil}, {"kaputt\n", nil}, {"fd7a::1\n", nil}} {
		tailscaleIP = func() ([]byte, error) { return []byte(tc.out), tc.err }
		if h, err := listenHost(cfg); err == nil {
			t.Fatalf("Ausgabe %q/%v: lauscht auf %q statt abzulehnen", tc.out, tc.err, h)
		}
	}
	tailscaleIP = func() ([]byte, error) { return []byte("100.64.0.7\n"), nil }
	if h, err := listenHost(cfg); err != nil || h != "100.64.0.7" {
		t.Fatalf("Tailnet-Adresse: %q, %v", h, err)
	}
	cfg.Net = config.NetLAN
	if h, err := listenHost(cfg); err != nil || h != "" {
		t.Fatalf("LAN: %q, %v", h, err)
	}
}

// O422: Ein neu installierter Rechner mit bekanntem Namen wird ohne Ersetzen abgelehnt. Die Meldung nennt im Terminal
// den Befehl, in der Oberfläche den Schalter; mit Ersetzen geht es durch.
func TestNameClashHintFitsTheSurface(t *testing.T) {
	st := trust.Memory()
	if err := st.Add(trust.Peer{Name: "b", Fingerprint: fpx("bb"), Addr: "10.0.0.2", Side: trust.Left}); err != nil {
		t.Fatal(err)
	}
	fresh := pairing.Hello{Name: "b", Fingerprint: fpx("b2")}
	e := &env{cfg: config.Default("a"), store: st}
	if err := pairCheck(e, false)(fresh); err == nil || !strings.Contains(err.Error(), "seamwalk koppeln --ersetzen") {
		t.Fatalf("Terminal: %v", err)
	}
	e.gui = true
	err := pairCheck(e, false)(fresh)
	if err == nil || strings.Contains(err.Error(), "seamwalk koppeln") || !strings.Contains(err.Error(), "„Ersetzen“") {
		t.Fatalf("Oberfläche: %v", err)
	}
	if err := pairCheck(e, true)(fresh); err != nil {
		t.Fatalf("mit Ersetzen abgelehnt: %v", err)
	}
}
