# Bericht: Prüfung der grafischen Oberfläche

Stand: 2026-12-08 · gilt für `seamwalk gui` und `seamwalk tray` (Entscheidung `docs/entscheidungen/2026-12-08-gui.md`)

## Was geprüft ist

| Bereich | Wie | Ergebnis |
|---|---|---|
| Zugangsschutz | `internal/gui/gui_test.go`: gezielte Fälle und `TestPropGuardNeverLetsUnauthorisedThrough` (600 zufällige Mischungen aus Weg, Schlüssel, Host, Kopf, Origin); Ledger-Zeile `gui-zugang`, 10 eingepflanzte Fehler | 10 von 10 gefangen; ein elfter (Dateiname ohne `filepath.Base`) wirkt nicht, weil `mime/multipart` den Namen schon selbst kürzt |
| Symbol im Systemabschnitt | `internal/tray/tray_test.go` gegen einen eigenen `dbus-daemon`: Anmeldung beim Systemabschnitt (auch wenn er später startet), Eigenschaften, Menü lesen, Klicks, Symbolwechsel; Ledger-Zeile `tray-menue`, 7 Fehler | 7 von 7 gefangen |
| Zusammenspiel mit dem Dienst | `tests/zwei-dienste.sh` (Teil von `./pruefen.sh`): Schlüssel, Zustand, Anordnen, Hochladen mit Namen, Prüfung, zweiter Aufruf, Aufräumen | grün |
| Bedienung der Seite | kopfloser Chrome über das DevTools-Protokoll, zwei echte Dienste mit Fake-Desktop: Seiten öffnen, Beitreten mit Code, Ziehen auf einen freien Platz, Kantenmodus, Diktat, Sperren, Datei hochladen, Entkoppeln über das Menü, „Code zeigen“ mit Fehlversuch und Beitritt vom Terminal, Einstellungen speichern und Banner, hell und dunkel, 460 px breit | alle Schritte gelungen, keine Fehler in der Konsole |
| Echte Leiste | Omarchy-Leiste (Quickshell) mit Widget `omarchy.tray`, `seamwalk tray` gestartet: Anmeldung in `RegisteredStatusNotifierItems`, die Leiste liest per D-Bus `GetAll`, `IconName`, `IconPixmap`, `ToolTip` (mit `dbus-monitor` mitgelesen) | angemeldet und abgefragt; Bild und Menü-Klick nicht gesehen, weil der Bildschirm gesperrt war |
| Ziehen über den Ziehweg des Browsers | Chromium (kopflos) mit echten Mausereignissen über CDP (`Input.dispatchMouseEvent`, `setInterceptDrags`, `dispatchDragEvent`): der Browser startet das Ziehen selbst, `dataTransfer` trägt den Rechnernamen | Karte und Ziel markiert, Rechner steht danach auf der neuen Seite, Ziehzustand aufgeräumt |
| Große Datei | 1,5 GiB Zufallsdaten über das Dateifeld in Chromium an den zweiten Dienst | angekommen, SHA-256 gleich, 14–26 s; Speicher höchstens 13 MB je Prozess (Oberfläche und beide Dienste), Zwischenordner danach leer |
| Gegen den echten Dienst | neues `seamwalk gui --kein-fenster` gegen den laufenden Dienst eines echten Rechners: Zustand, Ping zum Nachbarn, Prüfung | ok |
| Fenster | `seamwalk gui` ohne Zusatz öffnet ein Chrome-App-Fenster (am Fensterverwalter bestätigt, danach geschlossen); der Server endet 20 s nach dem Schließen und räumt `gui.json` auf | ok |

## Was nicht geprüft ist

- Das **Bild** des Symbols und ein **Menü-Klick an der echten Leiste**: Die Leiste hat das Symbol abgefragt, gesehen hat es
  noch niemand. Omarchy zeigt den Systemabschnitt nur mit dem Leisten-Widget `omarchy.tray`.
- Die Oberfläche in **Firefox**: Die Probe über WebDriver BiDi war vorbereitet, das Starten eines heruntergeladenen
  Firefox wurde in der Sitzung nicht freigegeben. Geprüft sind Chrome und Chromium.
- Ziehen mit einer **Maus in der Hand** (die Probe nutzt den Ziehweg des Browsers mit erzeugten Mausereignissen).

## Befunde beim Bauen

- Eine Schaltflächenreihe zeigte `[object HTMLButtonElement]`, weil `replaceChildren` Listen nicht auspackt (behoben,
  im Bildschirmfoto der Probe gefunden).
- Die Karte lief in schmalen Fenstern über den Rand (behoben: einspaltig unter 720 px).
