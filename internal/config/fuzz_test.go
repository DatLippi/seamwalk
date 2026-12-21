package config

// Fuzz target for config.json from arbitrary bytes (spoiled by hand, half written). Without -fuzz it runs only with
// the seed corpus. Run it longer:
//
//	go test -run '^$' -fuzz '^FuzzLoad$' -fuzztime 10m ./internal/config/

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// FuzzLoad: Load survives arbitrary bytes. What it accepts is valid (name, network, edge, ports, language, lending),
// and saving and loading again return the same settings.
func FuzzLoad(f *testing.F) {
	def, _ := json.MarshalIndent(Default("machine-a"), "", "  ")
	f.Add(def)
	f.Add([]byte(`{"name":"machine-b","edge":"locked"}`))
	f.Add([]byte(`{"name":"machine-b","edge":"hold","network":"tailscale","port":1,"pair_port":65535,"dictation":{"language":"yue","lend_mic":"all"}}`))
	f.Add([]byte(`{"name":"Machine B","port":4243,"pair_port":4243}`))
	f.Add([]byte(`{"name":"machine-b","clipboard_max_bytes":-1,"brake_key":4294967295}`))
	f.Add([]byte(`{"name":`))
	f.Add([]byte(`[]`))
	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "config.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(dir)
		if err != nil {
			return
		}
		if c.Validate() != nil || c.Name == "" || SanitizeName(c.Name) != c.Name {
			t.Fatalf("invalid settings accepted: %+v", c)
		}
		switch c.Edge {
		case EdgeSeamless, EdgeHold, EdgeToggle:
		default:
			t.Fatalf("edge mode %q accepted", c.Edge)
		}
		if c.Net != NetLAN && c.Net != NetTailscale {
			t.Fatalf("network %q accepted", c.Net)
		}
		if c.Port == c.PairPort || c.Port < 1 || c.Port > 65535 || c.PairPort < 1 || c.PairPort > 65535 {
			t.Fatalf("ports %d/%d accepted", c.Port, c.PairPort)
		}
		if c.ClipMaxBytes < MinClipBytes {
			t.Fatalf("copy limit %d accepted", c.ClipMaxBytes)
		}
		if err := Save(dir, c); err != nil {
			t.Fatalf("accepted settings cannot be saved: %v", err)
		}
		d, err := Load(dir)
		if err != nil {
			t.Fatalf("saved settings cannot be loaded: %v", err)
		}
		if !reflect.DeepEqual(c, d) {
			t.Fatalf("saving changed: %+v → %+v", c, d)
		}
	})
}
