package wayland

import (
	"github.com/datlippi/seamwalk/internal/input/wayland/wl"
)

// Required are the protocols the backend needs.
var Required = []string{
	"wl_compositor", "wl_shm", "wl_seat",
	"zwlr_layer_shell_v1", "zwp_pointer_constraints_v1", "zwp_relative_pointer_manager_v1",
	"zwlr_virtual_pointer_manager_v1", "zwp_virtual_keyboard_manager_v1",
}

// ShortcutsInhibit suppresses the desktop's keyboard shortcuts while the keyboard is passed on. Optional: without it,
// shortcuts like SUPER+… also fire on the sending machine and never reach the other one.
const ShortcutsInhibit = "zwp_keyboard_shortcuts_inhibit_manager_v1"

// HasShortcutsInhibit says whether the compositor offers ShortcutsInhibit.
func HasShortcutsInhibit() (bool, error) {
	s, err := wl.Connect()
	if err != nil {
		return false, err
	}
	defer s.Ctx.Close()
	return s.Has(ShortcutsInhibit), nil
}

// Probe connects to the compositor briefly and names the missing protocols. It creates neither strips nor virtual
// devices, so it does not touch mouse or keyboard.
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

// Monitors names the number of monitors and whether the compositor reveals their position (xdg-output). Without the
// position seamwalk cannot bind the edge strips to the outermost monitor.
func Monitors() (n int, placed bool, err error) {
	s, err := wl.Connect()
	if err != nil {
		return 0, false, err
	}
	defer s.Ctx.Close()
	return s.Count("wl_output"), s.Has("zxdg_output_manager_v1"), nil
}
