// Upgrading a settings folder from seamwalk 0.6.0 or older before any command reads it.

package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/datlippi/seamwalk/internal/config"
	"github.com/datlippi/seamwalk/internal/legacy"
)

// errOldServiceRunning: a service of 0.6 still holds the folder and would write the old format again.
var errOldServiceRunning = errors.New("the seamwalk service of version 0.6 is still running – restart it once: systemctl --user restart seamwalk seamwalk-tray")

// upgradeSettings rewrites the settings of 0.6.0 or older in the current format, once, and says so on w. A folder
// that is current costs one look at two files. While a service of 0.6 still answers on its old control socket it
// changes nothing and returns errOldServiceRunning: that service would keep writing the old keys.
func upgradeSettings(w io.Writer) error {
	dir, err := config.Dir()
	if err != nil || !legacy.Pending(dir) {
		return nil
	}
	if rt, err := config.RuntimeDir(); err == nil && legacy.OldServiceRunning(rt) {
		return errOldServiceRunning
	}
	done, err := legacy.Migrate(dir)
	if len(done) > 0 {
		fmt.Fprintf(w, "seamwalk: settings upgraded from seamwalk 0.6.\n  %s\n", upgradeNote(done))
	}
	if err != nil {
		return fmt.Errorf("cannot upgrade the settings from 0.6: %w", err)
	}
	return nil
}

// upgradeNote says in one sentence what legacy.Migrate changed (its list: rewritten files, "old → new" renames,
// legacy.LocksRemoved), naming only what happened: "Rewrote config.json and peers.json, renamed … to map.json,
// removed old lock files; originals kept as *.v0.6."
func upgradeNote(done []string) string {
	var rewrote, renamed []string
	locks := false
	for _, d := range done {
		switch old, cur, ok := strings.Cut(d, " → "); {
		case ok:
			renamed = append(renamed, old+" to "+cur)
		case d == legacy.LocksRemoved:
			locks = true
		default:
			rewrote = append(rewrote, d)
		}
	}
	var parts []string
	if len(rewrote) > 0 {
		parts = append(parts, "rewrote "+strings.Join(rewrote, " and "))
	}
	if len(renamed) > 0 {
		parts = append(parts, "renamed "+strings.Join(renamed, " and "))
	}
	if locks {
		parts = append(parts, "removed old lock files")
	}
	s := strings.Join(parts, ", ")
	if len(rewrote) > 0 { // a rewritten file keeps a copy; renames and removed locks leave none
		s += "; originals kept as *" + legacy.BackupSuffix
	}
	return strings.ToUpper(s[:1]) + s[1:] + "."
}
