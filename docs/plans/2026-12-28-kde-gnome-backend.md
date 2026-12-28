Status: in progress – step 0 (`docs/reports/2026-12-28-portal-spike.md`), steps 1 to 6 done (2026-12-28); next: step 7

# Plan: mouse and keyboard on KDE and GNOME

As of 2026-12-28 · seamwalk 0.7.0 · open items O597, O284 · follows `docs/decisions/2026-12-08-own-input-core.md`

## Goal

A KDE Plasma or GNOME machine sends its mouse and keyboard over the edge and receives a visit, like a Hyprland machine
today. Today it takes part only in clipboard, files and dictation. `visit`, `wire` and the network protocol stay as they
are; a neighbor on 0.7 needs no update for it.

## Approach

One backend for both desktops through the desktop portals, in Go without cgo:

- **Sending:** portal `org.freedesktop.portal.InputCapture`. We set pointer barriers at the edges; the compositor
  captures when the pointer hits one and delivers the input over a socket (EI protocol of libei).
- **Receiving:** portal `org.freedesktop.portal.RemoteDesktop` with `ConnectToEIS`. We inject over the same protocol.
- **New packages:** `internal/input/ei` (EI wire protocol, client side) and `internal/input/portal` (D-Bus sessions,
  implements `input.Backend`). D-Bus goes through `godbus`, which we already use for the tray.
- **Choice at start:** wlroots protocols present → today's `internal/input/wayland`; otherwise KDE or GNOME → `portal`.
  Hyprland and Sway change nothing.

Rejected:

- **libei through cgo:** ends the static build. The part of the protocol we need is small (handshake, seat, device,
  pointer, absolute pointer, button, scroll, keyboard).
- **Foreign Go code:** we found no complete, mature client. `bnema/libei-go-bindings` needs cgo, `robotgo` only injects,
  `HunterEwok/cbb` only sends keys and is AGPL-3.0-only. They stay reading material, like lan-mouse in `pruefstand/`.
- **uinput/evdev:** needs root or a group membership and bypasses the consent of the desktop.
- **The compositors' private D-Bus interfaces** (`org.gnome.Mutter.*`, `org.kde.KWin.EIS.*`) in the product: not stable
  and without consent. The tests use them (step 6).

## Which versions

Read in the sources of the versions named; "asks" means the consent dialog for capturing.

| Desktop | Capture and inject | Capture consent is remembered |
|---|---|---|
| KDE Plasma | from 6.1 | in 6.7.0, not in 6.6.5 |
| GNOME | from 45/46 | in 51.0, not in 50.0 |

The portal itself needs xdg-desktop-portal 1.21.1 or later for remembering.

**Decided (Lippi, 2026-12-28):** support Plasma 6.7+ and GNOME 51+. Older versions run with a warning in
`check`, because they ask at every start of the service. Ubuntu 26.04 LTS (GNOME 50) falls into that group.

## What differs from Hyprland

Findings from mutter 51.2, KWin 6.8.3, both portal backends and the field reports of Deskflow and lan-mouse. Each one
was read in code or in a report; step 0 measured all but 7 and 10 (of 9 only the registration). 12 to 15 came out of
step 0.

