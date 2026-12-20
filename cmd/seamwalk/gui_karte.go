// Gemerkte Lage der Netzkarte: Wohin man einen Rechner zuletzt gezogen hat (relativ zu diesem Rechner), steht in
// karte.json im Einstellungsordner. Die Karte legt lose Teile des Netzes (abseits oder unverbunden) dorthin, damit ein
// Rechner auch neben einem liegen bleibt, mit dem er nicht gekoppelt ist. Fest angebundene Rechner folgen ihren
// Übergängen; für sie ändert die Datei nichts.

package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/netz"
	"github.com/datlippi/seamwalk/internal/trust"
)

const mapHintsFile = "karte.json"

// maxHints begrenzt, wie viele Rechner karte.json hält.
const maxHints = 64

func mapHintsPath() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, mapHintsFile), nil
}

// loadMapHints liest die gemerkte Lage; fehlt die Datei oder ist sie unlesbar, gibt es keine.
func loadMapHints() map[string]netz.Pos {
	p, err := mapHintsPath()
	if err != nil {
		return nil
	}
	b, err := os.ReadFile(p)
	if err != nil || len(b) > 64<<10 {
		return nil
	}
	var m map[string]netz.Pos
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	out := map[string]netz.Pos{}
	for k, v := range m {
		if trust.ValidName(k) && len(out) < maxHints && abs(v.X) <= netz.MaxCoord && abs(v.Y) <= netz.MaxCoord {
			out[k] = v
		}
	}
	return out
}

// saveMapHints merkt sich die Lage pos relativ zu self (self liegt auf 0,0).
func saveMapHints(self string, pos map[string]netz.Pos) error {
	at, ok := pos[self]
	if !ok {
		return nil
	}
	rel := map[string]netz.Pos{}
	for k, v := range pos {
		if k != self && len(rel) < maxHints {
			rel[k] = netz.Pos{X: v.X - at.X, Y: v.Y - at.Y}
		}
	}
	p, err := mapHintsPath()
	if err != nil {
		return err
	}
	b, _ := json.MarshalIndent(rel, "", " ")
	tmp := p + ".neu"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
