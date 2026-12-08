# Go, ein Binary, Desktop-Adapter

- **Datum:** 2026-11-30
- **Was:** seamwalk ist ein Go-Programm mit einem Binary für alle Rechner. Text einfügen, Zwischenablage, Audio und
  Sperre laufen über Adapter (wtype/ydotool/xdotool, wl-clipboard/xclip, pw-record/parec), die beim Start erkannt
  werden. Das Diktat-Backend ist ebenfalls ein Adapter: whisper.cpp als Standard, Superwhisper zusätzlich.
- **Warum:** Ein statisches Binary lässt sich ohne Laufzeitumgebung auf jeden Rechner bringen; Adapter halten den Kern
  frei von Desktop-Sonderfällen.
- **Verworfen:** Python – braucht auf jedem Rechner eine passende Umgebung. Rust wie lan-mouse – keine gemeinsame
  Codebasis nötig, da seamwalk lan-mouse nur über den Socket anspricht.

## Bestätigt (Lippi, 2026-11-30)

Nach Abwägung Go gegen Rust bleibt es bei Go: seamwalk ist vor allem Netzwerk und Ablauf, der systemnahe Teil kommt
von lan-mouse (Rust, Paket). Go gibt schnellere, günstigere Agenten-Runden und lesbaren Code. Die rund zwanzig
lan-mouse-Nachrichten schreibt seamwalk nach und sichert sie mit einem Test gegen lan-mouse-Updates ab.

Rückweg: Trägt die Kombination nicht, wird seamwalk auf demselben lan-mouse-Unterbau in Rust neu gebaut.

## Lizenz

lan-mouse ist GPL-3.0. seamwalk spricht nur über den Socket mit ihm, gibt lan-mouse nicht selbst weiter und steht
selbst unter GPL-3.0 – es entstehen keine zusätzlichen Pflichten.
