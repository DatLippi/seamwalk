# Bericht: Quelltext-Prüfung lan-mouse

- **Quelle:** https://github.com/feschber/lan-mouse, geklont 2026-11-30, `main` @ `69958c6` (48 Commits nach `v0.11.0`)
- **Paket:** Arch `extra/lan-mouse` 0.11.0-1, Lizenz GPL-3.0-only
- **Zweck:** Kern für seamwalk (dieses Repo): Maus und Tastatur über die Bildschirmkante an
  andere Rechner geben.
- **Entscheidung:** Paket-Abhängigkeit von seamwalk (siehe `docs/entscheidungen/2026-11-30-lan-mouse-als-paket.md`).

## Befund aus dem Quelltext

| Frage | Antwort | Fundstelle |
|---|---|---|
| Läuft unter Hyprland? | ja, Einfangen per Layer-Shell, Senden über wlroots-Protokolle | `README.md`, `input-capture/src/layer_shell.rs` |
| Weitere Desktops | GNOME ≥ 45, KDE Plasma ≥ 6.1, wlroots (Sway, Hyprland, Wayfire), Windows, macOS | `README.md` |
| X11 | nur als Empfänger (wird gesteuert), kann selbst nicht abgeben | `README.md` |
| Verschlüsselung | DTLS (webrtc-rs); eingehende Verbindungen nur von freigegebenen Zertifikats-Fingerabdrücken | `config.toml` `[authorized_fingerprints]` |
| Von außen steuerbar | ja: Unix-Socket in `$XDG_RUNTIME_DIR`, eine JSON-Zeile je Nachricht. Befehle u. a. `Activate(client, bool)`, `UpdatePosition`, `AuthorizeKey`, `SaveConfiguration`; Ereignisse u. a. `DeviceEntered`, `DeviceConnected`, `ConnectionAttempt` | `lan-mouse-ipc/src/lib.rs`, `connect.rs` |
| Ohne Oberfläche einrichtbar | ja: `config.toml` (Clients, Seite, Port, Fingerabdrücke) und `lan-mouse cli`, Dienst `lan-mouse daemon` | `README.md`, `config.toml` |
| Wer ist gerade aktiv | Empfänger meldet `DeviceEntered`; `enter_hook` je Client gibt es in 0.11.0, `leave_hook` erst in `main` | `git grep leave_hook v0.11.0` leer |
| Kante sperren | keine eigene Funktion; machbar über `Activate(client, false/true)` per Socket | – |
| Zwischenablage | nicht vorhanden (nur „Fingerabdruck kopieren“ in der GTK-Oberfläche) | `lan-mouse-gtk/src/window/imp.rs` |

## Bedeutung für seamwalk

- Maus, Tastatur, Anordnung und Fingerabdruck-Freigabe übernimmt lan-mouse; seamwalk steuert es über den Socket.
- Zwischenablage, Dateien, Diktat, Status und Kantensperre baut seamwalk selbst.
- Für „wer ist aktiv“ beim Verlassen fehlt in 0.11.0 `leave_hook`; entweder auf 0.12 warten, `lan-mouse-git` (AUR)
  nehmen oder den Zustand aus `DeviceEntered` der Gegenseite zusammensetzen.
- X11-Rechner können nur gesteuert werden; das gehört in die seamwalk-README.

## Noch zu erproben

1. Hyprland auf rechner-a gibt ab, rechner-b empfängt; AltGr und F19 lösen drüben die Hyprland-Bindung aus.
2. Verzögerung im LAN und übers Tailnet.
3. `Activate` per Socket schnell genug für den Halten-Modus (Ziel unter 50 ms).
4. Fingerabdruck per Socket freigeben, ohne GUI.

## Beiträge an lan-mouse

Keine bisher. Was seamwalk an lan-mouse braucht (z. B. `leave_hook`), geht als Beitrag an das lan-mouse-Projekt und
wird hier vermerkt.

