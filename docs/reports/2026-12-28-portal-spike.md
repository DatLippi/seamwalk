# Report: portal spike (step 0 of the KDE/GNOME plan)

As of 2026-12-28 · plan `docs/plans/2026-12-28-kde-gnome-backend.md` · **KDE: passed. GNOME: passed, with two conditions
for the backend (restore only after the unlock, own release instead of the desktop's brake).**

## Setup

One QEMU VM per desktop, Arch Linux, software rendering, 1280x800, xdg-desktop-portal 1.22.2, libei 1.6.0:

- Plasma 6.8.4 (KWin 6.8.4, xdg-desktop-portal-kde 6.8.4)
- GNOME 51 (gnome-shell 51.2, mutter 51.2, xdg-desktop-portal-gnome 51.0)

A throwaway Go program without cgo (`work/`, local only) opens both portals and speaks the EI protocol itself; the same
binary ran on both desktops. "Hardware" input comes from QEMU as a relative virtio mouse and keyboard, so it takes the
normal way through the kernel and libinput; injected input comes from our program.

## Results on KDE

| Question | Result |
|---|---|
| Hardware mouse against the edge | captured; motion, buttons and keys arrive, the keymap comes along |
| **Injected mouse against the edge (way back)** | **triggers the barrier; `Release` answers in under 1 ms** |
| 240 ways back in a row, 8 ms between motions | none got stuck |
| Entry with the absolute pointer, no screencast | works, one region per monitor |
| Barriers changed during a capture | the capture ends (`Deactivated`, `Disabled`); after `Enable` the same session works on |
| `Disable`, then `Enable` without new barriers | works, same session |
| Desktop brake Super+Shift+Esc | ends the capture; `Enable` in the same session works again |
| Two monitors | the barrier on the outermost edge fires, the inner border lets the pointer through |
| Monitor or resolution change | `ZonesChanged` and `Disabled`; zones, barriers and `Enable` are needed again; the absolute device is replaced |
| Program killed during a capture | mouse and keyboard are back at once; nothing typed during the capture reached the local window |
| Program killed while an injected key is down | KWin releases the key |
| Consent after restarting the program, after a reboot, and started while locked | restored without a dialog, each time with a new token |
| Suspend and wake (in the VM) | the session survives, capture works after unlocking |
| Wheel | captured as `scroll_discrete`, 120 per notch; ten notches injected scroll KWrite by 30 lines |
| Consent dialog refused (Esc) | `Start` answers with response 1; the program goes on and can ask again |
| App id through `Registry.Register` with an installed desktop file | works, the dialogs name "seamwalk" |

## Results on GNOME

| Question | Result |
|---|---|
| Hardware mouse against the edge | captured; motion, buttons, wheel and keys arrive, the keymap comes along |
| **Injected mouse against the edge (way back)** | **triggers the barrier; `Release` answers in under 1 ms** |
| 239 ways back in a row, 8 ms between motions | none got stuck |
| 12 releases while a key is held and repeats | none got stuck |
| Entry with the absolute pointer, no screencast | works, one region per monitor |
| Barriers set while capturing or merely enabled | **every barrier is refused** (`failed_barriers`), and the old ones are gone |
| `Disable`, set, `Enable` | works, same session |
| Desktop brake Super+Shift+Esc | works in a fresh session; **dead for the rest of the session once a key was held** (see 2 below) |
| Two monitors, monitor or resolution change | as on KDE; during a capture it ends with `Deactivated` and `ZonesChanged` |
| Program killed during a capture | mouse and keyboard are back at once |
| Program killed while an injected key is down | the key is released |
| Lock during a capture | both sessions are closed at once; the next key lands in the password field, not with us |
| Restore while locked | remote control: refused at `CreateSession`, the token survives; capture: `Start` fails and **the token is spent**, the dialog comes back |
| Lock and unlock, restore on the unlock signal, 3 times | ready again within 0.4 s, no dialog |
| Suspend and wake (in the VM) | locks the screen, so the sessions close; after unlocking they are restored without a dialog |
| Consent after restarting the program and after a reboot | restored without a dialog, each time with a new token |
| Click on the orange sharing sign in the top bar | closes the remote control session at once; capture stays; the token still works |
| Consent dialog refused | `Start` answers with response 1; the capture dialog ignores Esc and needs "Cancel" |
| Injected wheel, injected Shift | ten notches scroll by about 26 lines; Shift+A gives "A" |

## What the backend must do because of KDE

1. **Let go on lock. Confirmed, not only read:** while KDE is locked, a running capture goes on and takes every key; what
   is typed for the password field goes to the capturing program instead. A capture even **starts** while the screen is
   locked. The backend must release and disable on `ActiveChanged` of `org.freedesktop.ScreenSaver` and enable only after
   the unlock.
2. **A locked KDE machine can be visited:** injected keys reach the password field and unlocked the session.
3. **Send releases ourselves after the brake:** Super and Shift arrive as pressed, their releases never come.
   `visit.endReceive` releases held keys on the other side already; the backend must not count on the events.
4. **Drop key repeats:** a held key arrives as repeated presses, every 40 ms after the delay.
5. **Modifiers come after the key** that changes them, and once at the start of each capture.
6. **`cursor_position` lies outside the zone** (for example x = -80); clamp it before computing the share along the edge.
7. **Two dialogs:** the one for remote control has "without asking next time" ticked, the one for capturing does not. The
   hint before the dialogs must say so, otherwise KDE asks again at every start.

## What the backend must do because of GNOME

1. **Never restore while locked.** The sessions close *before* the lock signal comes, 10 ms on a lock and 300 ms on
   suspend. So after `Closed` wait for the lock state to settle (1 s), then restore only when unlocked. `Closed` without a
   lock means the user clicked the sharing sign: stay off and say so, instead of switching it on again.
2. **Do not count on the desktop's brake.** mutter counts pressed keys and lets the brake act only at zero. A key repeat
   counts as another press, its release only once, so after one held key the counter never returns to zero. `Disable` and
   `Enable` do not reset it, a new session does. Read in `meta-input-capture-session.c` (51.2, unchanged in the main
   branch on 2026-12-28) and measured. Our own brakes (Pause, three times Esc) and `Release` are not affected, because the
   events keep reaching us. This could explain why Deskflow users (#10248) find the shortcut dead; it does not explain why
   the capture hangs in the first place.
3. **Barriers only while disabled:** `Disable`, `GetZones`, set, `Enable`. KDE is less strict, one
   order for both is enough. Check `failed_barriers` every time.
4. **After the brake only `Deactivated` comes,** no `Disabled`, and the devices are gone. Every end we did not ask for
   needs an `Enable`.
5. **No modifier state on the capture connection** (known, mutter #3375). The connection for injecting does report it,
   also for the hardware keyboard; computing it from the keys stays the plan, this is a cross-check.
6. **Key repeats arrive here too** (every 30 ms) and must be dropped.
7. **Two dialogs with one switch each:** both have "Remember" ticked, but "Share" stays grey until the switch is on. The
   dialog for remote control does not name seamwalk. The hint before the dialogs must describe both.
8. **The orange sharing sign stays in the top bar** as long as the machine can be visited.

**Known crash of gnome-shell 51.2** (mutter #5327, reported 2026-12-23 with lan-mouse: reconnecting around a monitor
change ends the whole GNOME session). A stress run of one minute, 155 clients killed and restarted during 188 resolution
changes, did not crash the shell, but twice logged the message that precedes the crash in the report ("EIS: Failed to add
device, disconnecting client"). So the risk is real: keep the connection over a monitor change, reconnect seldom, and
never within a second of one. (Later the same day `tests/headless-portal.sh reconnect` reproduced the crash itself: a client
connecting right while the monitors change, in 3 of 16 runs.)

## Not covered

Whether the pointer visibly flickers on the way back, smooth scrolling, the feel of the pointer, a touchpad, a real
graphics card, real standby, weeks of use, versions other than the two above, a start without an app id, and the run
between two machines through `visit`.
