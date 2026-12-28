# Plan: seamwalk – mouse, keyboard, dictation and clipboard across several Linux machines

Status: superseded – by the rebuild with its own input core (`docs/plans/2026-12-08-own-core.md`)

Project name: **seamwalk** (no repo of the same name on GitHub, checked 2026-11-30).

## Context

Lippi wants something like Mouse without Borders for Linux. It is built for everyone from the start: every common
Linux desktop, on a perfectly normal home network, as easy to set up as at Microsoft (there: a security code is shown on
machine A, on machine B you type the code and the machine name, done). Whoever uses Tailscale can additionally run
seamwalk over the tailnet. First use here: the three Omarchy machines **machine-a**
(desktop, 2× 4K, big GPU), **machine-b** and **machine-c**, here over the tailnet.

Wanted:
1. The mouse moves over the screen edge to the other machine, the keyboard goes along.
2. Screen layout adjustable.
3. Dictation: transcription on a designated machine (here machine-a because of the GPU), the text lands on the machine
   that currently has the mouse. Mic adjustable, default: the mic of the machine currently being used.
4. Shared clipboard.
5. Send files across.
6. Display: which machine is active, which mic.

## Approach

**Core = lan-mouse** (open source, GPL-3.0, in Arch `extra` 0.11.0), as a package dependency: whoever installs
seamwalk gets lan-mouse from the package manager along with it. Runs under Hyprland/Sway/wlroots, KDE, GNOME
(through libei/portals) and X11, encrypted by DTLS, pairing by fingerprint, layout per counterpart machine
(left/right/top/bottom). seamwalk builds on it instead of rebuilding it.

**seamwalk** = one Go program (one binary for all machines, services as systemd user units), license GPL-3.0 like lan-mouse.
Home: this repo. Everything desktop-dependent sits behind small adapters that are detected at start:

| Task | Wayland wlroots/Hyprland | KDE/GNOME Wayland | X11 |
|---|---|---|---|
| Insert text | `wtype` | `ydotool` or RemoteDesktop portal | `xdotool` |
| Clipboard | `wl-clipboard` | `wl-clipboard` | `xclip` |
| Audio | PipeWire (`pw-record`), fallback PulseAudio `parec` | likewise | likewise |

### Edge mode (adjustable)
- **seamless**: the mouse always crosses the edge to the neighbor machine.
- **locked**: the mouse stays on its own machine, the edge acts like a normal screen border. Only with a release key
  does it go across. Two kinds, adjustable:
  - *hold*: the edge is open only as long as the key is held,
  - *toggle*: one press opens the edges, another locks them again.
  The key is freely selectable (still to be set; suggestion: Scroll Lock or a mouse side button). You always get back to
  the seat machine, also in locked mode.
- Implemented through lan-mouse: seamwalk switches its edges (clients) on and off. The display shows a lock while
  locked; a click there switches between seamless and locked.

### Connection and pairing (as easy as at Microsoft)
- **Finding**: machines on the home network find each other by themselves through mDNS (Avahi, `_seamwalk._tcp`).
  Without mDNS: enter IP or name by hand.
- **Pairing**: `seamwalk pair` shows a short code on machine A (e.g. 6 digits), on machine B you pick A from the list
  and type the code. From that, a PAKE (password-authenticated key exchange, e.g. SPAKE2) makes a secure key; after
  that both know each other permanently by their certificate fingerprints. The code is good only for this one pairing
  and expires after two minutes.
- **Setting up lan-mouse**: after pairing, seamwalk enters the counterpart machine and its fingerprint into
  lan-mouse itself. You never touch lan-mouse by hand.
- **Own channel**: clipboard, files, dictation, lock and status run over a TLS connection of their own with the paired
  certificates (mutual checking). One port for seamwalk, one for lan-mouse.
- **Network mode** in the settings: `lan` (default) or `tailscale`. In Tailscale mode the counterparts come from
  `tailscale status --json` instead of mDNS, the services listen only on the tailnet address; pairing and encryption
  stay the same. So nothing depends on Tailscale, it is only another way to find the machines.
- **Firewall**: `seamwalk setup` detects ufw/firewalld and suggests the matching rule (on the LAN only for the local
  network, in Tailscale mode only on `tailscale0`).

### Dictation (centerpiece)
The dictation key arrives through lan-mouse on the machine that is currently active; that machine thereby knows by
itself that the text belongs to it. There the key binding calls `seamwalk dictation toggle`:

1. **Record** on the chosen mic: `target` (default, mic of the active machine), `seat` (mic where you sit) or a fixed
   machine. If the mic is on the transcription machine, it records itself; then no sound goes through the network.
