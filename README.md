<img src="internal/gui/web/icon.svg" alt="" width="72" height="72">

# seamwalk

<!-- languages:start -->
**English** · [Deutsch](README.de.md) · [Español](README.es.md) · [Português (BR)](README.pt-BR.md)
<!-- languages:end -->

<p align="center">
  <a href="docs/media/seamwalk-film.mp4"><img src="docs/media/seamwalk-film.gif" alt="seamwalk: one mouse and keyboard drive a 13″ notebook, a desktop and a 17″ laptop; typing, copy and paste and files follow across the seams" width="800"></a>
</p>

Mouse, keyboard, clipboard, files and dictation across several Linux machines – set up with a 6-digit code, as easy as "Mouse without Borders".

> **Test status:** On two real Hyprland machines, each with one monitor, moving over and back, the emergency brake (Pause and Esc three times), typing, scrolling, clicking, dragging, clipboard and files are confirmed
> (`docs/reports/2026-12-08-first-real-run.md`, latest with the state after judge round 2). **Checked in two invisible Sway desktops (`tests/headless.sh`), not yet on real hardware:** the keyboard layout traveling along (AltGr, Shift, Z/Y), key repeat, Esc after clicks and scrolling, crossing back and forth repeatedly, the lock screen on either side, several monitors including unplugging and plugging back in, crossing across a corner (out on the left, in at the bottom). **Checked only against simulations:** suppressing keyboard shortcuts during a visit, a shorter timeout after a Wi-Fi dropout. **Checked only in virtual machines and containers:** the mouse on KDE Plasma 6.8 and GNOME 51 (`docs/reports/2026-12-28-portal-spike.md`, `tests/headless-portal.sh`). X11 is still missing (see "Limits").

```
  ┌───────────┐    ┌───────────────┐    ┌─────────┐
  │ machine-b │ ◀▶ │ ▸ machine-a ◂ │ ◀▶ │ laptop  │
  └───────────┘    └───────────────┘    └─────────┘
```

- **Mouse across the edge, keyboard follows.** seamwalk does this itself, without an extra program: a narrow invisible band at the screen edge catches the pointer, and the stream runs over the same secured channel as everything else (Wayland: Hyprland and Sway; other wlroots desktops are not tested). Your keyboard layout travels along: the other machine types exactly as your own keyboard does, even if its layout is different (AltGr, Z/Y, Shift+2). The emergency brake brings the mouse back at once: Pause or Esc three times within one second (both can be configured).
- **Layout:** `seamwalk arrange laptop right` – the other machine sets the opposite side on its own. Across a corner works too: `seamwalk arrange laptop left --there bottom` (left here, bottom edge over there), if both run version 0.3.0 or later. One machine per edge: pairing and `arrange` refuse an occupied side, and `seamwalk check` names two neighbors on one edge left over from an older version.
- **Clipboard:** Ctrl+C here, Ctrl+V there; text and images (one format per copy: text if it is offered, otherwise the image – a table cell arrives as text), up to 20 MB, without echo. File lists (copied files) are neither sent nor accepted.
  Files copied in the file manager do not travel – use `seamwalk send` for those.
- **Files:** `seamwalk send vacation.jpg` lands in `~/Downloads/seamwalk/` on the machine where the mouse is – or was just now, on the one it last visited; with `--to NAME` you name the target yourself. Only you can read received files (folder 0700, files 0600), and a file gets its name only once it has fully arrived.
- **Dictation:** press the key, speak, press the key again – transcribed on the machine with the GPU (whisper.cpp), inserted where the mouse is. If that machine fails, your own machine transcribes.
- **Edge mode:** seamless, or locked and open only with a release key (hold or toggle). The edge to a single neighbor can have its own mode, including fully locked: for example, the laptop below stays seamless while the one on the left can only be reached with the key, or not at all. A locked edge applies only to the way from here: a neighbor may still come over, and the way back to the machine that is controlling this one stays open while it does. To turn a neighbor away, `seamwalk refuse` on the machine being controlled ends the visit at once and keeps that neighbor out for a while (5 minutes unless `--minutes` says otherwise); bound to a key, it is the emergency brake of the receiving side.
- **Interface:** `seamwalk gui` opens a window with a map (the whole network; drag any machine to any field to set the edges), pairing with a code, sending files, settings and checks; `seamwalk tray` puts an icon in the bar.
- **Status display:** `seamwalk status`, a Waybar module, notifications.
- **Shared lock:** if you lock the seat machine, the others lock too (`seamwalk lock`, e.g. from hypridle).

