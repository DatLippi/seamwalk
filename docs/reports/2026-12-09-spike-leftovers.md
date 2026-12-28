# Spike leftovers: keymap, repeat, Esc, lock, monitors (2026-12-09)

Step 4 of the plan `docs/plans/2026-12-08-own-core.md` (open item O283). Checked on two invisible Sway instances
(`WLR_BACKENDS=headless`, pixman) with the real Wayland backend and the real `visit.Controller`, test setup
`tests/headless.sh`. Not checked on real hardware.

## Setup

- Sway A (sender) and Sway B (receiver), each with its own `XDG_RUNTIME_DIR` with a short path (socket limit 108 bytes).
- `tests/headless/seat`: gives each Sway a virtual keyboard (keymap via `xkbcli compile-keymap`) and a pointer;
  without a keyboard at the seat the visit aborts with a protocol error.
- `tests/headless/window`: large window on B, records every key with time, modifiers, keymap, repeat rate and focus.
- `tests/headless/lock`: ext-session-lock client (bindings generated with go-wayland-scanner).
- `tests/headless/visit`: A pushes the pointer into the edge strip, the visit runs over the real backends.

## Findings

| Leftover | Result | Change |
|---|---|---|
| AltGr with different keymaps | A `de`, B `us`: before, AltGr+Q did not arrive on B as `@`, Z/Y were swapped. Now correct. | The keymap travels along (frame kinds 9/10, gzip, at most 256 KiB packed, 1 MiB unpacked); B uses it for the visit and returns to its own afterwards. Only to peers that report `keymap=yes` in the ping. |
| Own keymap overwritten | After the first visit B took the foreign keymap for its own. | Flag `foreign` in the backend: the keymap event of the keymap it set itself does not count as its own. |
| Key repeat over there | The receiver does the repeat at its own rate; a key held for 1.2 s repeats on B and stops on release. | none |
| Esc loss | 30 of 30 Esc arrived (after clicks and scrolling). The losses from the spike could not be reproduced; the first failed runs in the test were due to focus in the test setup. | none |
| Re-capture of the lock | Real bug: Sway reports the leaving of keyboard focus from the previous visit late and activates the pointer lock only with focus. Every second visit ended at once ("capture from the desktop ended"). | Grace period `lockGrace` (400 ms) instead of ending at once; after keyboard focus the lock is requested again (`relock`), if it is missing after the grace period, once more, then the end. Three round trips green. |
| Lock screen on the sender | The visit ends, pointer back; after unlocking, across again. | none (the lock takes the pointer lock, `watch` ends the visit) |
| Lock screen on the receiver | Keys go into the lock field; after unlocking the way back appears again. | none |
| Several monitors | Real bug: monitors were read only at start. Two monitors with offset and scale, unplugging and plugging back in are now green. | `trackOutputs` follows globals; with xdg-output v2 the completion comes through `xdg_output.done`, so both done events count. Strips are rebuilt, during a visit only afterwards. |
| Panic in go-wayland | A keyboard leave for an already destroyed surface crashed go-wayland. | `wl.Session.dispatch` catches the panic and counts it (`Discarded`); test `TestDispatchSurvivesEventForDestroyedObject`. |

`tests/headless.sh` ran green three times in a row (all six scenarios), `./check.sh` with the headless step green.

## Mutations

- Ledger (`100x verify mutate`): `keymap-travels` 2/2, `frame-valid` 10/10, `visit-owner` 11/11,
  `monitor-edge` 4/4, `system-end-to-end` 3/3, `file-storage` 5/6 (the survivor "`..` let through" existed
  before).
- Headless (own list, calls through `tests/headless.sh`): 10 of 11 built-in bugs detected. Surviving:
  "no re-capture of the lock after keyboard focus": `watch` requests the lock once more after the grace period anyway
  and saves the visit. `relock` only makes the path faster; a test that tells the difference would have to measure
  times and would be flaky on headless Sway.
- `system-end-to-end`: the list still contained a bug in `internal/lanmouse` (deleted) and an old code snippet of the
  pairing; both updated.

## Not checked

- Real hardware: two machines with different keymaps, a real multi-monitor setup, a real lock screen (hyprlock),
  Hyprland instead of Sway. Manual probes stay in O291 and O294.
- Key repeat on a network jam: if the network jams longer than the repeat delay, the receiver repeats until the
  release arrives (named as a limit in the README).
- The ledger rows `channel-trust`, `edge-mode`, `clipboard-echo`, `trust-list-names`, `gui-access` (stale) and
  `pairing-session`, `pairing-protocol`, `tray-menu` (unproven) were already open before this work; their code is
  unchanged here.
