# Report: source review of lan-mouse

- **Source:** https://github.com/feschber/lan-mouse, cloned 2026-11-30, `main` @ `69958c6` (48 commits after `v0.11.0`)
- **Package:** Arch `extra/lan-mouse` 0.11.0-1, license GPL-3.0-only
- **Purpose:** core for seamwalk (this repo): pass mouse and keyboard across the screen edge to other machines.
- **Decision:** package dependency of seamwalk (see `docs/decisions/2026-11-30-lan-mouse-as-package.md`).

## Findings from the source

| Question | Answer | Where |
|---|---|---|
| Does it run under Hyprland? | yes, capture via layer-shell, sending via wlroots protocols | `README.md`, `input-capture/src/layer_shell.rs` |
| Other desktops | GNOME ≥ 45, KDE Plasma ≥ 6.1, wlroots (Sway, Hyprland, Wayfire), Windows, macOS | `README.md` |
| X11 | only as a receiver (gets controlled), cannot hand off itself | `README.md` |
| Encryption | DTLS (webrtc-rs); incoming connections only from approved certificate fingerprints | `config.toml` `[authorized_fingerprints]` |
| Controllable from outside | yes: Unix socket in `$XDG_RUNTIME_DIR`, one JSON line per message. Commands include `Activate(client, bool)`, `UpdatePosition`, `AuthorizeKey`, `SaveConfiguration`; events include `DeviceEntered`, `DeviceConnected`, `ConnectionAttempt` | `lan-mouse-ipc/src/lib.rs`, `connect.rs` |
| Set up without an interface | yes: `config.toml` (clients, side, port, fingerprints) and `lan-mouse cli`, service `lan-mouse daemon` | `README.md`, `config.toml` |
| Who is active right now | the receiver reports `DeviceEntered`; an `enter_hook` per client exists in 0.11.0, `leave_hook` only in `main` | `git grep leave_hook v0.11.0` is empty |
| Lock the edge | no function of its own; doable via `Activate(client, false/true)` over the socket | – |
| Clipboard | not present (only "copy fingerprint" in the GTK interface) | `lan-mouse-gtk/src/window/imp.rs` |

## What it means for seamwalk

- lan-mouse handles mouse, keyboard, layout and fingerprint approval; seamwalk controls it over the socket.
- Clipboard, files, dictation, status and edge lock are built by seamwalk itself.
- For "who is active" on leaving, 0.11.0 lacks `leave_hook`; either wait for 0.12, take `lan-mouse-git` (AUR), or
  assemble the state from the other side's `DeviceEntered`.
- X11 machines can only be controlled; that belongs in the seamwalk README.

## Still to try

1. Hyprland on machine-a hands off, machine-b receives; AltGr and F19 trigger the Hyprland binding over there.
2. Latency on the LAN and over the tailnet.
3. `Activate` over the socket fast enough for hold mode (goal under 50 ms).
4. Approve a fingerprint over the socket, without a GUI.

## Contributions to lan-mouse

None so far. What seamwalk needs from lan-mouse (e.g. `leave_hook`) goes as a contribution to the lan-mouse project and
is noted here.
