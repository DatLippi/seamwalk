// Package legacy upgrades a settings folder written by seamwalk 0.6.0 or older to the current format.
//
// Up to 0.6.0 every key and many values in config.json and peers.json had German names, the map hints lived in
// karte.json, and the lock files were called identitaet.sperre and peers.json.sperre. Migrate rewrites those files
// once, keeps a copy of each original next to it (suffix ".v0.6"), and does nothing on a folder that is current.
// The package depends on nothing else in seamwalk, so every command can run it before it loads anything.
package legacy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"
)

// BackupSuffix is appended to the original of every file Migrate rewrites.
const BackupSuffix = ".v0.6"

// configKeys maps the old top-level keys of config.json to the current ones.
var configKeys = map[string]string{
	"kopplungs_port":           "pair_port",
	"netz":                     "network",
	"platz":                    "seat",
	"kante":                    "edge",
	"zwischenablage_max_bytes": "clipboard_max_bytes",
	"zwischenablage":           "clipboard",
	"diktat":                   "dictation",
	"im_netz_melden":           "announce",
	"sperre_gemeinsam":         "shared_lock",
	"notbremse_taste":          "brake_key",
	"notbremse_esc":            "brake_esc",
	"anordnung_sperren":        "arrange_locked",
}

// dictationKeys maps the old keys inside config.json "diktat".
var dictationKeys = map[string]string{
	"modell":          "model",
	"mikro":           "mic",
	"mikro_verleihen": "lend_mic",
	"sprache":         "language",
}

// peerKeys maps the old keys of one entry in peers.json.
var peerKeys = map[string]string{
	"fingerabdruck":   "fingerprint",
	"adresse":         "address",
	"seite":           "side",
	"platz":           "seat",
	"seite_gesetzt":   "side_set",
	"seite_von_karte": "side_by_map",
	"kante":           "edge",
	"seite_drueben":   "side_there",
	"abseits":         "away",
}

// Old values. A value that is not in a table stays as it is (a machine name in "mic", an English value).
var (
	edgeValues = map[string]string{"nahtlos": "seamless", "halten": "hold", "umschalten": "toggle", "gesperrt": "locked"}
	sideValues = map[string]string{"links": "left", "rechts": "right", "oben": "top", "unten": "bottom"}
	micValues  = map[string]string{"ziel": "target", "platz": "seat"}
	lendValues = map[string]string{"platz": "seat", "alle": "all", "aus": "off"}
)

// Old file names and their current names. An empty target means the old file is removed (empty lock files).
var renames = []struct{ old, cur string }{
	{"karte.json", "map.json"},
	{"identitaet.sperre", ""},
	{"peers.json.sperre", ""},
}

// LocksRemoved is the one line Migrate reports for the old lock files it removed, whichever of them there were.
const LocksRemoved = "old lock files removed"

// OldSocket is the name of the control socket of seamwalk 0.6.0 and older, in the runtime folder.
const OldSocket = "steuer.sock"

// Pending says whether dir still holds anything from 0.6.0 or older that Migrate would change. It writes nothing.
func Pending(dir string) bool {
	for _, f := range []struct {
		name string
		fn   func(any) (any, bool, error)
	}{{"config.json", migrateConfig}, {"peers.json", migratePeers}} {
		data, err := os.ReadFile(filepath.Join(dir, f.name))
		if err != nil {
			continue
		}
		var v any
		if json.Unmarshal(data, &v) != nil {
			continue
		}
		if _, changed, _ := f.fn(v); changed {
			return true
		}
	}
	for _, r := range renames {
		if _, err := os.Lstat(filepath.Join(dir, r.old)); err != nil {
			continue
		}
		if r.cur != "" {
			if _, err := os.Lstat(filepath.Join(dir, r.cur)); err == nil {
				continue // Migrate keeps the old file when the current one exists; it is nothing left to do
			}
		}
		return true
	}
	return false
}