Run: `go build -o seamwalk ./cmd/seamwalk && ./seamwalk demo`

Checked: 2026-12-21 – `./check.sh`

## Trying it out without a second machine

```
./seamwalk demo
```

Starts two seamwalk nodes on this device, pairs them with a code and runs everything through once: clipboard there and back, an image, a file with a checksum, dictation via the other machine, the mouse crosses the edge and comes back, and a stranger is turned away. The mouse, keyboard, microphone and clipboard of this machine stay untouched; each step shows its time.

## Setup

Requirements: Linux with Wayland (Hyprland, Sway, KDE Plasma, GNOME; see "Limits") or X11, Go ≥ 1.27.5 to build. Under Wayland, seamwalk passes on and receives the mouse: on Hyprland and Sway with the wlroots protocols, on KDE Plasma (from 6.7) and GNOME (from 51) through the desktop portals, once you have allowed it there. Depending on the desktop: `wl-clipboard` and `wtype` (wlroots/Hyprland), `ydotool` (KDE/GNOME), `xclip` and `xdotool` (X11); on KDE/GNOME also a running `ydotoold`; `pipewire` for recording, `avahi` for finding machines on the home network, `whisper.cpp` for dictation, `xkbcli` (libxkbcommon) to take over the keyboard layout of a visiting machine.

Arch: `makepkg -si` in the repo builds and installs the package, including the systemd user unit `seamwalk.service`.

Without the Arch package (Debian, Fedora, openSUSE, Arch without makepkg): build seamwalk with `go build ./cmd/seamwalk`, copy it to `~/.local/bin`, then run `seamwalk setup --service` – it writes the user unit `seamwalk.service` to `~/.config/systemd/user/`.

Under Sway and under Hyprland without uwsm, `graphical-session.target` does not start; there the services run after login only if the session starts them, and they see the session variables (`WAYLAND_DISPLAY`, `HYPRLAND_INSTANCE_SIGNATURE`) only after `import-environment`. One line in the session configuration does both (`exec` instead of `exec-once` in Sway):

```
exec-once = systemctl --user import-environment WAYLAND_DISPLAY HYPRLAND_INSTANCE_SIGNATURE SWAYSOCK XDG_CURRENT_DESKTOP DISPLAY && systemctl --user start seamwalk
```

`seamwalk setup` and `seamwalk check` tell you when this is needed.

On each machine:

```
systemctl --user enable --now seamwalk
seamwalk setup        # firewall proposal, key bindings; KDE and GNOME: permission for the mouse
```

On KDE and GNOME the desktop itself asks whether seamwalk may share mouse and keyboard, with two dialogs. seamwalk lets it ask only after you agreed: in `seamwalk setup` (only this step: `seamwalk setup --mouse`) or with the button on the overview page. Both say before what to click. On KDE tick "Allow the application to do this without asking next time" in both dialogs, in the second one the box is empty at first; on GNOME turn on the switch in both. If you decline, clipboard, files and dictation work without the mouse, and seamwalk does not ask again by itself. `seamwalk check`, `seamwalk status` and the map say why the mouse cannot cross somewhere.

Pairing – on machine A:

```
seamwalk pair
```

A shows a code in large digits and its address. On machine B:

```
seamwalk pair 192.0.2.10        # or the name, if mDNS finds it (seamwalk find)
  Where does the other machine (192.0.2.10) stand as seen from here? [left/right/top/bottom] (right)     # proposal: first free side
  Code from 192.0.2.10: 481207
```

Afterwards both know each other permanently and both show the map. Nothing is saved until both sides agree; if one of them refuses, neither keeps anything, and the code remains valid. A machine with the same name as your own is refused (then change `name` in config.json), and so is a new machine under a name that is already paired. If it is the same machine, only reinstalled, use `seamwalk pair --replace` on the side with the old entry. The code is valid for two minutes, only once, and is locked after three wrong entries or six refusals. The code is typed at the prompt or given on standard input (`echo CODE | seamwalk pair ADDRESS`), never on the command line, where every account on the machine could read it. If a neighbor's address changes (new IP from the router, other port), the service learns it from that neighbor's next ping. If both machines have received new addresses, the service searches for the neighbor under its name on the network (mDNS or Tailscale) after three missed pings and keeps only an address that answers with the stored certificate fingerprint. If the chosen side already has a machine, the side that already has a neighbor there refuses the pairing and names the matching `--side` (only one machine fits at each edge); the code then remains valid.

