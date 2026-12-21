// Remembered layout of the network map: where a machine was last dragged to (relative to this machine) is in map.json
// in the settings folder. The map puts loose parts of the network (away or unconnected) there, so that a machine
// stays next to one it is not paired with. Machines tied in by links follow their links; for them the file changes
// nothing.

package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/mesh"
	"github.com/datlippi/seamwalk/internal/trust"
)

const mapHintsFile = "map.json"

// maxHints limits how many machines map.json holds.
const maxHints = 64

func mapHintsPath() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, mapHintsFile), nil
}

// loadMapHints reads the remembered layout; if the file is missing or unreadable, there is none.
func loadMapHints() map[string]mesh.Pos {
	p, err := mapHintsPath()
	if err != nil {
		return nil
	}
	b, err := os.ReadFile(p)
	if err != nil || len(b) > 64<<10 {
		return nil
	}
	var m map[string]mesh.Pos
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	out := map[string]mesh.Pos{}
	for k, v := range m {
		if trust.ValidName(k) && len(out) < maxHints && abs(v.X) <= mesh.MaxCoord && abs(v.Y) <= mesh.MaxCoord {
			out[k] = v
		}
	}
	return out
}

// saveMapHints remembers the layout pos relative to self (self lies at 0,0).
func saveMapHints(self string, pos map[string]mesh.Pos) error {
	at, ok := pos[self]
	if !ok {
		return nil
	}
	rel := map[string]mesh.Pos{}
	for k, v := range pos {
		if k != self && len(rel) < maxHints {
			rel[k] = mesh.Pos{X: v.X - at.X, Y: v.Y - at.Y}
		}
	}
	p, err := mapHintsPath()
	if err != nil {
		return err
	}
	b, _ := json.MarshalIndent(rel, "", " ")
	tmp := p + ".new"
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
