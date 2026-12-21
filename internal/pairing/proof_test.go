package pairing

// Proof of key in the hello (security audit 2026-12-20, S12): each side proves that it holds the key to its
// fingerprint. Whoever knows only the code registers no foreign fingerprint; a peer without a proof (a version from
// before the proof) gets a clear message instead of hanging.

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
)

// A joiner that names a foreign fingerprint (public, every neighbor shows it in the TLS handshake) is refused, even
// with its own valid certificate; code and failed guesses stay.
func TestHelloWithForeignFingerprintIsRefused(t *testing.T) {
	other := testHello("machine-c")
	cases := map[string]Hello{
		"foreign fingerprint":     func() Hello { h := helloB; h.Fingerprint = other.Fingerprint; return h }(),
		"the waiter's own":        func() Hello { h := helloB; h.Fingerprint, h.Cert = helloA.Fingerprint, helloA.Cert; return h }(),
		"invalid port":            func() Hello { h := helloB; h.Port = 0; return h }(),
		"not shaped like a print": func() Hello { h := helloB; h.Fingerprint = "xx"; return h }(),
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := NewSessionWithCode("481207", nil)
			got := make(chan error, 1)
			sv := serveWith(t, ctx, s, nil, func(_ string, err error) { got <- err })
			_, err := Join(context.Background(), sv.addr, "481207", h)
			var rj *Rejected
			if !errors.As(err, &rj) {
				t.Fatalf("joiner: %v", err)
			}
			if a := <-got; !errors.As(a, &rj) {
				t.Fatalf("waiter reports %v", a)
			}
			if s.State() != Waiting || s.Failures() != 0 {
				t.Fatalf("state %v, failed guesses %d", s.State(), s.Failures())
			}
			// The real machine pairs afterwards with the same code.
			if _, err := Join(context.Background(), sv.addr, "481207", helloB); err != nil {
				t.Fatalf("afterwards: %v", err)
			}
		})
	}
}

// The waiter must prove possession too; otherwise the joiner refuses, and neither stores.
func TestWaitingSideMustProveItsKey(t *testing.T) {
	forged := helloA
	forged.Fingerprint = testHello("machine-c").Fingerprint
	ln := listen(t)
	s := NewSessionWithCode("481207", nil)
	got := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go ServeCheck(ctx, ln, s, forged, nil, func(_ string, err error) { got <- err })
	_, err := Join(context.Background(), ln.Addr().String(), "481207", helloB)
	var rj *Rejected
	if !errors.As(err, &rj) || !strings.Contains(rj.Reason, "the waiting machine") {
		t.Fatalf("joiner: %v", err)
	}
	if a := <-got; !errors.As(a, &rj) || rj.By != helloB.Name {
		t.Fatalf("waiter reports %v", a)
	}
	if s.State() == Paired {
		t.Fatal("paired despite the missing proof")
	}
}

// A peer without a proof (seamwalk 0.3.3 and older sends none) gets a clear message in both directions, and both
// sides return.
func TestPeerWithoutProofGetsClearMessage(t *testing.T) {
	old := bare(helloB) // without Cert: no proof, like an older version
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	sv := serveWith(t, ctx, s, nil, nil)
	_, err := Join(context.Background(), sv.addr, "481207", old)
	var rj *Rejected
	if !errors.As(err, &rj) || !strings.Contains(rj.Reason, "older seamwalk version") {
		t.Fatalf("older joiner: %v", err)
	}

	ln := listen(t)
	s2 := NewSessionWithCode("481207", nil)
	got := make(chan error, 1)
	go ServeCheck(ctx, ln, s2, bare(helloA), nil, func(_ string, err error) { got <- err })
	_, err = Join(context.Background(), ln.Addr().String(), "481207", helloB)
	if !errors.As(err, &rj) || !strings.Contains(rj.Reason, "older seamwalk version") {
		t.Fatalf("joiner with an older waiter: %v", err)
	}
	if a := <-got; !errors.As(a, &rj) || !strings.Contains(a.Error(), "older seamwalk version") {
		t.Fatalf("older waiter sees %v", a)
	}
}

// A proof is valid only for the attempt it came from, and only for its direction.
func TestProofIsBoundToAttemptAndRole(t *testing.T) {
	key1, key2 := []byte("key-number-one-0123456789abcdef!"), []byte("key-number-two-0123456789abcdef!")
	body, err := marshalHello(helloB, proofBinding(key1, roleJoiner))
	if err != nil {
		t.Fatal(err)
	}
	var w helloWire
	if err := json.Unmarshal(body, &w); err != nil {
		t.Fatal(err)
	}
	if err := w.verify(proofBinding(key1, roleJoiner), helloA.Fingerprint, "b"); err != nil {
		t.Fatalf("real proof refused: %v", err)
	}
	if w.verify(proofBinding(key2, roleJoiner), helloA.Fingerprint, "b") == nil {
		t.Fatal("proof from another attempt accepted")
	}
	if w.verify(proofBinding(key1, roleWaiter), helloA.Fingerprint, "b") == nil {
		t.Fatal("proof of the other direction accepted")
	}
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}
