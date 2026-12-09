# Spike-Reste: Belegung, Wiederholung, Esc, Sperre, Monitore (2026-12-09)

Schritt 4 des Plans `docs/plaene/2026-12-08-eigener-kern.md` (offener Punkt O283). Geprüft auf zwei unsichtbaren
Sway-Instanzen (`WLR_BACKENDS=headless`, pixman) mit dem echten Wayland-Backend und dem echten `visit.Controller`,
Prüfaufbau `tests/kopflos.sh`. Nicht an echter Hardware geprüft.

## Aufbau

- Sway A (Sender) und Sway B (Empfänger), je ein eigener `XDG_RUNTIME_DIR` mit kurzem Pfad (Socket-Grenze 108 Byte).
- `tests/kopflos/sitz`: gibt jedem Sway eine virtuelle Tastatur (Belegung über `xkbcli compile-keymap`) und einen
  Zeiger; ohne Tastatur am Seat bricht der Besuch mit einem Protokollfehler ab.
- `tests/kopflos/fenster`: großes Fenster auf B, schreibt jede Taste mit Zeit, Modifiern, Belegung, Wiederholrate und
  Fokus mit.
- `tests/kopflos/sperre`: ext-session-lock-Client (Bindings mit go-wayland-scanner erzeugt).
- `tests/kopflos/besuch`: A schiebt den Zeiger in den Randstreifen, der Besuch läuft über die echten Backends.

## Befunde

| Rest | Ergebnis | Änderung |
|---|---|---|
| AltGr bei verschiedenen Belegungen | A `de`, B `us`: vorher kam AltGr+Q auf B nicht als `@` an, Z/Y waren vertauscht. Jetzt richtig. | Belegung reist mit (Rahmenarten 9/10, gzip, höchstens 256 KiB gepackt, 1 MiB entpackt); B nutzt sie für den Besuch und kehrt danach zur eigenen zurück. Nur an Gegenstellen, die im Ping `belegung=ja` melden. |
| Eigene Belegung überschrieben | Nach dem ersten Besuch hielt B die fremde Belegung für die eigene. | Flag `foreign` im Backend: das Keymap-Ereignis der selbst gesetzten Belegung zählt nicht als eigene. |
| Tastenwiederholung drüben | Wiederholung macht der Empfänger mit seiner Rate; eine 1,2 s gehaltene Taste wiederholt sich auf B und hört beim Loslassen auf. | keine |
| Esc-Verlust | 30 von 30 Esc kamen an (nach Klicks und Scrollen). Die Verluste aus dem Spike ließen sich nicht nachstellen; die ersten Fehlläufe im Test lagen am Fokus im Prüfaufbau. | keine |
| Neuaufnahme der Sperre | Echter Fehler: Sway meldet das Verlassen des Tastaturfokus aus dem vorigen Besuch spät und aktiviert die Zeigersperre erst mit Fokus. Jeder zweite Besuch endete sofort („Abfangen vom Desktop beendet“). | Frist `lockGrace` (400 ms) statt sofortigem Ende; nach dem Tastaturfokus wird die Sperre neu angefordert (`relock`), fehlt sie nach der Frist, einmal neu, dann Ende. Dreimal hin und her grün. |
| Sperrbildschirm am Sender | Besuch endet, Zeiger zurück; nach dem Entsperren wieder hinüber. | keine (die Sperre nimmt die Zeigersperre, `watch` beendet den Besuch) |
| Sperrbildschirm am Empfänger | Tasten gehen ins Sperrfeld; nach dem Entsperren erscheint der Rückweg wieder. | keine |
| Mehrere Monitore | Echter Fehler: Monitore wurden nur beim Start gelesen. Zwei Monitore mit Versatz und Skalierung, Abstecken und Anstecken jetzt grün. | `trackOutputs` verfolgt Globals; bei xdg-output v2 kommt der Abschluss über `xdg_output.done`, deshalb zählen beide Done-Ereignisse. Streifen werden neu gebaut, während eines Besuchs erst danach. |
| Panik in go-wayland | Ein Tastatur-Leave für eine schon zerstörte Fläche brachte go-wayland zum Absturz. | `wl.Session.dispatch` fängt die Panik ab und zählt sie (`Discarded`); Test `TestDispatchSurvivesEventForDestroyedObject`. |

`tests/kopflos.sh` lief dreimal hintereinander grün (alle sechs Szenarien), `./pruefen.sh` mit dem Kopflos-Schritt grün.

## Mutationen

- Ledger (`100x verify mutate`): `belegung-reist` 2/2, `rahmen-gueltig` 10/10, `besuch-besitzer` 11/11,
  `monitor-kante` 4/4, `system-ende-zu-ende` 3/3, `datei-ablage` 5/6 (der Überlebende „`..` durchgelassen“ bestand
  schon vorher).
- Kopflos (eigene Liste, Aufrufe über `tests/kopflos.sh`): 10 von 11 eingebauten Fehlern erkannt. Überlebt hat
  „keine Neuaufnahme der Sperre nach dem Tastaturfokus“: `watch` fordert die Sperre nach der Frist ohnehin einmal
  neu an und rettet den Besuch. `relock` macht den Weg nur schneller; ein Test, der das unterscheidet, müsste Zeiten
  messen und wäre auf dem kopflosen Sway wackelig.
- `system-ende-zu-ende`: Die Liste enthielt noch einen Fehler in `internal/lanmouse` (gelöscht) und einen alten
  Codeausschnitt der Kopplung; beides nachgezogen.

## Nicht geprüft

- Echte Hardware: zwei Rechner mit verschiedenen Belegungen, echter Mehrmonitor-Aufbau, echter Sperrbildschirm
  (hyprlock), Hyprland statt Sway. Handproben bleiben in O291 und O294.
- Tastenwiederholung bei Netzstau: staut das Netz länger als die Wiederholverzögerung, wiederholt der Empfänger, bis
  das Loslassen kommt (in der README als Grenze genannt).
- Die Ledger-Zeilen `kanal-vertrauen`, `kante-modus`, `zwischenablage-echo`, `vertrauensliste-namen`, `gui-zugang`
  (stale) und `kopplung-sitzung`, `kopplung-protokoll`, `tray-menue` (unproven) waren schon vor dieser Arbeit offen;
  ihr Code ist hier unverändert.
