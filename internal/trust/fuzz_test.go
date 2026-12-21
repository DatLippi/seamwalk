package trust

// Fuzz-Ziel für peers.json aus beliebigen Bytes. Ohne -fuzz läuft es nur mit dem Saat-Korpus. Länger laufen lassen:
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

// FuzzOpen: Open übersteht beliebige Bytes. Jeder angenommene Eintrag hat einen gültigen Fingerabdruck, eine
// bekannte Seite, eine bekannte oder leere Seite drüben und einen bekannten Kantenmodus; was der Store schreibt, liest
// er unverändert wieder, und ein weiterer Eintrag an einer freien Kante geht danach durch.
func FuzzOpen(f *testing.F) {
	ok := `{"name":"rechner-b","fingerabdruck":"` + fp("ab") + `","adresse":"192.0.2.2","port":4243,"seite":"links"`
	f.Add([]byte(`[` + ok + `}]`))
	f.Add([]byte(`[` + ok + `,"kante":"gesperrt","seite_drueben":"unten","abseits":true,"platz":true,"seite_gesetzt":1}]`))
	f.Add([]byte(`[` + ok + `,"kante":"Gesperrt"}]`))
	f.Add([]byte(`[` + ok + `,"seite_drueben":"quer"}]`))
	f.Add([]byte(`[` + ok + `},` + ok + `}]`))
	f.Add([]byte(`[{"name":"rechner-c","fingerabdruck":"AB:` + fp("ab")[3:] + `","seite":"oben"}]`))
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
				t.Fatalf("Fingerabdruck %q angenommen", p.Fingerprint)
			}
			if _, err := ParseSide(string(p.Side)); err != nil {
				t.Fatalf("Seite %q angenommen", p.Side)
			}
			if p.SideThere != "" {
				if _, err := ParseSide(string(p.SideThere)); err != nil {
					t.Fatalf("Seite drüben %q angenommen", p.SideThere)
				}
			}
			if _, err := ParseSide(string(p.There())); err != nil {
				t.Fatalf("Kante drüben %q", p.There())
			}
			if !config.ValidPeerEdge(p.Edge) {
				t.Fatalf("Kantenmodus %q angenommen", p.Edge)
			}
			used[p.Side] = true
		}
		s.mu.Lock()
		err = s.save()
		s.mu.Unlock()
		if err != nil {
			t.Fatalf("angenommene Liste nicht speicherbar: %v", err)
		}
		again, err := Open(dir)
		if err != nil {
			t.Fatalf("gespeicherte Liste nicht ladbar: %v", err)
		}
		if got := again.List(); !reflect.DeepEqual(got, list) && !(len(got) == 0 && len(list) == 0) {
			t.Fatalf("Speichern verändert: %+v → %+v", list, got)
		}
		for _, side := range []Side{Left, Right, Top, Bottom} {
			if used[side] {
				continue
			}
			np := Peer{Name: "fuzz-neu", Fingerprint: fp("fe"), Side: side}
			if _, taken := again.ByFingerprint(np.Fingerprint); taken {
				break
			}
			if _, taken := again.Get(np.Name); taken {
				break
			}
			if err := again.Add(np); err != nil {
				t.Fatalf("freie Kante %s: %v", side, err)
			}
			break
		}
	})
}