2. **Transcribe** on the transcription machine: service `seamwalk dictation-server`, only for paired machines. Backends
   exchangeable, "WAV in, text out":
   - **whisper.cpp** (MIT, open source) as the default for the public project,
   - **Superwhisper** as an adapter (`superwhisper transcribe FILE`) – we use that here, but it is proprietary and
     therefore does not belong in the default.
3. **Insert** on the active machine through the text adapter (fallback: clipboard + Ctrl+V).
4. **Fallback**: transcription machine not reachable → local dictation, with a notification.

Open sub-point for the big planning: Superwhisper is in cloud mode today; GPU transcription means offline mode on
machine-a. That touches "local model only with approval" and "GPU free for ComfyUI" – clarify with Lippi before
switching.

**Dictation keys travel along** (decision `docs/decisions/2026-11-30-dictation-keys-travel-along.md`): every
machine keeps its dictation key; seamwalk binds the dictation keys of all paired machines on every machine, so that
the seat machine's key also works over there.

### Clipboard
Every machine watches its clipboard and sends new content (text, images, all MIME types) to the others. Loop
protection by hash, size limit (e.g. 20 MB), only to paired machines.

### Files
- A key sends the selected files over the own channel to the machine the mouse is on right now; the receiver puts them
  into `~/Downloads/seamwalk/`, with a notification. One way for LAN and tailnet.
- Stage 2: copy a file in the file manager (Ctrl+C), paste over there – the clipboard recognizes `text/uri-list`,
  fetches the file and puts down the new path. Dragging across the screen edge is not offered by Wayland between
  machines; Ctrl+C/Ctrl+V is the substitute.

- **Entry at the edge** (finding of the trial 2026-11-30): when entering a machine, seamwalk places the pointer at the
  edge the mouse came through, at the same relative height. lan-mouse otherwise leaves it where it last stood.
  Hyprland: `hyprctl dispatch movecursor`; other desktops through adapters.

### Display
`seamwalk status --follow` delivers JSON (active machine, mic mode). Attached to it: a Waybar module (widespread),
an Omarchy bar plugin (skill `omarchy-plugins`) and notifications on a switch. A click switches the mic mode.

### Extensions (only what has real use)
- **Jump directly**: key shortcut per machine (e.g. Ctrl+Super+1/2/3) instead of dragging the mouse across 2× 4K.
- **Shared lock**: if you lock the seat machine, the others lock too. Closes an otherwise open gap: the laptop would
  stay unlocked while you are away.

### Here
Network mode `tailscale` on all three machines (ufw on machine-a is active, rule only on `tailscale0`); in the tailnet
ACL only the three machines may reach each other on the seamwalk/lan-mouse ports.

## Steps

1. **Try lan-mouse**: findings `docs/reports/2026-11-30-lan-mouse-source-review.md`;
   after approval install the package and run it on machine-a + machine-b. Check: Hyprland capture, AltGr/F19 trigger the
   binding over there, latency on the LAN and over the tailnet, "who is active" queryable (log/IPC/socket), lan-mouse
   configurable from outside (config file or approving a fingerprint without a GUI), edges switchable on and off fast
   enough by command for hold mode (goal: under 50 ms), state of the clipboard in 0.11.
2. **Create the project** per A4 (README with status, AGENTS.md, floorplan, private repo `lippistudio/seamwalk`, license
   GPL-3.0), decisions (lan-mouse as core, Go, backends) in `docs/decisions/`. Public only later after a secret check
   and Lippi's yes.
3. **Skeleton**: finding (mDNS + Tailscale), pairing by code, own TLS channel, set up lan-mouse automatically,
   edge mode (seamless / locked with hold or toggle), `seamwalk setup` (firewall, services).
4. **Dictation path** (server + client, whisper.cpp and Superwhisper backend), rebind the keys.
5. **Clipboard** → **files** → **display** → **jumping** and **shared lock**.
6. **Add machine-c** (user units only, nothing on the brain).
7. Device-specific things (layout, bindings, ufw) in `inf/geraete/<host>/konfig/`; extend the self-tests of the devices.
8. Before a release: test on a pure LAN without Tailscale and on a KDE or GNOME machine (two VMs
   are enough).

## Check

- `seamwalk check` per machine: lan-mouse runs, counterparts paired and reachable, ports open only where the
  network mode requires it, dictation server answers (test WAV → expected text), clipboard round, test file.
- Edge mode: locked → mouse stops at the border; with the key held it goes across; toggle opens and
  locks; the way back to the seat machine works in every mode.
- Pairing: a wrong code is refused, an expired code too; an unpaired machine gets no connection.
- By hand: mouse over every border, keyboard types over there; AltGr on machine-b → text appears on machine-b, transcribed
  on machine-a (log); switch the mic mode; transcription machine off → fallback kicks in; lock on machine-a locks
  machine-b too.
- Go tests for adapter detection, pairing, loop protection, protocol.
