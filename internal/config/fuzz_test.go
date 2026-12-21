package config

// Fuzz-Ziel für config.json aus beliebigen Bytes (von Hand verdorben, halb geschrieben). Ohne -fuzz läuft es nur mit
// dem Saat-Korpus. Länger laufen lassen:
//
//	go test -run '^$' -fuzz '^FuzzLoad$' -fuzztime 10m ./internal/config/

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// FuzzLoad: Load übersteht beliebige Bytes. Was es annimmt, ist gültig (Name, Netz, Kante, Ports, Sprache, Verleih),
// und Speichern und erneutes Laden liefern dieselben Einstellungen.
func FuzzLoad(f *testing.F) {
	def, _ := json.MarshalIndent(Default("rechner-a"), "", "  ")
	f.Add(def)
	f.Add([]byte(`{"name":"rechner-b","kante":"gesperrt"}`))
	f.Add([]byte(`{"name":"rechner-b","kante":"halten","netz":"tailscale","port":1,"kopplungs_port":65535,"diktat":{"sprache":"yue","mikro_verleihen":"alle"}}`))
	f.Add([]byte(`{"name":"Rechner B","port":4243,"kopplungs_port":4243}`))
	f.Add([]byte(`{"name":"rechner-b","zwischenablage_max_bytes":-1,"notbremse_taste":4294967295}`))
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
			t.Fatalf("ungültige Einstellungen angenommen: %+v", c)
		}
		switch c.Edge {
		case EdgeSeamless, EdgeHold, EdgeToggle:
		default:
			t.Fatalf("Kantenmodus %q angenommen", c.Edge)
		}
		if c.Net != NetLAN && c.Net != NetTailscale {
			t.Fatalf("Netz %q angenommen", c.Net)
		}
		if c.Port == c.PairPort || c.Port < 1 || c.Port > 65535 || c.PairPort < 1 || c.PairPort > 65535 {
			t.Fatalf("Ports %d/%d angenommen", c.Port, c.PairPort)
		}
		if c.ClipMaxBytes < MinClipBytes {
			t.Fatalf("Kopiegrenze %d angenommen", c.ClipMaxBytes)
		}
		if err := Save(dir, c); err != nil {
			t.Fatalf("angenommene Einstellungen nicht speicherbar: %v", err)
		}
		d, err := Load(dir)
		if err != nil {
			t.Fatalf("gespeicherte Einstellungen nicht ladbar: %v", err)
		}
		if !reflect.DeepEqual(c, d) {
			t.Fatalf("Speichern verändert: %+v → %+v", c, d)
		}
	})
}
