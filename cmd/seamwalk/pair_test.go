package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/pairing"
	"github.com/datlippi/seamwalk/internal/trust"
)

func fpx(b string) string { return strings.TrimSuffix(strings.Repeat(b+":", 32), ":") }

// The hub a has b on its left. A third machine c that would also land left of a (it proposes "right" and so stands
// left of a) is refused – with the flag that fits.
func TestWaitingSideRefusesTakenSide(t *testing.T) {
	st := trust.Memory()
	if err := st.Add(trust.Peer{Name: "b", Fingerprint: fpx("bb"), Addr: "10.0.0.2", Side: trust.Left}); err != nil {
		t.Fatal(err)
	}
	e := &env{cfg: config.Default("a"), store: st}
	check := pairCheck(e, false)
	err := check(pairing.Hello{Name: "c", Fingerprint: fpx("cc"), Side: string(trust.Right)}) // c: "a stands right of me"
	if err == nil || !strings.Contains(err.Error(), "on a, b already stands left") || !strings.Contains(err.Error(), "--side") {
		t.Fatalf("clash not refused: %v", err)
	}
	// Free side: a stands on top of c, so c stands below a.
	if err := check(pairing.Hello{Name: "c", Fingerprint: fpx("cc"), Side: string(trust.Top)}); err != nil {
		t.Fatalf("free side refused: %v", err)
	}
	// The machine b itself may pair again (--replace / the same name on the same side).
	if err := check(pairing.Hello{Name: "b", Fingerprint: fpx("bb"), Side: string(trust.Right)}); err != nil {
		t.Fatalf("b refused against itself: %v", err)
	}
	// The joining side (a hello without a side) is not asked for a side.
	if err := check(pairing.Hello{Name: "c", Fingerprint: fpx("cc")}); err != nil {
		t.Fatalf("hello without a side: %v", err)
	}
}

// In Tailscale mode seamwalk never listens on all interfaces, even when Tailscale returns no address.
func TestListenHostNeverFallsBackToAll(t *testing.T) {
	old := tailscaleIP
	t.Cleanup(func() { tailscaleIP = old })
	cfg := config.Default("machine-a")
	cfg.Net = config.NetTailscale
	for _, tc := range []struct {
		out string
		err error
	}{{"", errors.New("tailscale: not running")}, {"", nil}, {"broken\n", nil}, {"fd7a::1\n", nil}} {
		tailscaleIP = func() ([]byte, error) { return []byte(tc.out), tc.err }
		if h, err := listenHost(cfg); err == nil {
			t.Fatalf("output %q/%v: listens on %q instead of refusing", tc.out, tc.err, h)
		}
	}
	tailscaleIP = func() ([]byte, error) { return []byte("100.64.0.7\n"), nil }
	if h, err := listenHost(cfg); err != nil || h != "100.64.0.7" {
		t.Fatalf("tailnet address: %q, %v", h, err)
	}
	cfg.Net = config.NetLAN
	if h, err := listenHost(cfg); err != nil || h != "" {
		t.Fatalf("LAN: %q, %v", h, err)
	}
}

// O422: a newly installed machine with a known name is refused without replace. In the terminal the message names the
// command, in the interface the switch; with replace it goes through. The page reads the message by its wording.
func TestNameClashHintFitsTheSurface(t *testing.T) {
	st := trust.Memory()
	if err := st.Add(trust.Peer{Name: "b", Fingerprint: fpx("bb"), Addr: "10.0.0.2", Side: trust.Left}); err != nil {
		t.Fatal(err)
	}
	fresh := pairing.Hello{Name: "b", Fingerprint: fpx("b2")}
	e := &env{cfg: config.Default("a"), store: st}
	if err := pairCheck(e, false)(fresh); err == nil || !strings.Contains(err.Error(), "seamwalk pair --replace") || !strings.Contains(err.Error(), `another machine named "b" is already paired`) {
		t.Fatalf("Terminal: %v", err)
	}
	e.gui = true
	err := pairCheck(e, false)(fresh)
	if err == nil || strings.Contains(err.Error(), "seamwalk pair") || !strings.Contains(err.Error(), `"Replace"`) || !strings.Contains(err.Error(), `another machine named "b" is already paired`) {
		t.Fatalf("interface: %v", err)
	}
	if err := pairCheck(e, true)(fresh); err != nil {
		t.Fatalf("refused with replace: %v", err)
	}
}
