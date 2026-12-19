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
| Grenze gleichzeitiger Anfragen | `channel.MaxPendingPerHost` = 8 je Absender-Adresse, `MaxPending` = 512 gesamt, bis zum Kopf | `TestPendingConnectionsAreLimited`, `TestPendingTotalIsLimited` |
| Größengrenze empfangener Dateien | `MaxFile` 16 GiB, `DiskReserve` 1 GiB | `TestFileSizeAndDiskLimits` |
| `aktiv_zaehler` gegen Überlauf | `maxSeq` = 2^62 | `TestActiveCounterIgnoresHugeValues` |
| `anordnen` von außen auf belegte Seite | `handleArrange` lehnt ab, `Arrange` nimmt zurück | `TestArrangeFromPeerRefusesTakenSide` |
| Steuer-Socket | Ordner 0700, Socket 0600 sonst Fehler; `SO_PEERCRED` | `TestOwnUserIsServedAndSocketIsPrivate`, `TestOtherUserIsRefused` |
| CI | gitleaks per Digest, `govulncheck` v1.10.0 | Lauf lokal: keine Schwachstellen |
| Unit | `UMask=0077` | `contrib/systemd`, `Unit()` |

## O385 – Handliste für echte Hardware

Kopflos (`tests/kopflos.sh`, alle Szenarien) grün. An echten Rechnern noch zu bestätigen:

1. hyprlock auf dem Empfänger während eines Besuchs: Tasten gehen ins Sperrfeld, nach dem Entsperren geht es zurück;
   hyprlock auf dem Sender: Besuch endet, Maus ist wieder zu Hause.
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

## Nachtrag Judge-Runde 2

Ab Runde 2 urteilt Claude Fable 5.2: Das Copilot-Kontingent war aufgebraucht und Codex in T3 abgeschaltet (Wahl von
Lippi). Fable stammt vom selben Anbieter wie der Builder; die Runden ab hier sind kein Blick eines fremden Anbieters.

F1 (major): Die gemeinsame Grenze von 32 offenen Verbindungen ließ einen Fremden mit 32 stummen Verbindungen alle
gekoppelten Rechner aussperren. Die Grenze gilt jetzt je Absender-Adresse (8), dazu 512 gesamt;
`TestPendingConnectionsAreLimited` hält die Verbindungen des Fremden offen und verlangt, dass der gekoppelte Rechner
trotzdem durchkommt. Ledger `kanal-vertrauen`: 12 von 12 Mutationen gefangen.

## Nachtrag Judge-Runde 3 (Oberfläche)

Behoben: Über Eck steht auf der Karte als Weg in Klartext („hier links hinaus, bei rechner-b unten hinein“), an der Naht
ein Eck-Zeichen, dieselben Worte in Meldung und Menü (F1). „Senden an“ bietet „automatisch“ nur an, wenn es ein Ziel
ergibt, sonst ist der erste erreichbare Nachbar vorgewählt (F2). Gleichzeitig startende Prozesse legen nur noch eine
Identität an (Dateisperre, Ledger `identitaet-einmal`); die Karte nennt den Grund, warum ein Nachbar nicht erreichbar
ist, und ein fehlgeschlagener Aufruf setzt ihn sofort auf „nicht erreichbar“ (F3, F7). Fehlende Netzsuche ist ein
gedämpfter Hinweis (F4). „Maus“ steht im Fluss der Karte (F5). Kleinere Punkte: Umstellen sagt „Über Eck aufgehoben“,
„Nachbar aus“ ist ein gelber Hinweis in zwei Sätzen, geschlossene Kanten zeigen das Schloss, Texte nennen die
Kanten-Taste, der Halte-Knopf erscheint nur auf Touch, „Code zeigen“ vergisst den Erfolg beim Verlassen, Menü-Symbole
haben Namen, Akzent im hellen Modus dunkler (Kontrast über 4,5:1), Einstellungen fragen vor dem Verlassen, lange Namen
brechen nicht mitten im Wort, Meldungen beginnen groß mit deutschen Anführungszeichen, Meldungen oben rechts.

