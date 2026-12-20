# Sicherheitsaudit 2026-12-20

Stand: 2026-12-20 · Prüfung des ganzen Repos auf Stand `5206eeb` (v0.3.2) nach dem Plan
`docs/plaene/erledigt/2026-12-20-sicherheitsaudit.md`: Karte aller Eingänge, neun Prüfer je Angriffsfläche, je Bereich ein
unabhängiger Gegenprüfer, jeder bestätigte Befund mit einem Test, der in einer Sandbox ohne Netz lief und den Angriff
auf `5206eeb` zeigte. Werkzeuge ohne Funde: govulncheck, osv-scanner, semgrep, zizmor, gitleaks; `go test -race` grün.

## Ergebnis

Kein Befund „kritisch“ oder „hoch“. Die Grenze gegen Fremde hält bis auf eine Lücke in der Verfügbarkeit (S09). Die
mittleren Befunde lagen bei gekoppelten Nachbarn, die mehr durften als vorgesehen (Platz-Angabe, fremde
Tastaturbelegung, Grenzen nach dem Kopf), beim Entkoppeln und bei einem lokalen Weg zum GUI-Schlüssel. Insgesamt 50
Befunde: 9 mittel, 23 niedrig, 18 Hinweis; alle mittleren sind behoben.

## Behobene Befunde

| ID | Angreifer | Befund | Korrektur | Regressionstest / Ledger |
|---|---|---|---|---|
| S01 | Nachbar | Ein Nachbar, der sich im Ping Platz-Rechner nannte, öffnete damit einen gesperrten Übergang und bekam bei `mikro = platz` das Mikrofon | Die Platz-Angabe wird nur angezeigt; ohne Rücksicht auf den Modus offen ist nur der Rückweg des laufenden Besuchs; `micNode` nimmt nur beim Platz-Rechner auf, der diesen Rechner gerade steuert; `SeatConflict` warnt bei mehreren. Entscheidung `docs/entscheidungen/2026-12-20-platz-aus-ping.md` | `internal/node/platz_test.go`, `TestReturnPathOpenOnlyForVisitingPeer`; Ledger `kante-modus` (geändert), `platz-angabe` |
| S02 | entkoppelter Nachbar | Anfragen, deren Kopf vor dem Entkoppeln kam, setzten danach noch Zwischenablage oder Datei | Anfragen bleiben bis zum Ende des Handlers geführt, `DropPeer` schließt sie; `stillPaired` vor jeder Wirkung | `TestClipboardRequestCutOffByUnpair`, `TestFileRequestCutOffByUnpair`, `TestDropPeerClosesRequestWaitingForBody`; Ledger `kanal-vertrauen` |
| S03 | anderes Konto | Eine liegengebliebene `gui.json` ließ `seamwalk gui` den Dauer-Schlüssel an einen fremden Server auf dem alten Port schicken | Der Schlüssel geht nie über die Leitung, nur ein HMAC-Beleg über eine frische Nonce; das Ticket gilt nur mit Serverbeweis über dieselbe Nonce; SIGHUP räumt `gui.json` auf | Ledger `gui-schluessel`, `gui-zugang` |
| S04 | Nachbar | Eine fremde Belegung mit `include` auf eine FIFO fror den Compositor ein | Belegungen mit Dateiverweisen werden abgewiesen; geprüft wird vorher mit `xkbcli compile-keymap` ohne Include-Pfade, leerer Umgebung und Frist (fehlt xkbcli, gilt sie als abgewiesen) | `internal/input/wayland/keymapcheck_test.go`, `tests/kopflos.sh fremde_belegung`; Ledger `belegung-geprueft` |
| S05 | Nachbar | Eine ungültige Belegung trennte die Wayland-Verbindung, der Dienst startete in Schleife neu | wie S04; zusätzlich höchstens eine Belegung je Besuch, nur direkt nach dem Eintritt | `TestOnlyOneKeymapPerVisitRightAfterEnter`; Ledger `belegung-einmal` |
| S06 | Nachbar | Nach dem Kopf weder Frist noch Grenze: Speicher und Deskriptoren ließen sich erschöpfen, EMFILE beendete `Serve` | `MaxLivePerPeer` (16 je Fingerabdruck), `BodyIdle` (30 s Fortschrittsfrist), EMFILE/ENFILE als vorübergehend. Entscheidung `docs/entscheidungen/2026-12-20-kanal-grenzen.md` | `TestRequestsPerPeerAreLimited`, `TestServeKeepsAcceptingAfterTooManyFiles`; Ledger `kanal-vertrauen` |
| S07 | Nachbar | `transkribieren` ohne Gleichzeitigkeitsgrenze, je Anfrage ein Prozess | eine Transkription zur Zeit, je Nachbar höchstens ein Warteplatz, sonst Ablehnung; Auflegen beendet die Transkription. Entscheidung `docs/entscheidungen/2026-12-20-grenzen-diktat-und-dateien.md` | `TestTranscribeRunsOneAtATimeWithShortQueue`, `TestUntilHangupOutlastsReadDeadline`; Ledger `transkription-grenze` |
| S08 | Nachbar | Gleichzeitige Dateien schrieben die Platte über die Reserve hinaus voll | `reserveDisk` merkt laufende Übertragungen unter Sperre vor; höchstens vier Dateien je Nachbar | Ledger `datei-platz` |
| S09 | Fremder | Ein Fremder mit vielen Adressen füllte `MaxPending` und sperrte gekoppelte Rechner aus | IPv6 zählt je /64; Adressen gekoppelter Rechner zählen nicht zur Gesamtgrenze | `TestPairedAddressKeepsPlaceAgainstManyStrangers`, `TestIPv6StrangersCountPerPrefix`; Ledger `kanal-vertrauen` |

Mitbehoben: das Deskriptor-Leck je Belegungswechsel, die Belegungsflut je Besuch und die Doku, dass der Kantenmodus nur
ausgehend gilt. Jeder Regressionstest scheiterte auf `5206eeb`; die ursprünglichen Beweise des Audits laufen gegen den
neuen Stand ins Leere.

## Restgrenze

Ein gekoppelter Rechner, dessen Adresse sich gerade geändert hat, zählt bis zu seinem ersten Ping von der neuen Adresse
als Fremder; ein Fremder im selben IPv6-/64 kann ihn so lange fernhalten (README, Abschnitt Security).

## Offen

23 niedrige Befunde und 18 Hinweise sind noch nicht behoben. Weil das Repo öffentlich ist, stehen ihre Einzelheiten bis
zur Behebung nicht hier; sie sind auf der Liste offener Punkte. Nicht geprüft: cpace gegen den heutigen CFRG-Entwurf,
Hyprland (S04/S05 nur an Sway gezeigt), Fuzzing länger als 5 Minuten je Ziel, Umfang und Ablauf der beiden PATs.