// OldServiceRunning says whether a seamwalk service of 0.6.0 or older answers on its control socket in runtimeDir.
// Such a service still reads and writes the old format, so Migrate must wait until it was restarted.
func OldServiceRunning(runtimeDir string) bool {
	c, err := net.DialTimeout("unix", filepath.Join(runtimeDir, OldSocket), 300*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// Migrate upgrades the settings folder dir in place and returns what it changed, one line per file, sorted.
// A folder without old files returns nothing. A file it cannot read as JSON stays untouched and is reported in the
// error, so loading it later names the problem as before. It holds an flock on dir while it works: after an update
// the service, the tray and a command often start at once, and the one that comes second finds nothing left to do.
func Migrate(dir string) ([]string, error) {
	d, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	if err := syscall.Flock(int(d.Fd()), syscall.LOCK_EX); err != nil {
		return nil, err
	}
	defer syscall.Flock(int(d.Fd()), syscall.LOCK_UN)
	var done []string
	var errs []error
	if ok, err := rewrite(filepath.Join(dir, "config.json"), migrateConfig); err != nil {
		errs = append(errs, err)
	} else if ok {
		done = append(done, "config.json")
	}
	if ok, err := rewrite(filepath.Join(dir, "peers.json"), migratePeers); err != nil {
		errs = append(errs, err)
	} else if ok {
		done = append(done, "peers.json")
	}
	locks := false
	for _, r := range renames {
		old := filepath.Join(dir, r.old)
		if _, err := os.Lstat(old); err != nil {
			continue
		}
		if r.cur == "" {
			if err := os.Remove(old); err == nil {
				locks = true
			}
			continue
		}
		cur := filepath.Join(dir, r.cur)
		if _, err := os.Lstat(cur); err == nil {
			continue // the current file wins; the old one stays for the owner to look at
		}
		if err := os.Rename(old, cur); err != nil {
			errs = append(errs, err)
			continue
		}
		done = append(done, r.old+" → "+r.cur)
	}
	if locks {
		done = append(done, LocksRemoved)
	}
	sort.Strings(done)
	return done, errors.Join(errs...)
}

// rewrite applies f to the JSON in path. When f reports a change, the original is kept at path+BackupSuffix (only the
// first time) and the new content replaces path atomically with the original's permissions. A symlinked path is
// rewritten at its target (backup next to the target), so the link stays a link.
func rewrite(link string, f func(any) (any, bool, error)) (bool, error) {
	data, err := os.ReadFile(link)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	path, err := filepath.EvalSymlinks(link)
	if err != nil {
		return false, err
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return false, fmt.Errorf("%s: not readable as JSON, left as it is: %w", filepath.Base(link), err)
	}
	out, changed, err := f(v)
	if err != nil {
		return false, fmt.Errorf("%s: %w", filepath.Base(link), err)
	}
	if !changed {
		return false, nil
	}
	st, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	mode := st.Mode().Perm()
	if _, err := os.Lstat(path + BackupSuffix); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(path+BackupSuffix, data, mode); err != nil {
			return false, err
		}
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return false, err
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, append(b, '\n'), mode); err != nil {
		return false, err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		os.Remove(tmp)
		return false, err
	}
	return true, os.Rename(tmp, path)
}

func migrateConfig(v any) (any, bool, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return v, false, nil
	}
	changed := renameKeys(m, configKeys)
	changed = mapValue(m, "edge", edgeValues) || changed
	if d, ok := m["dictation"].(map[string]any); ok {
		changed = renameKeys(d, dictationKeys) || changed
		changed = mapValue(d, "mic", micValues) || changed
		changed = mapValue(d, "lend_mic", lendValues) || changed
	}
	return m, changed, nil
}

func migratePeers(v any) (any, bool, error) {
	list, ok := v.([]any)
	if !ok {
		return v, false, nil
	}
	changed := false
	for _, e := range list {
		p, ok := e.(map[string]any)
		if !ok {
			continue
		}
		changed = renameKeys(p, peerKeys) || changed
		changed = mapValue(p, "side", sideValues) || changed
		changed = mapValue(p, "side_there", sideValues) || changed
		changed = mapValue(p, "edge", edgeValues) || changed
	}
	return list, changed, nil
}

// renameKeys moves every old key in m to its current name. A current key that is already set wins over the old one,
// which is then dropped.
func renameKeys(m map[string]any, keys map[string]string) bool {
	changed := false
	for old, cur := range keys {
		val, ok := m[old]
		if !ok {
			continue
		}
		delete(m, old)
		if _, has := m[cur]; !has {
			m[cur] = val
		}
		changed = true
	}
	return changed
}

// mapValue replaces an old string value of m[key] by its current one.
func mapValue(m map[string]any, key string, values map[string]string) bool {
	s, ok := m[key].(string)
	if !ok {
		return false
	}
	if cur, ok := values[s]; ok {
		m[key] = cur
		return true
	}
	return false
}
