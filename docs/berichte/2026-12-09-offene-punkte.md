# Offene Punkte nach der Sicherheitsprüfung

Stand: 2026-12-09 · Branch `100x/offene-punkte-haerten` · Punkte O355, O356, O385, O418, O422, O423, O424

## O355 – Cookie der Oberfläche an fremdem Port

- **Befund:** Belegt. In einem kopflosen Chrome bekam ein zweiter Server auf 127.0.0.1 (anderer Port) das Cookie der
  Oberfläche mitgeschickt; Cookies sind nicht an Ports gebunden.
- **Behebung:** Kein Cookie mehr. `seamwalk gui` holt mit dem Dauer-Schlüssel ein Einmal-Ticket (POST `/api/ticket`, zwei
  Minuten gültig), der Browser öffnet `?t=TICKET`, der Wächter tauscht es einmal gegen eine Sitzung und leitet auf
  `/#s=SITZUNG` um. Die Seite hält die Sitzung im `sessionStorage` und schickt sie als Kopf `X-Seamwalk-Sitzung`
  (für `EventSource` als `?s=`, nur auf `/api/ereignisse`).
- **Prüfung:** `TestTicketOnceForSessionWithoutCookie`, `TestTicketOnlyForKey`, `TestSessionInQueryOnlyForEvents`,
  `TestPropGuardNeverLetsUnauthorisedThrough`; Ledger `gui-zugang` 11 von 11 Mutationen gefangen; `tests/zwei-dienste.sh`.

## O356 – Härtungsliste

| Punkt | Umsetzung | Test |
|---|---|---|
| Fremde Texte ungefiltert ins Terminal und an `notify-send` | `ui.Clean` (C0, DEL, C1, Bidi raus) für Discovery-Namen, Ablehnungsgründe, Fernfehler, Dateinamen, Ferntranskript; `desktop.NotifyArgs` mit `--` | `TestCleanStripsControls`, `TestNotifyArgsEndOptions`, `TestRemoteErrorIsCleaned`, `TestRemoteTranscriptTypesOneLine` |
| `listenHost` fällt auf alle Schnittstellen zurück | gibt einen Fehler zurück | `TestListenHostNeverFallsBackToAll` |
| `einfuegen` tippt ohne Regeln des Besuchs | Fernanfrage entfernt | Demo prüft den Fremden mit `sperren` |
| Grenze gleichzeitiger Anfragen | `channel.MaxPending` = 32 bis zum Kopf | `TestPendingConnectionsAreLimited` |
| Größengrenze empfangener Dateien | `MaxFile` 16 GiB, `DiskReserve` 1 GiB | `TestFileSizeAndDiskLimits` |
| `aktiv_zaehler` gegen Überlauf | `maxSeq` = 2^62 | `TestActiveCounterIgnoresHugeValues` |
| `anordnen` von außen auf belegte Seite | `handleArrange` lehnt ab, `Arrange` nimmt zurück | `TestArrangeFromPeerRefusesTakenSide` |
| Steuer-Socket | Ordner 0700, Socket 0600 sonst Fehler; `SO_PEERCRED` | `TestOwnUserIsServedAndSocketIsPrivate`, `TestOtherUserIsRefused` |
| CI | gitleaks per Digest, `govulncheck` v1.10.0 | Lauf lokal: keine Schwachstellen |
| Unit | `UMask=0077` | `contrib/systemd`, `Unit()` |

## O385 – Handliste für echte Hardware

Kopflos (`tests/kopflos.sh`, alle Szenarien) grün. An echten Rechnern noch zu bestätigen:

1. hyprlock auf dem Empfänger während eines Besuchs: Besuch endet, Maus kommt zurück.
2. Hyprland ↔ Hyprland mit unterschiedlicher Belegung (de ↔ us): AltGr, Z/Y, Shift+2 tippen drüben wie hier.
3. Echtes Mehrmonitor-Setup: Kante am äußersten Monitor, Ab- und Anstecken während des Betriebs.
4. Über Eck (O418) an echtem Aufbau: Eintritt an der richtigen Kante, Anteil passt zur Aufstellung.
5. Tastenkürzel während eines Besuchs (Super+Q usw.) gehen an den Empfänger.

## O418, O422, O423, O424

- O418: Übergang über Eck, Entscheidung `docs/entscheidungen/2026-12-09-ueber-eck.md`.
- O422: „Code zeigen“ in der Oberfläche kann einen neu installierten Rechner ersetzen (Schalter „Ersetzen“); der Hinweis
  bei Namensgleichheit nennt den Schalter statt eines Terminal-Befehls (`TestNameClashHintFitsTheSurface`).
- O423: Feinschliff der Karte (Schild „gesperrt“, freie Plätze oben/unten zweizeilig, „automatisch“ mittig, Meldung bei
  beendeter Oberfläche). Bilder lokal in `.100x/shots/o423-*` (nicht im Repo).
- O424: `internal/node/node.go` und `cmd/seamwalk/gui.go` in Dateien nach Aufgabe geteilt; Ledger-Zeilen nachgezogen.

## Nachtrag Judge-Runde 1

Mutationsbelege für O356 ergänzt: Ledger-Zeilen `lauschen-tailnet` (3 von 3 gefangen) und `fern-tippen` (Ferntranskript
gesäubert, keine Anfrage `einfuegen`; 3 von 3 gefangen). Der Test verlangt die Abweisung als unbekannte Anfrage, nicht
nur irgendeinen Fehler.
