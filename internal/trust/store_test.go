package trust

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fp(b string) string { return strings.TrimSuffix(strings.Repeat(b+":", 32), ":") }

// A second machine under a taken name does not push out the first one.
func TestNameTakenKeepsFirst(t *testing.T) {
	s := Memory()
	if err := s.Add(Peer{Name: "laptop", Fingerprint: fp("aa")}); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(Peer{Name: "laptop", Fingerprint: fp("bb")}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("second laptop: %v", err)
	}
	if p, _ := s.Get("laptop"); p.Fingerprint != fp("aa") {
		t.Fatal("first machine pushed out")
	}
	// The same machine may pair again and change its name.
	if err := s.Add(Peer{Name: "laptop", Fingerprint: fp("aa"), Addr: "198.51.100.7"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(Peer{Name: "office", Fingerprint: fp("aa")}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("laptop"); ok || len(s.List()) != 1 {
		t.Fatalf("rename: %+v", s.List())
	}
}

func TestPeerNameChecked(t *testing.T) {
	for _, n := range []string{"", "a b", "../x", "Laptop", "-x", "x-", strings.Repeat("a", 64)} {
		if err := Memory().Add(Peer{Name: n, Fingerprint: fp("aa")}); err == nil {
			t.Errorf("name %q accepted", n)
		}
	}
}

// Two processes with their own copy: when one saves from a stale copy, it does not bring back a machine the other
// one unpaired in the meantime, and the other one learns on rereading who is gone.
func TestStaleStoreDoesNotRestoreRemovedPeer(t *testing.T) {
	dir := t.TempDir()
	service, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []Peer{{Name: "machine-b", Fingerprint: fp("bb"), Side: Left}, {Name: "machine-c", Fingerprint: fp("cc"), Side: Right}} {
		if err := service.Add(p); err != nil {
			t.Fatal(err)
		}
	}
	command, err := Open(dir) // e.g. `seamwalk unpair`
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Remove("machine-b"); err != nil {
		t.Fatal(err)
	}
	// The service still has the stale copy and writes something else.
	if err := service.Update("machine-c", func(p *Peer) { p.Addr = "192.0.2.3" }); err != nil {
		t.Fatal(err)
	}
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := again.Get("machine-b"); ok {
		t.Fatal("unpaired machine is back in the file")
	}
	if p, _ := again.Get("machine-c"); p.Addr != "192.0.2.3" {
		t.Fatalf("the service's change is missing: %+v", p)
	}
	if g := service.TakeGone(); len(g) != 1 || g[0].Name != "machine-b" {
		t.Fatalf("gone: %+v", g)
	}
	if err := service.Update("machine-b", func(p *Peer) {}); err == nil {
		t.Fatal("Update brings back an unpaired machine")
	}
}

// Pairing again (same machine, also under a new name) keeps the transition's own mode.
func TestAddKeepsTransitionMode(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := fp("ab")
	if err := s.Add(Peer{Name: "machine-b", Fingerprint: f, Addr: "192.0.2.2", Port: 4243, Side: Left, Edge: "locked"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(Peer{Name: "machine-b", Fingerprint: f, Addr: "192.0.2.3", Port: 4243, Side: Left}); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Get("machine-b"); p.Edge != "locked" {
		t.Fatalf("after pairing again: %q", p.Edge)
	}
	if err := s.Add(Peer{Name: "machine-new", Fingerprint: f, Addr: "192.0.2.3", Port: 4243, Side: Left}); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Get("machine-new"); p.Edge != "locked" {
		t.Fatalf("after renaming: %q", p.Edge)
	}
}

// An invalid side or an unknown edge mode in peers.json stops loading with a message that names the machine,
// instead of quietly giving an open edge; what goes into the file must pass again on reading (audit 2026-12-20, S38).
func TestPeersFileRejectsInvalidSideAndEdge(t *testing.T) {
	bad := []struct{ entry, want string }{
		{`"side":"x"`, "side of"},
		{`"side":""`, "side of"},
		{`"side":"left","edge":"Locked"`, "edge mode of"},
		{`"side":"left","edge":"open"`, "edge mode of"},
		{`"side":"left","side_there":"across"`, "side there of"},
	}
	for _, c := range bad {
		dir := t.TempDir()
		data := `[{"name":"machine-b","fingerprint":"` + fp("ab") + `","address":"192.0.2.2","port":4243,` + c.entry + `}]`
		if err := os.WriteFile(filepath.Join(dir, "peers.json"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Open(dir)
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "machine-b") {
			t.Errorf("%s: %v", c.entry, err)
		}
	}
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Add(Peer{Name: "machine-b", Fingerprint: fp("bb"), Side: "across"}); err == nil {
		t.Error("invalid side saved")
	}
	if err := s.Add(Peer{Name: "machine-b", Fingerprint: fp("bb"), Side: Left}); err != nil {
		t.Fatal(err)
	}
	if err := s.Update("machine-b", func(p *Peer) { p.Edge = "open" }); err == nil {
		t.Error("unknown edge mode saved")
	}
	if _, err := Open(dir); err != nil {
		t.Fatalf("file unreadable after refused changes: %v", err)
	}
	for _, e := range []string{"", "seamless", "hold", "toggle", "locked"} {
		if err := s.Update("machine-b", func(p *Peer) { p.Edge = e }); err != nil {
			t.Errorf("edge mode %q refused: %v", e, err)
		}
	}
}
