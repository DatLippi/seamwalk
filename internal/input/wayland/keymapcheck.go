package wayland

// Prüfung fremder Belegungen. Der Compositor übersetzt die Belegung einer virtuellen Tastatur synchron in seiner
// Hauptschleife und trennt bei einem Fehler die ganze Wayland-Verbindung (wlroots meldet „no memory“). Deshalb geht
// eine Belegung, die ein Sender mitbringt, erst an den Compositor, wenn sie
//   - wire.CheckKeymap besteht (fertig übersetzt, nichts, was Dateien nachlädt) und
//   - xkbcli aus libxkbcommon sie in einem eigenen Prozess mit Frist übersetzt hat.
// cgo ist aus (CGO_ENABLED=0), libxkbcommon lässt sich also nicht im Prozess aufrufen. Fehlt xkbcli, übernimmt dieser
// Rechner keine fremde Belegung, und der Besuch tippt mit der eigenen; `seamwalk pruefen` nennt das.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"github.com/datlippi/seamwalk/internal/wire"
)

// xkbcli ist das Werkzeug aus libxkbcommon (Arch: libxkbcommon, Debian: libxkbcommon-tools); Tests setzen einen Ersatz.
var xkbcli = "xkbcli"

// keymapCheckTimeout: So lange darf xkbcli übersetzen (eine Belegung von 1 MiB braucht etwa 30 ms).
var keymapCheckTimeout = 2 * time.Second

// noIncludeDir ist der einzige Include-Pfad für xkbcli: Es gibt ihn nicht, also lädt die Übersetzung keine Datei des
// Systems nach.
const noIncludeDir = "/nonexistent/seamwalk-ohne-includes"

// CanCheckKeymap sagt, ob xkbcli da ist. Ohne es übernimmt dieser Rechner keine fremde Belegung.
func CanCheckKeymap() bool {
	_, err := exec.LookPath(xkbcli)
	return err == nil
}

// checkForeignKeymap sagt, ob km gefahrlos an den Compositor gehen kann (nil) oder warum nicht.
func checkForeignKeymap(km []byte) error {
	if err := wire.CheckKeymap(km); err != nil {
		return err
	}
	path, err := exec.LookPath(xkbcli)
	if err != nil {
		return errors.New("xkbcli (libxkbcommon) fehlt: fremde Belegung nicht geprüft, es gilt die eigene")
	}
	ctx, cancel := context.WithTimeout(context.Background(), keymapCheckTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "compile-keymap", "--include", noIncludeDir, "--from-xkb", "-")
	cmd.Env = []string{} // keine Vorgaben wie XKB_DEFAULT_LAYOUT oder HOME für %H
	cmd.Stdin = bytes.NewReader(km)
	cmd.WaitDelay = 500 * time.Millisecond
	err = cmd.Run()
	switch {
	case ctx.Err() != nil:
		return fmt.Errorf("xkbcli übersetzt die fremde Belegung nicht innerhalb von %v", keymapCheckTimeout)
	case err != nil:
		return fmt.Errorf("fremde Belegung lässt sich nicht übersetzen (xkbcli: %v)", err)
	}
	return nil
}
