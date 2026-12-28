# Report: portal spike (step 0 of the KDE/GNOME plan)

As of 2026-12-28 · plan `docs/plans/2026-12-28-kde-gnome-backend.md` · **KDE: passed. GNOME: not run yet.**

## Setup

A QEMU VM with Arch Linux and Plasma 6.8.4 (KWin 6.8.4, xdg-desktop-portal 1.22.2, xdg-desktop-portal-kde 6.8.4,
libei 1.6.0), software rendering, 1280x800. A throwaway Go program without cgo (`work/`, local only) opens both portals
and speaks the EI protocol itself. "Hardware" input comes from QEMU as a relative virtio mouse and keyboard, so it takes
the normal way through the kernel and libinput; injected input comes from our program.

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

## What the backend must do because of it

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

## Not covered

Whether the pointer visibly flickers on the way back, smooth scrolling, the feel of the pointer, a touchpad, a real
graphics card, real standby, weeks of use, versions before 6.8.4, a start without an app id, whether a used token is
refused, and the run between two machines through `visit`. Remains: the same run on GNOME.
