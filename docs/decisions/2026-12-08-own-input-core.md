# Decision: own input core instead of lan-mouse

Date 2026-12-08. Status: decided by Lippi (direction), implementation under way.

## What

seamwalk captures mouse and keyboard itself and plays them back itself. On Hyprland/wlroots this happens through
Wayland protocols (layer-shell, pointer-constraints, relative-pointer, virtual-pointer, virtual-keyboard) in pure Go.
lan-mouse is no longer a dependency and is not installed.

## Why

- The edge lock (`hold`, `toggle`) was possible in lan-mouse only as a hack through the active flag of the neighbor
  client. Twelve judge rounds kept finding new edge cases, because "who has the mouse" lived in two places.
- Mouse Without Borders is one process that owns capture, edge logic, lock and clipboard. That is the model.
- The spike (`work/2026-12-08-seamwalk-spike/ERGEBNIS.md`) shows: mouse, keys, modifiers, scroll, entry and way back
  work between two real machines in Go, without C.

## Consequences

- Interface `internal/input` with `Capture` and `Emulate`; one adapter per desktop (Hyprland/wlroots first; GNOME/KDE
  through portals, X11 through XInput2/XTest later).
- The edge logic belongs to the core: `hold` means not creating the edge strip.
- The line protocol of the spike becomes a frame format over the existing mTLS channel.
- The lan-mouse adapter stays as dormant code, not in the package, not installed; it comes back only if Lippi
  explicitly wants it for a desktop (then as a checkbox in the settings).

## Rejected alternatives

- Keep lan-mouse and contribute `lock/unlock` upstream: waiting time, foreign code on the machine, against Lippi's wish.
- Deskflow/Input Leap: their own pairing, no relation to our channel.
