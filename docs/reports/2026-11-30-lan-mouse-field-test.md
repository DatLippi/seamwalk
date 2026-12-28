# lan-mouse 0.11 in real use: machine-a ↔ machine-b

- **Date:** 2026-11-30
- **Setup:** Arch package `lan-mouse` 0.11.0-1 on machine-a and machine-b (Omarchy/Hyprland), each as a systemd user
  service `lan-mouse daemon` (temporary, `lan-mouse-test`). Home network 192.0.2.0/24, port 4242/udp opened in ufw for
  this network only. machine-b sits to the left of the desktop.
- **Setup without a GUI:** fingerprint = SHA-256 over the DER certificate from `~/.config/lan-mouse/lan-mouse.pem`,
  hex with colons (`openssl x509 -outform DER | sha256sum`). After that `lan-mouse cli authorize-key`,
  `add-client --hostname --ips --port`, `set-position`, `activate` – everything by command, no GUI needed.
- **Backends (chosen by hand):** input emulation `wlroots`, capture `input-capture-portal` on both machines, without an
  approval dialog.

## Results

| Check | Result |
|---|---|
| Mouse across the edge, both directions | clean |
| Typing over there incl. umlauts | works |
| `@` (AltGr+Q) over there | also triggers dictation on machine-b – caused by the binding on machine-b `ISO_Level3_Shift` (non_consuming, on press), not by lan-mouse |
| F19 (mic side button) | not testable: the keys are set up on machine-c only, F19 does not work locally on machine-b either |
| Emergency exit Ctrl+Shift+Super+Alt (left) | works |
| Edge off/on via `lan-mouse cli` | about 49 ms per switch, CLI process start included; faster directly over the socket |

## Finding: the pointer jumps on entry

When the mouse comes over from the neighbor, the pointer appears where it last was on this machine (often in the middle
of the screen) instead of at the edge it came through. lan-mouse transmits only relative motion and does not place the
pointer on entry. That feels wrong.

Consequence for seamwalk: building block **entry at the edge** – on entry, seamwalk places the pointer on the target
machine at the matching edge, at the same relative height (Hyprland `hyprctl dispatch movecursor`, otherwise an adapter
per desktop). It could also be solved in lan-mouse itself; then as a contribution to the project.

## Finding: AltGr arrives as Alt over there

Locally AltGr+Q triggers dictation start **and** `@` on both machines (the binding is `non_consuming`). From the
neighbor only the dictation starts, the `@` is missing. Cause in lan-mouse (`input-emulation/src/wlroots.rs`,
`update_by_key_event`): the right Alt key is reported as `Mod1` (normal Alt) instead of `Mod5` (AltGr/Level3).
The key code arrives correctly (so the binding fires), only the modifier mask is wrong – so Alt+Q arrives instead of
AltGr+Q. Known upstream as issue #408 ("alt gr not applied", open), still the same on `main` (69958c6).

Consequence: a fix as a contribution to lan-mouse (modifier mask from the receiver's xkb state instead of a fixed
mapping). Until then AltGr characters work only on the machine the keyboard is attached to.

## Verdict

Core question mostly yes: lan-mouse carries mouse and keyboard reliably under Hyprland and can be set up entirely
without a GUI. Still open are F19 (after the keys are set up) and the measurement over the tailnet.