`seamwalk check` checks everything: Wayland protocols for the mouse, desktop tools, dictation, the service, and each neighbor with its response time.

## Upgrading from 0.6

Version 0.7.0 speaks English everywhere: commands, messages, interface, settings and the protocol between machines.

- **Settings:** the first seamwalk command after the update rewrites `config.json` and `peers.json` of 0.6 once in the new format, keeps each original next to it as `*.v0.6` (a symlinked file is rewritten at its target and stays a link), and renames `karte.json` to `map.json`; it says so in two lines. Pairings stay valid. The service removes the old cache folders of recordings and uploads at its first start.
- **Restart the service once:** `systemctl --user restart seamwalk seamwalk-tray`. While a 0.6 service is still running, commands refuse to migrate and say so, because that service would write the old format again.
- **Update every machine:** 0.6 and 0.7 machines cannot work together – neither mouse, clipboard, files nor pairing. A 0.7 machine names a neighbor on 0.6 or older as "runs seamwalk 0.6 or older – update it" (in `neighbors`, `check` and the interface), and a 0.6 machine gets a message to update as well; only when a 0.6 machine joins a waiting 0.7 one does it blame a wrong port or version 0.5, and the real cause is the version.
- **Units:** run `seamwalk setup --service` again, so the installed units call `seamwalk daemon` (the Arch package ships the new units); `seamwalk check` names a unit that still calls the old name.
- **Old command names** (`koppeln`, `dienst`, `kante wechseln`, `--seite` …) still work in 0.7.x with a note on stderr and go away in 0.8.0. Update key bindings, hypridle's `lock_cmd` and scripts to the new names (see "Commands"). <!-- german-ok: old 0.6 names -->
- **Scripts reading `status --json`:** every key and value is English now (`machine`, `active`, `mic`, `edge`, `neighbors`, `mesh` …; values such as `seamless`, `locked`, `left`). Check the fields your script reads against `seamwalk status --json`.
- **Waybar:** the module now runs `seamwalk status --follow --waybar`, its clicks run `seamwalk edge switch` and `seamwalk dictation toggle`, and the CSS classes (and `format-icons` keys) changed: `hier` → `here`, `dort` → `there`, `gesperrt` → `locked`, `diktat` → `dictation`, `aus` → `off`, `fehler` → `error`. Copy `contrib/waybar/config.jsonc` and `style.css` again. <!-- german-ok: old 0.6 names -->

## Interface

```
seamwalk gui        # open a window (Chrome, Chromium, Brave …; otherwise the default browser)
seamwalk tray       # icon in the system tray of the bar; a click opens the window
```

- **Overview:** a map of the whole network: every machine a paired neighbor knows appears, also those this machine is not paired with (machines pass on their edges in the ping). Any machine can be dragged to any field, or moved with the arrow keys. Machines that touch on the map get an open edge on that side; paired machines that do not touch stand "away" (paired, edge closed); between unpaired machines there is never an edge (a chain button in the seam says how to pair them). A change between two other machines travels as an order over paired machines (at most six hops) to one of them; a machine with "Arranging from other maps" switched off refuses it. On release the new edge lights up at once, and "Undo" undoes the move. A move changes only the edges of the machines it moved; what did not fit the map before stays as it is until "Apply as shown" applies the whole map. "Away" also keeps out a neighbor whose older seamwalk does not know it; `neighbors`, `check` and `status` show it as "away". The "•••" button on the card of every other machine (or a click on the card, Enter on the keyboard) opens its actions; for a neighbor: the edge mode of that edge (like all edges, seamless, key only, locked), moving it, across a corner, unpair; a locked edge shows a lock on the seam, and the seam to an offline neighbor is dimmed. Below the map: hints, one line per offline neighbor with the reason when the cards are too narrow to show it, a fold "What do these mean?" with the legend and the words "Key only", "Seat machine" and "visit", the emergency brake and the clipboard counter. Beside it: edge mode including the release, dictation and lock; at the bottom the history ("Mouse is on …"). Decision `docs/decisions/2026-12-20-network-map.md`.
- **Pairing:** "Show code" (large digits, address, remaining validity, failed attempts) or "Join" with address and code; the machines found on the network are listed at the top of "Join", one click fills in the address.
- **Files:** drag files in or select them, choose the target ("Automatic": where the mouse was last); below them the received files, with "Open folder".
- **Settings:** all fields of config.json with an explanation, except the edge mode, which the overview switches at once; values that would silently break a feature (a copy limit under 1 MB, a nonsense language) are refused when saving; a restart of the service (button in the banner) applies them. "Arranging from other maps" (on by default) decides whether other machines may change this machine's edges from their map.
- **Check:** the same lines as `seamwalk check`; a fix stands on its own line under its finding, the limits are folded at the end.