| # | Finding | Consequence for the backend |
|---|---|---|
| 1 | A barrier always captures. There is no "only watch" (`EdgeWatch`). | For the way back, take the capture, report `Cross` and release at once. |
| 2 | The visitor's injected motion does reach the barriers (mutter runs it through the same constraint code, KWin's spy sees every motion). | The way back is possible on both. Must be proven first, everything depends on it. |
| 3 | Setting barriers suspends a running capture and needs `Enable` again. `visit` calls `SetEdges` during a visit, under its lock. | `SetEdges` only stores the wish; a worker applies it, during a capture only after it. No D-Bus call under the lock of `visit`. |
| 4 | GNOME closes every session when the screen locks and refuses new ones until unlock. A restore token tried in that time is spent, then the dialog comes back (Deskflow #9845). | Watch the lock state, wait for the unlock, then restore once. While locked: `input=no`. Retries with backoff (GNOME leaks per failed attempt). |
| 5 | KWin's capture filter runs before its lock-screen filter; nothing in the capture code asks for the lock. | On lock, release and disable ourselves, otherwise a password typed there could go to the neighbor. |
| 6 | GNOME sends no modifier state while capturing. A wlroots receiver needs it (`virtual-keyboard` takes modifiers only explicitly). | Compute modifiers from the keys and the keymap the compositor hands us, and send them as `Mods`. |
| 7 | An injecting client cannot set modifiers or a keymap; both come from the receiving desktop. | On KDE/GNOME the visitor types with the **receiver's** layout. The ping leaves `keymap` out. Modifiers held on entry are pressed as keys and released at the end. |
| 8 | Restore tokens are valid once; each start returns a new one. | Write it to `portal.json` (0600, atomically) right after `Start`, before anything else. |
| 9 | The portal knows a program by its app id: from a unit named `app-ID.service` or by registering an installed `.desktop` file. `seamwalk.service` gives neither, so all such programs share the empty id. | Register as `seamwalk` (the desktop file is in the package) as the first call on our own D-Bus connection. A build without the package installed falls back to the empty id, with a hint in `check`. |
| 10 | Deskflow #10248: on GNOME 50 a capture sometimes never ends; mouse, keyboard and even the switch to a console are dead until the program is killed. Cause unknown. | Every release has a deadline, see below. |
| 11 | Both desktops have their own brake: Super+Shift+Esc (default on both). | Treat it as `Lost`, re-enable afterwards. Name it in `check` and the README. On GNOME do not promise it, see 12. |
| 12 | GNOME: after one held key (key repeat) the desktop's brake is dead for the rest of the session; mutter counts repeats as presses. | Our own brake (Pause, three times Esc) must work on the capture connection alone. `check` names ours, not the desktop's. |
| 13 | GNOME refuses barriers unless the session is disabled, and the old ones are gone. | The worker of 3 always runs `Disable`, `GetZones`, set, `Enable` and checks `failed_barriers`. |
| 14 | GNOME: the sessions close 10 to 300 ms before the lock signal. A click on the sharing sign in the top bar closes remote control without any lock. | After `Closed` wait 1 s for the lock state. Locked: restore after the unlock. Not locked: the user's wish, stay off and say so. |
| 15 | gnome-shell 51.2 can crash when a client reconnects around a monitor change (mutter #5327). | Keep the connection over monitor changes, never reconnect within a second of one. |

## Rules that must hold

They become ledger rows in `verify/ledger.tsv` with mutations:

1. **`portal-release`:** the local mouse always comes back. After `Ungrab`, the release is confirmed within 1 s, or the
   session is closed, or the D-Bus connection and the EI socket are closed. A capture without a visit (`visit` does not
   answer, service busy) ends the same way.
2. **`portal-lock`:** while the screen is locked, no event leaves this machine.
3. **`portal-ready`:** `input=yes` only if both sessions stand and the screen is unlocked. Without capture there is no
   way back, so injecting alone is not enough.
4. **`portal-held`:** after the end of a visit no injected key or button stays down, also when the session dies.
5. **`portal-token`:** a token is never tried while locked, nor before the lock state has settled after `Closed`, and
   never twice.
6. **`ei-frames`:** broken, truncated or oversized EI messages end the connection with an error, never with a panic or a
   hang (fuzz target `FuzzRead` in `internal/input/ei`).

## Change to the core

One addition to `internal/input`, optional like `Keymapper`:

```go
// Readier is a backend that needs consent or loses its access for a while (portal, lock screen).
type Readier interface {
	// Ready says whether the mouse can cross in both directions right now; otherwise why not, in one sentence.
	Ready() (ok bool, why string)
	// ReadyChanged delivers a signal on every change.
	ReadyChanged() <-chan struct{}
}
```

- `pingMeta` reports `input=no` while not ready; a change pings at once (`kickNet`). The neighbors close their edge with
  what they already know.
- `Open` returns at once, also while the dialog waits for an answer; the service starts without the mouse.
- Losing the session is not the end of the service: `Events()` stays open, the running visit ends through `Lost`.
- A visit received while the session goes away needs an end from this side too: `Inject` returns an error today that
  `visit.inject` ignores. It has to end the visit.

## Steps

Each step ends with a green `./check.sh` and its own PR.

### Step 0 – Spike on real desktops (decides whether the rest is built)

Throwaway program in `work/`, one QEMU VM at a time (Arch: Plasma 6.8, then GNOME 51), with a relative virtio mouse,
because a tablet reports absolute positions. A VM has the real dialogs and the real lock screen. Answers:

- Does injected motion trigger the barrier, and does the way back work without a visible flicker? (finding 2)
- Does entry work with the absolute pointer without a screencast? Fallback: relative motion into the corner, then to the
  place.
- Do barriers survive a change (`Disable`, set, `Enable`) in the same session? lan-mouse recreates the session on GNOME;
  the code of 51.2 reads as if that is no longer needed.
- What happens on lock, unlock, sleep and monitor change on both? (findings 4, 5)
- Does the token hold over a restart of the service, with our app id? (findings 8, 9)

**Stop rule:** if the way back does not work on a desktop, that desktop gets sending only or is dropped, and the plan is
changed before step 1. Result: `docs/reports/…-portal-spike.md` and the decision `docs/decisions/…-portal-backend.md`.

### Step 1 – EI protocol (`internal/input/ei`) – done 2026-12-28

Reader and writer, handshake, object table, sender and receiver role, ping/pong, keymap by file descriptor. Plus a fake
EIS server in Go for the tests, itself checked against the real libei client (`ei-debug-events --socketfd`). Fuzz
target.

Result: the package passes its tests under the race detector, `FuzzRead` ran 40 s (about 540,000 inputs) without a
finding, and the ledger rows `ei-frames` (16 planted faults) and `ei-held` (8) catch every fault. The same package also
ran in the VMs against the real compositors, KDE Plasma 6.8.4 and GNOME 51.2: moving, clicking, typing, both kinds of
scrolling, capturing keys, buttons and wheel, 80 and 120 captures in a row, and a held key is let go when the connection
closes. These VM runs are done by hand and are not part of `./check.sh`.

### Step 2 – Sessions (`internal/input/portal`) – done 2026-12-28

App id, both sessions, consent, tokens, lock state, `Readier` and its use in `node`. Tests against a fake portal on a
private D-Bus. After this step the ping says correctly when the machine is ready; the mouse does not move yet.

Result: the service uses the backend only with `SEAMWALK_PORTAL=1` until the mouse moves. The ledger rows `portal-ready`
(18 planted faults), `portal-token` (9) and `input-ready` (6) catch every fault. The real service ran by hand in the VMs
on KDE Plasma 6.8.4 and GNOME 51.2: after the first consent it came back without a dialog after locking (also for 0.2 s),
a restart, `kill -9`, a start while locked, a killed portal and a new resolution. Switching it off in the desktop or
refusing keeps it off until a restart. New on KDE:

- The capture dialog leaves "Allow … without asking next time" unticked. Without the tick KDE asks at every start; the
  log says so, `setup` and the page must say it before the dialog appears (step 5).
- KDE closes the session before it answers a refusal. Taken literally, that reads as "switched off".

### Step 3 – Receiving – done 2026-12-28

`Warp`, `Inject`, held modifiers, scroll in both forms (steps and smooth), `EdgeWatch` with immediate release. First
real use: Hyprland visits KDE and GNOME.

Result: a visit works on both desktops. In the VMs (KDE Plasma 6.8.4, GNOME 51.2) a simulated neighbor drove the real
backend and the real visit controller: 60 visits in a row from the left and 40 from the right per desktop, all entered and
all came back; typing into an editor, Shift and Control held on arrival, clicking, the wheel and smooth scrolling;
locking during a visit ended it, and nothing reached the lock screen; a new resolution during a visit moved the edge
along. The first real use from a Hyprland machine over the network is still open and comes with the trial of step 7. New
ledger rows `portal-held` (11 planted faults) and `portal-way-back` (17). New findings:

- GNOME's hot corner holds the pointer on the topmost 32 pixels at the left before our barrier sees it. Entries keep
  48 pixels away from the ends of the edge; a visitor who moves into that corner gets back a bit further down.
- GNOME does not notice a pointer that already lies on a barrier when it is set. The visitor enters only once the way
  back stands (12 to 120 ms, measured on KDE).
- GNOME sends motion with invalid numbers when a visitor enters; they count as 0.
- After our own release no desktop confirms on D-Bus; the stop on the EI connection is the confirmation.
- KDE shows its message "Input Capture Started" at a way back. seamwalk cannot switch it off; it belongs into the
  texts of step 5.
- KDE takes up to half a second to drop the barriers after a visit when the machine is very busy; a visitor who
  returns within that time waits for it.

### Step 4 – Sending – done 2026-12-28

Barriers on the outermost monitor of each side (share the geometry of `wayland/outputs.go`), `Cross` with side and share
from barrier and cursor position, events only between the matching start and stop (activation id), key repeats dropped,
modifiers from the keymap (checked against `xkbcli`), `Lost`, our own brakes, the release deadline. Chain A → B → C with a KDE or GNOME
machine in the middle.

Result: a KDE and a GNOME machine send their mouse and keyboard. In the VMs (KDE Plasma 6.8.4, GNOME 51.2) the machine's own
mouse left over the edge and came back, 24 of 24 times each; typing with Shift held before and during the visit, clicking
and the wheel; our own brakes (Pause, three times Esc); KDE's own brake; a neighbor that is off; locking during a visit (the
password went into the lock screen, not to the neighbor); killing the program during a visit (the mouse came back); a
chain A → B → C with KDE or GNOME in the middle. Then two real services, KDE and GNOME, paired with each other over the
network: visits in both directions with typing. New ledger row `portal-send` (27 planted faults). New findings:

- Finding 6 is only half true: GNOME sends no modifiers with the captured input, but its remote control connection
  reports them all the time, also during a capture. So nothing is computed from the keymap, and layouts of any kind work.
- The desktop does not say that a mouse button is held when the pointer touches the edge, and it does not see the
  button go up during the capture. A window dragged over the edge stuck to the mouse afterwards. Now letting go ends the
  visit and drops the window at the edge, where both desktops then tile it.
- A capture can end for one device only; the other stays captured. The backend then releases it itself.
- Two machines crossing the same edge toward each other in the same moment left the mouse of one of them captured. That was
  a gap in `visit` for every desktop, and is closed there.
- A held letter key is typed over there once more, because its repeat looks like a press. This stays.

The service still uses the backend only with `SEAMWALK_PORTAL=1`: without the explanations of step 5, an update would
surprise KDE and GNOME users with two unexplained permission dialogs. The variable goes with step 5.

### Step 5 – What the user sees – done 2026-12-28

- `seamwalk check`: portal version, consent missing, app id empty, version that asks every time, own brake shortcut.
- `seamwalk setup` and the page say **before** the dialog appears that the desktop will ask twice (capture, remote
  control) and what to click: on KDE tick the box in the capture dialog, on GNOME turn on the switch in both. On KDE also
  how to silence the message "Input Capture Started" (its settings button).
- The backend no longer needs `SEAMWALK_PORTAL=1`.
- Map and status show why a machine is not ready ("waiting for consent", "screen locked").
- README with its translations, `AGENTS.md`, `floorplan/`.

Result: checked by hand in both VMs (Plasma 6.8, GNOME 51) with the real service, `setup --mouse`, `check`, `status` and
the page. Found and decided on the way:

- Explaining is not enough if the dialogs come at the first start after an update. So the desktop is asked only after
  the user agreed in seamwalk; a refusal takes that back, and nothing asks at the next login. Ledger row `portal-consent`.
- After a refusal or the desktop's own switch, agreeing again works at once; until now it took a service restart.
- KDE's first dialog has its box ticked, the second one does not. Without it, KDE asks again at every login, and `check`
  says so. KDE also shows "Remote Control Started" at login.
- Neighbors hear the reason (`input_reason` in the ping) and show it under the map; on the card there was no room.
- At every start the log said for a moment that the lock state is unknown; while the question is under way, the reason is
  now only that we wait.

### Step 6 – Automatic run – done 2026-12-28

`tests/headless-portal.sh`: headless `gnome-shell` and virtual `kwin_wayland` in Podman containers. The consent dialog
cannot be clicked there, so a small test portal answers it and passes through to the compositors' private interfaces. It
drives the scenarios of `tests/headless.sh` that apply (back_and_forth, lock, monitors, corner, hold, esc). A headless
gnome-shell does not close sessions on lock (`main.js` exempts it), so the test portal closes them itself there. The real
portals with their dialogs and the real GNOME lock stay a hand check, collected in one open item like O743.

Result: one container holds a KDE and a GNOME, and visits go from one to the other over the packages `visit` and
`input/portal`, both directions at once, in about a minute. What came out differently, and what it found:

- **No test portal.** The real portals run in the container. Both skip their dialog for a permission stored earlier, so
  the test writes such a permission into the desktop's permission store (`tests/headless/portal/seed.go`). That covers
  more than a stand-in: the tokens, their renewal at every start and both portal backends are the real ones.
- **The real GNOME lock screen** runs too. A headless shell only leaves it out, so the test loads it, and closes the
  remote sessions with the same lines as `main.js`. On KDE the lock is real and only its password window is replaced.
- **A fault in seamwalk, fixed:** if the pointer of a GNOME machine had been pushed into its top left corner (that is how
  the overview opens), a visitor arrived in that corner instead of halfway down the edge and found no way back. GNOME
  lets the first jump out of its corner move along one axis only; the entry now jumps twice (scenario `parked`). Right
  after a login the pointer lies there by itself, and our own edge could swallow the jump: 5 of 12 first visits had no
  way back, now 0 of 12. The entry repeats after such a capture.
- **mutter #5327 reproduced:** a program that connects right while the monitors change crashed gnome-shell 51.2 in 3
  of 16 runs (`eis_seat_destroy: Assertion "device list not empty"`). A standing connection survived every run
  (scenario `stress`), which confirms finding 15. The scenario `reconnect` provokes the crash and is not in the default.
- One run against the packages of the day (`NEWEST=1`) is part of the check before a release.
- Still by hand: the dialogs themselves, a login with GDM or SDDM, a real monitor being unplugged.

### Step 7 – Release

First as a trial: `check` calls the backend new and names its limits. The note goes once both desktops ran on real
hardware for two weeks without a stuck capture (finding 10).

## Limits that stay

- The visitor types with the receiver's layout on KDE and GNOME. Matching characters across layouts would be a step of
  its own (KWin 6.8 accepts characters directly, mutter 51.2 does not).
- A locked GNOME machine cannot be visited: the desktop allows it to nobody. Unlock it at its own keyboard.
- The desktop shows its sign for remote control while the session stands.
- Sender on KDE/GNOME: pointer speed follows the sender's acceleration, on Hyprland the raw motion is sent.

## Not in this plan

- **Clipboard on GNOME:** the clipboard portal hangs on the same session and could close the gap (GNOME has no
  data-control). Good follow-up after step 3.
- **Dictation on KDE without `ydotool`:** KWin 6.8 takes text over EI, umlauts included. Follow-up.
- **X11:** needs XInput2/XTest, a backend of its own.
- **Touch and gestures.**

## Risks

| Risk | Answer |
|---|---|
| Stuck capture on GNOME, cause unknown | Rule 1, own D-Bus connection, two weeks on real hardware before the trial note goes |
| gnome-shell crashes on reconnect (mutter #5327) and takes the session along | Finding 15; `tests/headless-portal.sh stress` checks it, `reconnect` shows whether a newer GNOME still crashes |
| Behavior changes between desktop versions | Pinned container images plus one run against the newest |
| No KDE or GNOME machine in daily use here | VMs find protocol faults, not the feel; a real machine is needed for step 7 |
| Users decline the dialog | The service goes on without the mouse, `check` names the way back to the question |

## Decided (Lippi, 2026-12-28)

1. **Versions:** officially only Plasma 6.7+ and GNOME 51+.
2. **Order:** spike both, then build KDE first; it keeps its sessions over a lock, and we found no report of a stuck
   capture there.
3. **Machine:** step 0 runs in VMs. The trial of step 7 needs a real machine; which one is open.

## Sources

- Portals: `org.freedesktop.portal.InputCapture` (version 2), `RemoteDesktop`, `Clipboard` in xdg-desktop-portal 1.22.1
- EI protocol: `proto/protocol.xml` in libei 1.6.0
- mutter 51.2: `meta-input-capture-session.c`, `meta-eis-client.c`, `meta-seat-impl.c`, `meta-dbus-session-manager.c`;
  gnome-shell 51.0: `main.js`, `sessionMode.js`; xdg-desktop-portal-gnome 50.0 and 51.0: `inputcapture.c`
- KWin 6.8.3: `src/plugins/eis/`, `src/input.h`; xdg-desktop-portal-kde 6.6.5, 6.7.0, 6.8.3: `inputcapture.cpp`
- Field reports: <https://github.com/deskflow/deskflow/issues/9845>, <https://github.com/deskflow/deskflow/issues/10248>,
  <https://github.com/deskflow/deskflow/discussions/7499>, <https://gitlab.gnome.org/GNOME/mutter/-/issues/5327>, <https://github.com/feschber/lan-mouse/issues/316>
