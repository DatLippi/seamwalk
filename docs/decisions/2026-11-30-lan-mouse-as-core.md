# lan-mouse takes over mouse and keyboard

> Superseded on 2026-12-08 by `docs/decisions/2026-12-08-own-input-core.md`: seamwalk carries mouse and keyboard itself.

- **Date:** 2026-11-30
- **What:** Mouse, keyboard, screen layout and the encrypted input connection come from lan-mouse (GPL-3.0). It comes as
  a package dependency (decision `2026-11-30-lan-mouse-as-package.md`); seamwalk sets it up through `config.toml` and the
  IPC socket and controls it there.
- **Why:** lan-mouse speaks Wayland natively (wlroots/Hyprland, GNOME, KDE), including DTLS and fingerprint approval; a
  rebuild of our own would be months of work on input protocols for each desktop.
- **Rejected:** Deskflow/Input Leap – under Wayland they need the InputCapture portal, which Hyprland does not offer.
  Building our own – see above.
