package wayland

// Check of foreign keymaps. The compositor compiles a virtual keyboard's keymap synchronously in its main loop and
// drops the whole Wayland connection on an error (wlroots reports "no memory"). So a keymap a sender brings goes to
// the compositor only once it
//   - passes wire.CheckKeymap (already compiled, nothing that loads files) and
//   - was compiled by xkbcli from libxkbcommon in a separate process with a deadline.
// cgo is off (CGO_ENABLED=0), so libxkbcommon cannot be called in the process. Without xkbcli this machine takes no
// foreign keymap, and the visit types with the own one; `seamwalk check` says so.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"github.com/datlippi/seamwalk/internal/wire"
)

// xkbcli is the tool from libxkbcommon (Arch: libxkbcommon, Debian: libxkbcommon-tools); tests set a stand-in.
var xkbcli = "xkbcli"

// keymapCheckTimeout: how long xkbcli may compile (a keymap of 1 MiB takes about 30 ms).
var keymapCheckTimeout = 2 * time.Second

// noIncludeDir is the only include path for xkbcli: it does not exist, so compiling loads no file of the system.
const noIncludeDir = "/nonexistent/seamwalk-no-includes"

// CanCheckKeymap says whether xkbcli is there. Without it this machine takes no foreign keymap.
func CanCheckKeymap() bool {
	_, err := exec.LookPath(xkbcli)
	return err == nil
}

// checkForeignKeymap says whether km can safely go to the compositor (nil) or why not.
func checkForeignKeymap(km []byte) error {
	if err := wire.CheckKeymap(km); err != nil {
		return err
	}
	path, err := exec.LookPath(xkbcli)
	if err != nil {
		return errors.New("xkbcli (libxkbcommon) missing: foreign keymap not checked, the own one applies")
	}
	ctx, cancel := context.WithTimeout(context.Background(), keymapCheckTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "compile-keymap", "--include", noIncludeDir, "--from-xkb", "-")
	cmd.Env = []string{} // no defaults such as XKB_DEFAULT_LAYOUT or HOME for %H
	cmd.Stdin = bytes.NewReader(km)
	cmd.WaitDelay = 500 * time.Millisecond
	err = cmd.Run()
	switch {
	case ctx.Err() != nil:
		return fmt.Errorf("xkbcli does not compile the foreign keymap within %v", keymapCheckTimeout)
	case err != nil:
		return fmt.Errorf("foreign keymap does not compile (xkbcli: %v)", err)
	}
	return nil
}
