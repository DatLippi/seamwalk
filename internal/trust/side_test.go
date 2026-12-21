package trust

// At most one neighbor stands at an edge: Add, Update and SetSide check it under the file lock, and an unknown side
// in peers.json makes loading fail.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAddRefusesOccupiedSide(t *testing.T) {
	s := Memory()
	if err := s.Add(Peer{Name: "machine-b", Fingerprint: fp("bb"), Side: Left}); err != nil {
		t.Fatal(err)
	}
	var taken *SideTakenError
	if err := s.Add(Peer{Name: "machine-c", Fingerprint: fp("cc"), Side: Left}); !errors.As(err, &taken) || taken.Holder != "machine-b" {
		t.Fatalf("second neighbor on the left: %v", err)
	}
	if _, ok := s.Get("machine-c"); ok {
		t.Fatal("machine-c entered although the side is taken")
	}
	// The same machine may pair again, also under a new name, and keeps its side.
	if err := s.Add(Peer{Name: "machine-b", Fingerprint: fp("bb"), Side: Left}); err != nil {
		t.Fatalf("pair again: %v", err)
	}
	if err := s.Add(Peer{Name: "office", Fingerprint: fp("bb"), Side: Left}); err != nil {
		t.Fatalf("renamed: %v", err)
	}
	if err := s.Add(Peer{Name: "machine-d", Fingerprint: fp("dd"), Side: "x"}); err == nil {
		t.Fatal("unknown side accepted")
	}
}

// Two processes with their own copy (service and command): the second one still sees the edge as free, but may not
// take it, because the check runs against the file under the file lock.
func TestStaleStoreCannotPutSecondNeighbourOnSide(t *testing.T) {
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
	command, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.SetSide("machine-b", Top, "", 1); err != nil {
		t.Fatal(err)
	}
	var taken *SideTakenError
	if err := command.SetSide("machine-c", Top, "", 2); !errors.As(err, &taken) {
		t.Fatalf("second neighbor on top: %v", err)
	}
	if err := command.Update("machine-c", func(p *Peer) { p.Side = Top }); !errors.As(err, &taken) {
		t.Fatalf("Update onto a taken side: %v", err)
	}
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := again.Get("machine-c"); p.Side != Right {
		t.Fatalf("machine-c is now on %q, want right", p.Side)
	}
	// Setting the own side again and changing other fields still works.
	if err := service.SetSide("machine-b", Top, Left, 3); err != nil {
		t.Fatal(err)
	}
	if err := command.Update("machine-c", func(p *Peer) { p.Addr = "192.0.2.3" }); err != nil {
		t.Fatal(err)
	}
}

func TestOpenRefusesUnknownSide(t *testing.T) {
	dir := t.TempDir()
	data := `[{"name":"machine-b","fingerprint":"` + fp("ab") + `","address":"192.0.2.2","port":4243,"side":"x"}]`
	if err := os.WriteFile(filepath.Join(dir, "peers.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil || !strings.Contains(err.Error(), "side of") {
		t.Fatalf("unknown side loaded: %v", err)
	}
}
