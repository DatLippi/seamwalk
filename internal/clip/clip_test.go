package clip

import (
	"testing"
	"time"

	"github.com/datlippi/seamwalk/internal/desktop"
)

func item(s string) desktop.Item {
	return desktop.Item{Mime: "text/plain;charset=utf-8", Data: []byte(s)}
}

func TestLocalSendsOnce(t *testing.T) {
	s := New(20<<20, nil)
	if send, _, _ := s.Local(item("a")); !send {
		t.Fatal("new content not sent")
	}
	if send, r, _ := s.Local(item("a")); send || r != ReasonSame {
		t.Fatalf("same content again: %v %q", send, r)
	}
	if send, _, _ := s.Local(item("b")); !send {
		t.Fatal("second content not sent")
	}
}

func TestRemoteNotEchoed(t *testing.T) {
	s := New(20<<20, nil)
	if apply, err := s.Remote(item("from over there")); !apply || err != nil {
		t.Fatal("received content not accepted")
	}
	// The desktop reports its own write as a change.
	if send, r, _ := s.Local(item("from over there")); send || r != ReasonEcho {
		t.Fatalf("Echo: %v %q", send, r)
	}
}

// wl-copy also reports text it just wrote as text/plain;charset=utf-8. Same content with another type is no new
// content – otherwise it bounces back once.
func TestSameTextDifferentTypeIsEcho(t *testing.T) {
	s := New(20<<20, nil)
	s.Remote(item("x"))
	if send, _, _ := s.Local(desktop.Item{Mime: "text/plain;charset=utf-8", Data: []byte("x")}); send {
		t.Fatal("the same text with a charset type went back as an echo")
	}
}

func TestSizeLimit(t *testing.T) {
	s := New(20<<20, nil)
	big := desktop.Item{Mime: "image/png", Data: make([]byte, 21<<20)}
	if send, _, err := s.Local(big); send || err == nil {
		t.Fatal("21 MB sent")
	}
	if apply, err := s.Remote(big); apply || err == nil {
		t.Fatal("21 MB accepted")
	}
	ok := desktop.Item{Mime: "image/png", Data: make([]byte, 20<<20)}
	if send, _, err := s.Local(ok); !send || err != nil {
		t.Fatalf("exactly 20 MB: %v %v", send, err)
	}
}

func TestEmptyIgnored(t *testing.T) {
	s := New(20<<20, nil)
	if send, r, _ := s.Local(item("")); send || r != ReasonEmpty {
		t.Fatal("empty content sent")
	}
}

func TestEchoMemoryExpires(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := New(20<<20, func() time.Time { return now })
	s.Remote(item("old"))
	s.Local(item("other"))
	now = now.Add(EchoWindow + time.Second)
	// After the echo window the same text may go out again as a new copy.
	if send, _, _ := s.Local(item("old")); !send {
		t.Fatal("old hash blocks forever")
	}
}