Offen gelassen: die Zeilen der Prüfung zeigen weiter Terminal-Befehle (sie kommen aus `seamwalk pruefen`), und die
rechte Spalte bleibt ein Kartenstapel (F20). Nicht geprüft: dass das atomare Schreiben der Identität ein halb
geschriebenes Zertifikat verhindert; das hängt vom Zeitpunkt ab und hat keinen verlässlichen Test.

## Nachtrag Judge-Runde 4 (Oberfläche)

Behoben: Nach einem gelungenen Koppeln blieb der Hörer offen, ein zweites Koppeln aus der Oberfläche meldete „Port
belegt“; `ServeCheck` schließt ihn jetzt auf jedem Weg, `TestRightCodePairs` lauscht danach erneut auf dem Port und
eine neue Mutation im Ledger `kopplung-protokoll` (7 von 8 gefangen, der Überlebende ist derselbe wie vorher) hält das
fest (F1). Der Grund für „nicht erreichbar“ kam nicht auf der Seite an, weil `gui.Neighbour` das Feld nicht hatte; jetzt
trägt es `grund`, die Karte zeigt ihn und bei „nicht mehr gekoppelt“ den Knopf „Neu koppeln“ (F2). `seamwalk pruefen`
nennt die Kanten-Taste (F3). Seite: Fokus bleibt beim Neuzeichnen der Übersicht (F4), Code passt in 320 px (F5),
Entkoppeln ohne Nachbarn lässt die Meldung bis zum Schließen stehen und schreibt sie in den Verlauf (F6), Rechnernamen
bleiben klein und das Diktat-Ergebnis läuft durch `human()` (F7), lange Namen einzeilig mit Auslassung (F8), Adresse
ohne Port (F9), Fehler an Code- bzw. Adressfeld (F10), Kam man über einen freien Platz, steht der neue Rechner danach
dort (F11), hellere Kontraste für Grün, Rot, Menü und gedämpften Text (F12), Übergangs-Menü in niedrigen Fenstern
kompakter mit Erklärung unter der Auswahl (F13), Touch-Ziele 44 px (F14), Meldungen auf dem Telefon unten (F15),
eigenes Eck-Zeichen und „über Eck“ im Verlauf (F16), „Code anzeigen“ in einer Zeile (F17), Notbremse und
Zwischenablage-Zähler stehen unter der Karte, die rechte Spalte hat drei Karten (F18), Zurück nach „Abbrechen“ wirkt
(F19).

## Nachtrag Judge-Runde 5 (Ship-Test, Antwort „no“)

F1 (major): `seamwalk pruefen` und `nachbarn` pingen ohne Angaben; `handlePing` setzte daraus beim Nachbarn Eingabe,
Belegung und über Eck auf „nein“, die Kante zu diesem Rechner war bis zum nächsten Ping des Dienstes zu. Jetzt
übernimmt nur ein Ping mit `eingabe` (jeder Dienst schickt es) die Fähigkeiten; `TestBarePingKeepsCapabilities` ist
ohne die Korrektur rot, Ledger `ping-nackt` 2 von 2. F2 (major): Säuberung fremder Texte hat jetzt Tests für mDNS-,
Tailscale-Namen, Ablehnungsgrund und Bidi-Zeichen, Ledger `fremde-texte` 6 von 6. F10: Die überlebende Mutation
„benutzter Code koppelt erneut“ war gleichwertig (Versuche laufen nacheinander, beim letzten `Finish` ist der Zustand
nur Waiting oder Expired); ersetzt durch eine Mutation in `Session.Begin`, `kopplung-protokoll` 8 von 8. F4: Szenario
`eck` in `tests/kopflos.sh` (A links hinaus, bei B unten hinein, dreimal hin und zurück). F5: Über Eck in Hilfe,
Terminal-Karte („↪ unten“), `status --json` (`seite_drueben`) und als elfter Schritt der Vorführung; `--drueben` ohne
NAME ist ein Fehler. Oberfläche: Namen brechen am Bindestrich um (höchstens drei Zeilen, F6), eine Ablehnung beim
Umstellen öffnet „Über Eck“ (F7), das Ende eines Kopplungsversuchs verfällt nach zwei Minuten (F8), volle vier Seiten
stehen als Hinweis auf „Koppeln“ und in den Grenzen der README (F9), Übergangs-Menü rollt mit sichtbarem „Schließen“
(F11), Namensgleichheit aus eigener Sicht (F12), Meldungen unten rechts und je Nachbar nur eine (F13). `senden` säubert
den eigenen Namen, `SafeName` nimmt führende Bindestriche (F14). Kleinkram F15 a–f behoben.

