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
var errOldServiceRunning = errors.New("the seamwalk service of version 0.6 is still running – restart it once: systemctl --user restart seamwalk")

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
		kept := ""
		for _, d := range done {
			if d == "config.json" || d == "peers.json" { // a rewritten file; renames and removed locks leave no copy
				kept = fmt.Sprintf("; the originals are kept as *%s", legacy.BackupSuffix)
			}
		}
		fmt.Fprintf(w, "seamwalk: settings upgraded from version 0.6 (%s)%s\n", strings.Join(done, ", "), kept)
	}
	if err != nil {
		return fmt.Errorf("cannot upgrade the settings from 0.6: %w", err)
	}
	return nil
}