The server listens only on `127.0.0.1` (random port) and is inside the binary; there is nothing to install. `seamwalk gui` fetches a one-time ticket with the access key (valid for two minutes) and hands the browser only a start page in its own runtime folder that only you can read, so neither key nor ticket shows up in the browser's command line; the page trades the ticket for a session key that it keeps in its own tab and sends as a header with every request (no cookie, so another server on 127.0.0.1 never sees it). Also required: the correct Host header and, for changes, the `X-Seamwalk` header; foreign web pages in the same browser cannot get at it this way. A second call of `seamwalk gui` only opens another window on the running server, and only after that server has proven it knows the access key (the key itself never leaves the command); if the proof is missing, for example because a crashed run left its address behind, a new server starts; the server ends on its own when the window is closed (`--stay` keeps it, `--no-window` only prints the address). `seamwalk setup --service` writes, next to the service unit, also `seamwalk-tray.service`, the starter `~/.local/share/applications/seamwalk.desktop` and the icon (`~/.local/share/icons/hicolor/scalable/apps/seamwalk.svg`); the package ships both under `/usr/share`. The icon in the system tray needs a bar with a system tray (Omarchy: widget `omarchy.tray`, Waybar: module `tray`).

## Commands

`seamwalk COMMAND --help` says what a command does and lists its flags.

| Command | Effect |
|---|---|
| `pair [ADDRESS] [--side S] [--replace]` | without address: show a code and wait · with address: pair there · `--replace`: replace the old entry with the same name |
| `neighbors` | paired machines, online, response time |
| `arrange [NAME SIDE] [--there SIDE]` | show the map · change a side; `--there` sets the edge over there for a crossing across a corner (needs the service on both sides) (the opposite side adjusts itself; an occupied side is refused; if the other one was off, it takes over the newer setting by itself at the next ping) |
| `unpair NAME` | forget a machine; the neighbor is told and forgets us too. If the running service cannot be told, the command fails, and the service catches up within 15 s |
| `find` | search the network for seamwalk machines |
| `status [--follow] [--json\|--waybar]` | who has the mouse, edge, microphone, dictation · `--follow --json` prints one JSON line per change |
| `send FILE… [--to NAME]` | files to where the mouse is, or was last |
| `dictation toggle` | recording on · off, transcribe, insert |
| `edge seamless\|hold\|toggle` | edge mode (stays saved) |
| `edge press\|release\|switch` | release key |
| `edge seamless\|hold\|toggle\|locked\|default --neighbor NAME` | own mode only for the way from here to NAME (`default`: like all edges again); stored in `peers.json` |
| `lock` | lock the paired machines too (for hypridle `lock_cmd`) |
| `refuse [NAME] [--minutes N]` | end the visit of NAME (without NAME: of the neighbor controlling this machine) and keep it out for N minutes (default 5, `0` lifts it); the neighbor closes its edge to here; lasts until the service restarts |
| `gui [--no-window] [--stay]` | graphical interface (window); `--no-window` only prints the address |
| `tray` | icon in the system tray: mouse status, menu (dictation, lock neighbors, start the service, quit the tray), click opens the interface |
| `setup [--service]` | firewall proposal, systemd units (service and icon), key bindings |
| `check` | overall check, with the limits |
| `demo [--keep]` | two nodes on this device, everything once through |
| `daemon` | service in the foreground (otherwise via systemd) |

## Settings

`~/.config/seamwalk/config.json` (created on the first call):

