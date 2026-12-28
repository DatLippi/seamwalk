package main

// Pairing without foreign fingerprints and without the code on the command line (security audit 2026-12-20, S11, S12).

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/node"
	"github.com/datlippi/seamwalk/internal/pairing"
	"github.com/datlippi/seamwalk/internal/trust"
)

// S12: whoever knows the code but not the key to a fingerprint cannot get that fingerprint registered: neither under
// a new name (it would move the entry of machine-c), nor under the name machine-c (it would change its side and
// address), nor in broken form (only one side would have stored it). The waiting machine refuses, stores nothing,
// and the code stays valid.
func TestPairingRefusesFingerprintWithoutKey(t *testing.T) {
	const code = "481207"
	for name, h := range map[string]pairing.Hello{
		"new name":        {Name: "guest", Fingerprint: fpx("cc"), Port: 9, Side: string(trust.Top), Seat: true},
		"neighbor's name": {Name: "machine-c", Fingerprint: fpx("cc"), Port: 9, Side: string(trust.Bottom)},
		"broken":          {Name: "guest", Fingerprint: "xx", Port: 9, Side: string(trust.Top)},
	} {
		t.Run(name, func(t *testing.T) {
			st := trust.Memory()
			c := trust.Peer{Name: "machine-c", Fingerprint: fpx("cc"), Addr: "192.0.2.3", Port: 4243,
				Side: trust.Left, SideThere: trust.Bottom, SideSet: 1}
			if err := st.Add(c); err != nil {
				t.Fatal(err)
			}
			e := &env{cfg: config.Default("machine-a"), store: st}
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := pairing.NewSessionWithCode(code, nil)
			done := make(chan error, 1)
			go func() {
				self := pairing.Hello{Name: "machine-a", Fingerprint: fpx("aa"), Port: 4243}
				res, err := pairing.ServeCheck(ctx, ln, s, self, pairCheck(e, false), nil)
				if err == nil {
					side, _ := trust.ParseSide(res.Peer.Side)
					err = storePeer(e, node.PeerFromPairing(res.Peer, res.RemoteAddr, side.Opposite()), false)
				}
				done <- err
			}()
			_, jerr := pairing.JoinCheck(context.Background(), ln.Addr().String(), code, h, nil)
			var rj *pairing.Rejected
			if !errors.As(jerr, &rj) {
				t.Fatalf("joining machine: %v", jerr)
			}
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatalf("waiting machine: %v", err)
			}
			if got, ok := st.Get("machine-c"); !ok || got != c {
				t.Fatalf("entry of machine-c changed: %+v (present=%v)", got, ok)
			}
			if _, ok := st.Get("guest"); ok {
				t.Fatal("guest stored")
			}
			if s.State() != pairing.Waiting {
				t.Fatalf("code used up: %v", s.State())
			}
		})
	}
}

// S11: the code never stands on the command line (every account reads /proc/<pid>/cmdline). `--code` stops at once
// with a hint at the prompt and standard input, before it contacts anyone.
func TestPairRefusesCodeOnCommandLine(t *testing.T) {
	t.Setenv("SEAMWALK_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	err := cmdPair(context.Background(), []string{"127.0.0.1:1", "--code", "481207"})
	if err == nil || !strings.Contains(err.Error(), "--code no longer exists") || !strings.Contains(err.Error(), "standard input") {
		t.Fatalf("--code: %v", err)
	}
}
