package wayland

import (
	"github.com/lippistudio/seamwalk/internal/input/wayland/wl"
)

// Required sind die Protokolle, die das Backend braucht.
var Required = []string{
	"wl_compositor", "wl_shm", "wl_seat",
	"zwlr_layer_shell_v1", "zwp_pointer_constraints_v1", "zwp_relative_pointer_manager_v1",
	"zwlr_virtual_pointer_manager_v1", "zwp_virtual_keyboard_manager_v1",
}

// ShortcutsInhibit unterdrückt die Tastenkürzel des Desktops, solange die Tastatur weitergereicht wird. Optional: Fehlt
// es, lösen Kürzel wie SUPER+… auch auf dem sendenden Rechner aus und erreichen den anderen nie.
const ShortcutsInhibit = "zwp_keyboard_shortcuts_inhibit_manager_v1"

// HasShortcutsInhibit sagt, ob der Compositor ShortcutsInhibit anbietet.
func HasShortcutsInhibit() (bool, error) {
	s, err := wl.Connect()
	if err != nil {
		return false, err
	}
	defer s.Ctx.Close()
	return s.Has(ShortcutsInhibit), nil
}

// Probe verbindet sich kurz mit dem Compositor und nennt die fehlenden Protokolle. Es legt weder Streifen noch
// virtuelle Geräte an, fasst also Maus und Tastatur nicht an.
func Probe() (missing []string, err error) {
	s, err := wl.Connect()
	if err != nil {
		return nil, err
	}
	defer s.Ctx.Close()
	for _, r := range Required {
		if !s.Has(r) {
			missing = append(missing, r)
		}
	}
	return missing, nil
}

// Monitors nennt die Zahl der Monitore und ob der Compositor ihre Lage verrät (xdg-output). Ohne Lage kann seamwalk die
// Randstreifen nicht an den äußersten Monitor binden.
func Monitors() (n int, placed bool, err error) {
	s, err := wl.Connect()
	if err != nil {
		return 0, false, err
	}
	defer s.Ctx.Close()
	return s.Count("wl_output"), s.Has("zxdg_output_manager_v1"), nil
}