| Field | Default | Meaning |
|---|---|---|
| `name` | hostname | name of this machine (a–z, 0–9, hyphen); a file without `name` gets the hostname |
| `port`, `pair_port` | 4243, 4244 | own channel (tcp, also for the mouse), pairing (tcp) |
| `brake_key` | 119 (Pause) | evdev code of the key that brings the mouse back at once when passing it on; the key itself is not passed on. The code of a key is shown by `sudo evtest` or `wev`; `0` switches it off |
| `brake_esc` | `true` | three Esc within one second also bring the mouse back (for keyboards without Pause); whoever presses Esc several times in a row sets `false`. If both emergency brakes are off, `seamwalk check` warns |
| `network` | `lan` | `lan` (mDNS) or `tailscale` (machines from the tailnet; listens only there) |
| `announce` | `true` | visible via mDNS |
| `seat` | `false` | where you sit: the mouse starts here, and neighbors with `dictation.mic` = `seat` record here while you control them from here (the neighbors learn a change at the next ping) |
| `edge` | `seamless` | `seamless`, `hold`, `toggle` |
| `arrange_locked` | `false` | `true`: other machines' maps cannot rearrange this machine (orders and map arranging are refused, also when they arrive later through the side check after this machine was off); its own map and `seamwalk arrange` still work. In the interface: Settings, "Arranging from other maps" |
| `clipboard`, `clipboard_max_bytes` | `true`, 20 MB | shared clipboard on/off, limit |
| `dictation.server` | empty | machine that transcribes; empty = this one |
| `dictation.backend`, `dictation.model`, `dictation.language` | `whisper`, –, `auto` | `whisper` (whisper.cpp, model `ggml-*.bin`), `superwhisper`, `fake`; language `auto` or a code such as `en` |
| `dictation.mic` | `target` | `target` (where the mouse is), `seat` (the seat machine, if it is controlling this machine right now; otherwise here) or a machine name |
| `dictation.lend_mic` | `seat` | who may record with this machine's microphone: `seat` (only if this is the seat machine), `all` (every paired neighbor), `off` (nobody); each recording for a neighbor shows a notification |
| `shared_lock` | `true` | if a neighbor locks with `seamwalk lock`, this machine locks too (`loginctl lock-session`) |
| `desktop` | detected | `hyprland`, `wlroots`, `kde`, `gnome`, `x11`, `fake` (test mode; the interface offers it only when it is already set) |
| `downloads` | `~/Downloads/seamwalk` | target folder for received files; seamwalk creates it with 0700, a folder you set keeps its permissions |

## Keys

seamwalk does not bind keys itself; `seamwalk setup` shows the lines. For Hyprland:

```
bind  = SUPER, F12, exec, seamwalk dictation toggle
bind  = , Scroll_Lock, exec, seamwalk edge switch     # toggle the release
# or hold instead:
# bind  = , Scroll_Lock, exec, seamwalk edge press
# bindr = , Scroll_Lock, exec, seamwalk edge release
```

The edge key only acts on the machine where it is bound: on the seat machine (where you sit) it switches that machine's edge; while the mouse is over there, it runs on the other machine and switches that machine's lock, if it is bound there too. There the edge stays open in mode `toggle` until you are back on the seat machine.

Shared lock with hypridle (`~/.config/hypr/hypridle.conf`):

```
general {
    lock_cmd = seamwalk lock; pidof hyprlock || hyprlock
}
```

The dictation key belongs on every machine: seamwalk brings the key press to where the mouse is, and dictation starts there.

## Waybar

`contrib/waybar/config.jsonc` and `style.css` (in the package under `/usr/share/seamwalk/waybar/`): shows who has the mouse – ◆ here, ◇ there, ▣ locked, ● dictation running; red `error` if config.json is broken, with the reason in the tooltip. A click toggles the edge, a right-click starts dictation.

## Security

