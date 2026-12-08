# lan-mouse übernimmt Maus und Tastatur

> Abgelöst am 2026-12-08 durch `docs/entscheidungen/2026-12-08-eigener-eingabekern.md`: seamwalk trägt Maus und Tastatur selbst.

- **Datum:** 2026-11-30
- **Was:** Maus, Tastatur, Bildschirmanordnung und die verschlüsselte Eingabe-Verbindung kommen von lan-mouse
  (GPL-3.0). Es kommt als Paket-Abhängigkeit (Entscheidung `2026-11-30-lan-mouse-als-paket.md`); seamwalk richtet es über `config.toml` und den IPC-Socket ein und steuert es dort.
- **Warum:** lan-mouse kann Wayland nativ (wlroots/Hyprland, GNOME, KDE) samt DTLS und Fingerabdruck-Freigabe; ein
  eigener Nachbau wäre Monate Arbeit an Eingabe-Protokollen je Desktop.
- **Verworfen:** Deskflow/Input Leap – brauchen unter Wayland das InputCapture-Portal, das Hyprland nicht anbietet.
  Eigenbau – siehe oben.