F3 (PR und CI): Der Branch geht als ein PR mit Squash-Merge auf `main`; so landen die Betreffzeilen der Runden nicht
im CHANGELOG. Eine Aufteilung in vier PRs nachträglich hätte dieselben Änderungen ohne neue Prüfung zerlegt.

## Nachtrag Judge-Runde 6 (Ship-Test, Antwort „no“)

F1 (major): Der Fix zu Runde 5 F9 schrieb auf „Koppeln“ das Wort „null“ (`replaceChildren(null)`). `replaceChildren` und
`append` lassen jetzt null weg, wie `h()`. F2: `tests/zwei-dienste.sh` öffnet alle fünf Seiten im kopflosen Chrome und
scheitert an „null“, „undefined“, „NaN“, einer leeren Seite und an Seitenfehlern; gegengeprüft, indem der Fix
zurückgenommen wurde (der Lauf scheitert mit „/koppeln: ['null'] im Text“). Beim ersten Versuch lieferte Chrome ab der
zweiten Seite eine leere Seite (gemeinsamer Profilordner), und der Test hielt das für bestanden; jetzt eigener Ordner je
Seite und die Prüfung, dass `#page` gefüllt ist. Tests für `PairWaitView` (alter Erfolg verfällt) und `sentWhere`.
F4: Kann ein Rechner die neuere Anordnung nicht übernehmen, weil die Seite bei ihm belegt ist, nennt der Hinweis den
Befehl für den anderen Rechner, und der andere erfährt die Ablehnung über den Ping (`seite_abgelehnt`); beide Karten
zeigen den Hinweis (`abgleich`). F5: `status` und `pruefen` zeigen über Eck, auch bei ausgeschaltetem Nachbarn. F6: Ein
Ping des Nachbarn löscht einen alten Grund. F7: kleinere Schrift für Namen unter 1100 px. F8: klare Meldung, die belegte
Kante ist im Menü gesperrt. F9: Mutation baut. F10: Status und Waybar in `cmd/seamwalk/status.go`, Messung beim Wechsel
auf die Übersicht, „Senden an“ volle Breite, `/api/finden` ohne 500.

F3: Der PR heißt jetzt `feat:` (über Eck ist neu); release-please macht daraus 0.3.0. Die Version steht in der README,
sobald der Release-PR sie festlegt.

## Nachtrag Judge-Runde 7 (Ship-Test, Antwort „yes“)

Der Judge (Claude Fable 5.2, frisch) gab „Ready to ship: yes“ ohne Blocker und ohne Major. Die Restbefunde sind erledigt:

- `Arrange` meldet den Zustand erst nach der Antwort des Nachbarn und löscht nach einem gelungenen Umstellen den
  Abgleich-Hinweis (`TestArrangeClearsDrift`). `TestRefusedDriftIsReportedBack` setzt die Zeit der Seite jetzt so, dass
  die Mutation „Ablehnung wird überhört“ auffällt; Ledger `anordnung-eck` fängt 11 von 11 Mutationen.
- `/api/finden` antwortet auf eine gescheiterte Suche mit 200 und `{fehler}` (`TestFindFailureIsNoServerError`);
  `ui.Map` zeigt „name ↪ seite · aus“ (Test in `ui_test.go`).
- Handliste Punkt 1 und die Hilfe in `werkzeuge.go` sagen jetzt richtig, was beim Sperren passiert: Auf dem Rechner,
  an dem du sitzt, endet der Besuch; der Empfänger zeigt das Sperrfeld.
- Lange Rechnernamen auf der Karte brechen nur zwischen Wörtern um.

Nicht umgesetzt (klein, bewusst): „Senden an“ bei 844 px gleich breit; Pfeile in `status` bei „· aus“. Die Version
in den READMEs folgt nach dem Release 0.3.0 (O477).