- Pairing with CPace (PAKE, draft-irtf-cfrg-cpace-21 over ristretto255, own implementation in `internal/cpace`, checked against the draft's test vectors; machines running 0.6.0 or older must be updated first, the other machine names them): whoever does not know the code gets a different key; an eavesdropper cannot guess the code afterwards. The joining machine proves the key first; only then does the waiting machine answer. Both machines also prove that they hold the key to the fingerprint they send, so whoever knows the code cannot register another machine's fingerprint; a machine running 0.3.3 or older is refused with a message to update both. Connections that guess no code (silent, garbage) cost no attempt and hold up nobody.
- After that only TLS 1.3 with mutual checking of the certificate fingerprints. An unpaired machine fails at the handshake and gets not a single byte of application data; `seamwalk unpair` blocks at once: waiting connections, transfers still arriving, a running visit and a recording for that machine end immediately, and a clipboard or file that was already complete is no longer applied.
- Each paired machine may hold at most 16 connections at a time, and a transfer that makes no progress for 30 s ends. A stranger with many addresses (IPv6 counted per /64) cannot lock out paired machines at their known address; a paired machine whose address just changed counts as a stranger until its first ping gets through, so a stranger in the same IPv6 /64 can keep it out for as long as it keeps going.
- A paired machine cannot flood this one either: it triggers at most one lock every 3 s, changed details in its pings are saved at most every 10 s, many files in quick succession bring one notification plus a summary, and rejected handshakes are logged at most once a minute per sender. It cannot drive the "who has the mouse" counter to an end. Session tickets are off, so every connection checks the fingerprint again.
- File names lose every path; nothing lands outside the target folder. Incomplete files are deleted.
- A machine receiving files keeps room for every transfer in progress, so 1 GiB stays free even when several files arrive at once; a neighbor sends at most four files at the same time.
- A machine may only report itself as "active".
- Neighbors may record with the microphone only on the seat machine by default (`dictation.lend_mic`); recordings lie in `~/.cache/seamwalk/recordings` (only you can read it) and are deleted after transcribing.
- A neighbor that calls itself the seat machine gains nothing by it: it opens no locked edge and gets no microphone; `seamwalk check` warns when more than one machine claims the seat.
- Every paired neighbor may transcribe on the machine with the dictation backend; it runs one transcription at a time, two more wait (one per neighbor), any further one is refused with a message. If the neighbor hangs up, its transcription stops. If the transcription machine refuses, the local fallback says so.
- Paired means full trust: a paired neighbor may type and click on your machine (to do so it opens a stream at the edge where it is). Pair only machines you trust that far.
- The mouse only goes to neighbors that answered the last ping and can receive the mouse; the edge stays closed toward a switched-off machine. A visit ends after 2 s without a sign of life; if the line hangs with a full queue, it ends at once, and held keys are then released.
- Clipboard: copies that their program marks as secret (`x-kde-passwordManagerHint`: KeePassXC, KDE) stay local, also when the mark appears while seamwalk reads the copy. Programs without this mark (`pass -c`, `wl-copy`, most command-line tools) are ordinary text for seamwalk: a password copied that way goes to all machines and sits in their clipboard history. If you do not want that, set `clipboard` to `false`.

## Limits

- Passing on and receiving the mouse works only under Wayland. X11 needs its own backend, which is still missing; such machines take part in clipboard, files and dictation, but not in the mouse.
- The mouse on KDE and GNOME is new and so far tested only in virtual machines (Plasma 6.8, GNOME 51). Older versions (from Plasma 6.1 and GNOME 46) can work, but ask at every login. A visitor types with the keyboard layout of the KDE or GNOME machine, a window cannot be dragged across the edge, and a locked machine takes no visitor. KDE shows the message "Input Capture Started" whenever the mouse leaves; its settings button turns it off. GNOME shows its orange sharing sign as long as seamwalk may share the mouse; a click on it can switch that off.
- Several monitors: each edge is on the outermost monitor of its side (position via xdg-output); entry happens at the edge of that monitor. When a monitor is unplugged or plugged in, the edges move along. Checked in invisible Sway desktops with offset monitors and scaling, not yet on a real multi-monitor setup. If the compositor does not offer xdg-output, `seamwalk check` warns.
- At an edge with a neighbor, seamwalk watches an invisible band 8 pixels wide: there you cannot reach scrollbars, hot corners and the outermost pixels of a bar. Where you need something there, lock the edge (`edge hold` or `toggle`), lock just the edge to that neighbor (`edge locked --neighbor NAME`) or leave the side without a neighbor.
- Lock screen: if the sending machine locks during a visit, the visit ends and the mouse is back home. If the receiving machine locks, your keyboard types into its password field; the way back over the edge is there again after unlocking, and the emergency brake works at any time.
- Keyboard layout: the sending machine sends its layout at the start of a visit; the receiver uses it for that visit and then returns to its own. The receiver takes one layout per visit, only right at its start, and only after `xkbcli` (libxkbcommon) has compiled it as a test; a layout that does not compile, or that loads files (`include`), is refused and the visit types with the receiver's own layout. Without `xkbcli` the receiver always keeps its own layout; `seamwalk check` says so.
- Key repeat happens on the receiving machine, at its own rate. If the network stalls for longer than the repeat delay (usually 0.6 s) while a key is held, the character repeats there until the release arrives.
- At most four neighbors per machine, one per edge; to add a fifth, unpair one first.
- Under Wayland you cannot drag files across the edge – use `seamwalk send` for files.
- KDE and GNOME: there, dictation types with `ydotool type`, which sends the characters as US key codes – on a German layout y and z can be swapped. `ydotool` cannot type characters outside ASCII (accented letters, umlauts): such a text is not typed but put into the clipboard, and a notification says to paste it with Ctrl+V. Under Hyprland, Sway and X11, `wtype` or `xdotool` type instead.
- GNOME: the shared clipboard needs the Wayland protocol data-control, which GNOME does not offer; `seamwalk check` tries it and reports it. KDE and GNOME are not tested on real hardware.
- Interface: the page has been checked in headless Chrome and Chromium with click sequences (pairing, dragging over the browser's drag path, files up to 1.5 GiB, settings, dictation) against two real services; `seamwalk gui` opens an app window. Firefox is not checked. The icon in the system tray registers with the Omarchy bar and is polled by it; the image and the menu click on a real bar have not been seen yet. GNOME shows such icons only with an extension. Without a Chromium browser, the default browser opens the page as an ordinary tab.
- A package for the AUR is missing: `PKGBUILD` builds from the checked-out repo.
- Everything is tested with simulations (fake desktop, fake input, fake dictation) and two real services on one machine; the Wayland access has a live test (`SEAMWALK_LIVE=1 go test ./internal/input/wayland/`, moves the real pointer). A run of the finished service on two real Hyprland machines has been confirmed by hand (`docs/reports/2026-12-08-first-real-run.md`); `tests/headless.sh` runs the real input code between two invisible Sway desktops (layouts, repeat, lock screen, monitors). Not yet confirmed on real hardware are keyboard shortcuts (SUPER+…) during a visit (the inhibitor is built in; whether Hyprland honors it for the edge band is open), several monitors, AltGr with a different layout, restarting the receiver in the middle of a visit, and the lock screen. The firewall must allow the channel port (4243/tcp) and the pairing port (4244/tcp).
- 0.6 and 0.7 machines cannot work together; update all machines (see "Upgrading from 0.6").

## Development

```
./check.sh          # gofmt, vet, tests with the race detector, English scan, build, demo, two real services, headless, PKGBUILD
tests/headless.sh   # only the Wayland run: two invisible Sways (needs sway and xkbcli), about 1.5 minutes
tests/headless-portal.sh   # only KDE and GNOME over their portals, in containers (needs podman; builds an image of 3 GB once), about 1 minute
```

Without `sway` and `xkbcli`, `./check.sh` says that it skips the Wayland run. Without podman or before the image is built, it skips the run with KDE and GNOME. The CI runner has none of this, so CI checks neither the Wayland backend nor KDE and GNOME; run `tests/headless.sh` and `NEWEST=1 tests/headless-portal.sh` (today's KDE and GNOME) locally before a release. Version numbers: release-please writes them into `cmd/seamwalk/main.go` and `PKGBUILD` (marker `x-release-please-version`, settings in `release-please-config.json`).

Properties that must never break are listed in `verify/ledger.tsv` (pairing, channel, edge, visit, frame format, clipboard, file storage, access protection of the interface, tray menu, whole system); the checks are the `props_test.go` files, exhaustive over small models or as a sample. `verify/red/` shows, per property, an implanted fault on which the check fails.

Structure: `cmd/seamwalk` (commands), `internal/pairing` (code), `internal/cpace` (CPace), `internal/channel` (mTLS channel), `internal/trust` (trust list), `internal/input` (input interface, fake) with `internal/input/wayland` (Wayland backend), `internal/input/ei` (input protocol of KDE and GNOME) and `internal/input/portal` (permission, sessions, receiving and sending a visit there), `internal/wire` (frame format of the input stream), `internal/visit` (visit: who has the mouse), `internal/node` (service), `internal/mesh` (network map), `internal/desktop` (adapter per desktop), `internal/clip`, `internal/dictation`, `internal/edge`, `internal/discovery`, `internal/ctl` (control socket), `internal/demo` (demo = end-to-end test), `internal/ui` (terminal look), `internal/gui` (web server and the interface page, in the binary), `internal/tray` (icon in the system tray over D-Bus), `internal/legacy` (one-time upgrade of 0.6 settings). Rules for agents: `AGENTS.md`.

Contributing: `CONTRIBUTING.md` (commit messages follow Conventional Commits; `./check.sh` must be green). Report security holes privately, see `SECURITY.md`. CI (`.github/workflows/ci.yml`) runs `./check.sh`, `security.yml` checks with gitleaks, zizmor and the OpenSSF Scorecard, `release.yml` creates releases with release-please.

License: GPL-3.0-only.

## Status

Status: 2026-12-28 · active, public since 2026-12-08, current release v0.7.0 (breaking: English everywhere, see "Upgrading from 0.6"; decision `docs/decisions/2026-12-21-english-only.md`); own input core done, hand checks on real hardware pending
- **Rework (since 2026-12-08):** seamwalk catches and plays back mouse and keyboard itself, without lan-mouse
  (decision `docs/decisions/2026-12-08-own-input-core.md`, plan `docs/plans/2026-12-08-own-core.md`).
  Done: Wayland backend, frame format, stream over the secured channel, visit control with emergency brake and edge band, lan-mouse removed, step 4 (keyboard layout travels along, several monitors with plugging, lock screen, taking the pointer lock again; report `docs/reports/2026-12-09-spike-leftovers.md`). Open: confirming step 4 on real hardware (see "Limits").
- New build with the 100x process (fresh code); the earlier state with lan-mouse is superseded.
- Published on 2026-12-08 as v0.1.0: CI, security checks, community files, history started anew. The earlier history (with session logs) is kept privately in `lippistudio/seamwalk-historie`.
- Done: pairing, own channel, mouse and keyboard across the edge (own core), layout, clipboard, files, dictation with fallback, status and Waybar, finding via mDNS/Tailscale, package and systemd unit, graphical interface (`seamwalk gui`, since 2026-12-20 with a map of the whole network) and icon in the system tray (`seamwalk tray`; decision `docs/decisions/2026-12-08-gui.md`).
- 0.7.0 (released on 2026-12-28): everything in English – code, commands, interface, settings, protocol and docs; 0.6 settings are upgraded once, old command names work until 0.8.0. The German originals of plans, decisions and reports stay as an archive in `docs/plaene/`, `docs/entscheidungen/` and `docs/berichte/`.
- Open: hand checks on real hardware (keyboard shortcuts, several monitors, AltGr, lock screen); KDE and GNOME on real hardware; a backend for X11; testing the clipboard under KDE/GNOME.
- Not built (extra wishes): `seamwalk jump` (move the pointer to a machine by key) and an own Omarchy bar plugin; the Waybar module covers the display.
- Checked: twelve judge rounds before the rework (with lan-mouse) and the judge rounds after it (2026-12-09/10: code, behavior, interface, ship test, the seventh round answered "ready to ship"); 55 properties in the ledger, all holding and checked with mutations (46 of them again on 2026-12-21, the nine for KDE and GNOME on 2026-12-28); report `docs/reports/2026-12-07-verification.md`. Map of the project: `floorplan/index.html`.
- Security audit 2026-12-09 (report `docs/reports/2026-12-09-security-review.md`): unpairing now ends held connections, visits and recordings at once, the trust list is written under a file lock, the microphone is lent only by the seat machine by default, the GUI key no longer appears in the browser's command line; since then the GUI uses a one-time ticket and a session header instead of a cookie, foreign texts are cleaned of control characters before they reach the terminal or a notification, the remote paste request is gone, and the channel limits open connections, file sizes and free disk space (report `docs/reports/2026-12-09-open-items.md`).
- Dictation ends by itself after ten minutes (with a message); the next press transcribes what was recorded until then.
- Open: `offen liste --projekt seamwalk`; all hand checks on real hardware are collected in one point (O743).
