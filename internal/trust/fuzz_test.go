package trust

// Fuzz target for peers.json from arbitrary bytes. Without -fuzz it runs only with the seed corpus. Run it longer:
//
//	go test -run '^$' -fuzz '^FuzzOpen$' -fuzztime 10m ./internal/trust/

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/identity"
)

// FuzzOpen: Open survives arbitrary bytes. Every accepted entry has a valid fingerprint, a known side, a known or
// empty side there and a known edge mode; what the Store writes it reads back unchanged, and one more entry at a free
// edge goes through afterwards.
func FuzzOpen(f *testing.F) {
	ok := `{"name":"machine-b","fingerprint":"` + fp("ab") + `","address":"192.0.2.2","port":4243,"side":"left"`
	f.Add([]byte(`[` + ok + `}]`))
	f.Add([]byte(`[` + ok + `,"edge":"locked","side_there":"bottom","away":true,"seat":true,"side_set":1}]`))
	f.Add([]byte(`[` + ok + `,"edge":"Locked"}]`))
	f.Add([]byte(`[` + ok + `,"side_there":"across"}]`))
	f.Add([]byte(`[` + ok + `},` + ok + `}]`))
	f.Add([]byte(`[{"name":"machine-c","fingerprint":"AB:` + fp("ab")[3:] + `","side":"top"}]`))
	f.Add([]byte(`null`))
	f.Add([]byte(`{`))
	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "peers.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := Open(dir)
		if err != nil {
			return
		}
		list := s.List()
		used := map[Side]bool{}
		for _, p := range list {
			if !identity.ValidFingerprint(p.Fingerprint) {
				t.Fatalf("fingerprint %q accepted", p.Fingerprint)
			}
			if _, err := ParseSide(string(p.Side)); err != nil {
				t.Fatalf("side %q accepted", p.Side)
			}
			if p.SideThere != "" {
				if _, err := ParseSide(string(p.SideThere)); err != nil {
					t.Fatalf("side there %q accepted", p.SideThere)
				}
			}
			if _, err := ParseSide(string(p.There())); err != nil {
				t.Fatalf("edge there %q", p.There())
			}
			if !config.ValidPeerEdge(p.Edge) {
				t.Fatalf("edge mode %q accepted", p.Edge)
			}
			used[p.Side] = true
		}
		s.mu.Lock()
		err = s.save()
		s.mu.Unlock()
		if err != nil {
			t.Fatalf("accepted list cannot be saved: %v", err)
		}
		again, err := Open(dir)
		if err != nil {
			t.Fatalf("saved list cannot be loaded: %v", err)
		}
		if got := again.List(); !reflect.DeepEqual(got, list) && !(len(got) == 0 && len(list) == 0) {
			t.Fatalf("saving changed: %+v → %+v", list, got)
		}
		for _, side := range []Side{Left, Right, Top, Bottom} {
			if used[side] {
				continue
			}
			np := Peer{Name: "fuzz-new", Fingerprint: fp("fe"), Side: side}
			if _, taken := again.ByFingerprint(np.Fingerprint); taken {
				break
			}
			if _, taken := again.Get(np.Name); taken {
				break
			}
			if err := again.Add(np); err != nil {
				t.Fatalf("free edge %s: %v", side, err)
			}
			break
		}
	})
}
