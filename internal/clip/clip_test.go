package clip

import (
	"testing"
	"time"

	"github.com/lippistudio/seamwalk/internal/desktop"
)

func item(s string) desktop.Item {
	return desktop.Item{Mime: "text/plain;charset=utf-8", Data: []byte(s)}
}

func TestLocalSendsOnce(t *testing.T) {
	s := New(20<<20, nil)
	if send, _, _ := s.Local(item("a")); !send {
		t.Fatal("neuer Inhalt nicht geschickt")
	}
	if send, r, _ := s.Local(item("a")); send || r != ReasonSame {
		t.Fatalf("gleicher Inhalt erneut: %v %q", send, r)
	}
	if send, _, _ := s.Local(item("b")); !send {
		t.Fatal("zweiter Inhalt nicht geschickt")
	}
}

func TestRemoteNotEchoed(t *testing.T) {
	s := New(20<<20, nil)
	if apply, err := s.Remote(item("von drüben")); !apply || err != nil {
		t.Fatal("empfangener Inhalt nicht angenommen")
	}
	// Der Desktop meldet die eigene Schreibaktion als Änderung.
	if send, r, _ := s.Local(item("von drüben")); send || r != ReasonEcho {
		t.Fatalf("Echo: %v %q", send, r)
	}
}

// wl-copy meldet einen eben geschriebenen Text auch als text/plain;charset=utf-8. Gleicher Inhalt, anderer Typ ist
// kein neuer Inhalt – sonst springt er einmal zurück.
func TestSameTextDifferentTypeIsEcho(t *testing.T) {
	s := New(20<<20, nil)
	s.Remote(item("x"))
	if send, _, _ := s.Local(desktop.Item{Mime: "text/plain;charset=utf-8", Data: []byte("x")}); send {
		t.Fatal("derselbe Text mit charset-Typ ging als Echo zurück")
	}
}

func TestSizeLimit(t *testing.T) {
	s := New(20<<20, nil)
	big := desktop.Item{Mime: "image/png", Data: make([]byte, 21<<20)}
	if send, _, err := s.Local(big); send || err == nil {
		t.Fatal("21 MB geschickt")
	}
	if apply, err := s.Remote(big); apply || err == nil {
		t.Fatal("21 MB angenommen")
	}
	ok := desktop.Item{Mime: "image/png", Data: make([]byte, 20<<20)}
	if send, _, err := s.Local(ok); !send || err != nil {
		t.Fatalf("genau 20 MB: %v %v", send, err)
	}
}

func TestEmptyIgnored(t *testing.T) {
	s := New(20<<20, nil)
	if send, r, _ := s.Local(item("")); send || r != ReasonEmpty {
		t.Fatal("leerer Inhalt geschickt")
	}
}

func TestEchoMemoryExpires(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := New(20<<20, func() time.Time { return now })
	s.Remote(item("alt"))
	s.Local(item("anderes"))
	now = now.Add(EchoWindow + time.Second)
	// Nach zehn Minuten darf derselbe Text als neue Kopie wieder hinaus.
	if send, _, _ := s.Local(item("alt")); !send {
		t.Fatal("alter Hash blockiert für immer")
	}
}
