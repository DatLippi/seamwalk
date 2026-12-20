package pairing

// Besitznachweis im Hello (Sicherheitsaudit 2026-12-20, S12): Jede Seite beweist, dass sie den Schlüssel zu ihrem
// Fingerabdruck hat. Wer nur den Code kennt, trägt keinen fremden Fingerabdruck ein; eine Gegenstelle ohne Nachweis
// (Version vor dem Nachweis) bekommt eine klare Meldung statt zu hängen.

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
)

// Ein Beitretender, der einen fremden Fingerabdruck nennt (öffentlich, jeder Nachbar zeigt ihn beim TLS-Handshake),
// wird abgelehnt, auch mit eigenem gültigem Zertifikat; Code und Fehlversuche bleiben.
func TestHelloWithForeignFingerprintIsRefused(t *testing.T) {
	other := testHello("rechner-c")
	cases := map[string]Hello{
		"fremder Fingerabdruck":   func() Hello { h := helloB; h.Fingerprint = other.Fingerprint; return h }(),
		"eigener des Wartenden":   func() Hello { h := helloB; h.Fingerprint, h.Cert = helloA.Fingerprint, helloA.Cert; return h }(),
		"ungültiger Port":         func() Hello { h := helloB; h.Port = 0; return h }(),
		"ohne Fingerabdruck-Form": func() Hello { h := helloB; h.Fingerprint = "xx"; return h }(),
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
				t.Fatalf("Beitretender: %v", err)
			}
			if a := <-got; !errors.As(a, &rj) {
				t.Fatalf("wartende Seite meldet %v", a)
			}
			if s.State() != Waiting || s.Failures() != 0 {
				t.Fatalf("Zustand %v, Fehlversuche %d", s.State(), s.Failures())
			}
			// Der echte Rechner koppelt danach mit demselben Code.
			if _, err := Join(context.Background(), sv.addr, "481207", helloB); err != nil {
				t.Fatalf("danach: %v", err)
			}
		})
	}
}

// Auch der wartende Rechner muss den Besitz nachweisen; der Beitretende lehnt sonst ab, und keiner speichert.
func TestWaitingSideMustProveItsKey(t *testing.T) {
	forged := helloA
	forged.Fingerprint = testHello("rechner-c").Fingerprint
	ln := listen(t)
	s := NewSessionWithCode("481207", nil)
	got := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go ServeCheck(ctx, ln, s, forged, nil, func(_ string, err error) { got <- err })
	_, err := Join(context.Background(), ln.Addr().String(), "481207", helloB)
	var rj *Rejected
	if !errors.As(err, &rj) || !strings.Contains(rj.Reason, "der wartende Rechner") {
		t.Fatalf("Beitretender: %v", err)
	}
	if a := <-got; !errors.As(a, &rj) || rj.By != helloB.Name {
		t.Fatalf("wartende Seite meldet %v", a)
	}
	if s.State() == Paired {
		t.Fatal("gekoppelt trotz fehlendem Nachweis")
	}
}

// Eine Gegenstelle ohne Nachweis (seamwalk 0.3.3 und älter schickt keinen) bekommt in beiden Richtungen eine klare
// Meldung, und beide Seiten kehren zurück.
func TestPeerWithoutProofGetsClearMessage(t *testing.T) {
	old := bare(helloB) // ohne Cert: kein Nachweis, wie eine ältere Version
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewSessionWithCode("481207", nil)
	sv := serveWith(t, ctx, s, nil, nil)
	_, err := Join(context.Background(), sv.addr, "481207", old)
	var rj *Rejected
	if !errors.As(err, &rj) || !strings.Contains(rj.Reason, "ältere seamwalk-Version") {
		t.Fatalf("älterer Beitretender: %v", err)
	}

	ln := listen(t)
	s2 := NewSessionWithCode("481207", nil)
	got := make(chan error, 1)
	go ServeCheck(ctx, ln, s2, bare(helloA), nil, func(_ string, err error) { got <- err })
	_, err = Join(context.Background(), ln.Addr().String(), "481207", helloB)
	if !errors.As(err, &rj) || !strings.Contains(rj.Reason, "ältere seamwalk-Version") {
		t.Fatalf("Beitretender bei älterem wartendem Rechner: %v", err)
	}
	if a := <-got; !errors.As(a, &rj) || !strings.Contains(a.Error(), "ältere seamwalk-Version") {
		t.Fatalf("älterer wartender Rechner sieht %v", a)
	}
}

// Ein Nachweis gilt nur für den Versuch, in dem er entstand, und nur für seine Richtung.
func TestProofIsBoundToAttemptAndRole(t *testing.T) {
	key1, key2 := []byte("schluessel-eins-0123456789abcdef"), []byte("schluessel-zwei-0123456789abcdef")
	body, err := marshalHello(helloB, proofBinding(key1, roleJoiner))
	if err != nil {
		t.Fatal(err)
	}
	var w helloWire
	if err := json.Unmarshal(body, &w); err != nil {
		t.Fatal(err)
	}
	if err := w.verify(proofBinding(key1, roleJoiner), helloA.Fingerprint, "b"); err != nil {
		t.Fatalf("echter Nachweis abgelehnt: %v", err)
	}
	if w.verify(proofBinding(key2, roleJoiner), helloA.Fingerprint, "b") == nil {
		t.Fatal("Nachweis aus einem anderen Versuch angenommen")
	}
	if w.verify(proofBinding(key1, roleWaiter), helloA.Fingerprint, "b") == nil {
		t.Fatal("Nachweis der anderen Richtung angenommen")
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
