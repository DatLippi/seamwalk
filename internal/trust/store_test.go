package trust

import (
	"errors"
	"strings"
	"testing"
)

func fp(b string) string { return strings.TrimSuffix(strings.Repeat(b+":", 32), ":") }

// Ein zweiter Rechner unter einem vergebenen Namen verdrängt den ersten nicht.
func TestNameTakenKeepsFirst(t *testing.T) {
	s := Memory()
	if err := s.Add(Peer{Name: "laptop", Fingerprint: fp("aa")}); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(Peer{Name: "laptop", Fingerprint: fp("bb")}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("zweiter laptop: %v", err)
	}
	if p, _ := s.Get("laptop"); p.Fingerprint != fp("aa") {
		t.Fatal("erster Rechner verdrängt")
	}
	// Derselbe Rechner darf neu koppeln und den Namen wechseln.
	if err := s.Add(Peer{Name: "laptop", Fingerprint: fp("aa"), Addr: "198.51.100.7"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(Peer{Name: "buero", Fingerprint: fp("aa")}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("laptop"); ok || len(s.List()) != 1 {
		t.Fatalf("Umbenennung: %+v", s.List())
	}
}

func TestPeerNameChecked(t *testing.T) {
	for _, n := range []string{"", "a b", "../x", "Laptop", "-x", "x-", strings.Repeat("a", 64)} {
		if err := Memory().Add(Peer{Name: n, Fingerprint: fp("aa")}); err == nil {
			t.Errorf("Name %q angenommen", n)
		}
	}
}
