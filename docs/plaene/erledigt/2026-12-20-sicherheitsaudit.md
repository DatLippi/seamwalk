Status: umgesetzt – Audit 2026-12-20 fertig, alle 9 mittleren Befunde behoben (Bericht docs/berichte/2026-12-20-sicherheitsaudit.md); Rest auf der Liste offener Punkte (O817, O818, O819)

Status: offen – Plan steht, wartet auf Lippis Freigabe für den Lauf mit parallelen Agenten

Stand: 2026-12-20 · Ziel-Stand `5206eeb` (v0.3.2)

## Warum jetzt

Die letzte Prüfung (`docs/berichte/2026-12-09-sicherheitspruefung.md`) lief am 2026-12-09 auf `2a96d64` im Profil
`quick`. Seitdem kamen 22 Commits mit rund 7 500 neuen Zeilen dazu, darunter genau die Teile, die Daten von außen
lesen oder Rechte verleihen:

- Tastaturbelegung über den Draht (`wire/keymap.go`, gzip, Rahmenarten 9/10), die der Empfänger seinem Compositor gibt
- GUI-Zugang mit Ticket und Sitzung statt Cookie, Hochladen von Dateien über die Oberfläche
- Bestätigung in der Kopplung (dritter HKDF-Schlüssel, Quittungsbyte), Seitenprüfung beim Koppeln
- Über-Eck-Anordnung, Kantenmodus je Nachbar, Abgleich der Seiten über den Ping (`noteSideDrift`)
- Aufteilung von `node.go` in neun Dateien, Identität unter Dateisperre, Vertrauensliste unter `flock`

Diesmal läuft das Audit **tief statt quick**: jede Angriffsfläche bekommt einen eigenen Prüfer, jeder Befund einen
unabhängigen Gegenprüfer und einen lauffähigen Beweis.

## Bedrohungsmodell

| Angreifer | Kann | Darf nie |
|---|---|---|
| **F – Fremder im Netz** (ungekoppelt, gleiches LAN oder Tailnet) | Verbindungen öffnen, mDNS fälschen, Kopplungsversuche starten | irgendeine Anfrage durchbringen, Eingaben senden, den Dienst lahmlegen (über `MaxPendingPerHost` hinaus), den Kopplungscode erraten |
| **N – Gekoppelter Nachbar, bösartig oder übernommen** | Was das Protokoll ihm erlaubt: Besuch, Dateien, Zwischenablage, Ping-Meta | mehr als das: Tippen ohne Besuch, Dateien außerhalb des Zielordners, das Mikrofon ohne `mikro_verleihen`, Anordnung anderer Nachbarn verschieben, den Compositor über eine Belegung angreifen, den Rechner mit Speicher/Platte/CPU erschöpfen |
| **E – Entkoppelter Nachbar** | alten Schlüssel und alte Verbindungen behalten | nach dem Entkoppeln noch irgendetwas bewirken |
| **K – Anderes Konto auf demselben Rechner** | `/proc`, `/tmp`, abstrakte Sockets, 127.0.0.1-Ports | GUI-Schlüssel, Sitzung, Steuer-Socket, Aufnahmen, empfangene Dateien, `key.pem` lesen oder benutzen |
| **W – Webseite im Browser des Nutzers** | Anfragen an 127.0.0.1, DNS-Rebinding, Pop-ups | die Oberfläche bedienen, Status lesen, Dateien hochladen |
| **L – Lieferkette** | Go-Module, Actions, release-please-PAT, Copilot-Übersetzungs-PRs, PKGBUILD | Code in ein Release bringen, ohne dass Prüfung und Review greifen |

Schutzgüter in Reihenfolge: Tastatureingaben (Passwörter), Zwischenablage, Steuerung des Rechners durch Eingaben,
Dateien, Mikrofon, Identität (`key.pem`), GUI-Schlüssel, Verfügbarkeit.

Nicht im Umfang: Fehler im Compositor selbst (nur melden, falls seamwalk sie auslöst), Superwhisper, echte Hardware
(Handliste O385 bleibt getrennt), physischer Zugriff.

## Ablauf

Ausführung als Workflow (Lippi hat am 2026-12-20 ausdrücklich parallele Agenten gewünscht). Rund **20 Agenten**:
1 Aufklärung, 9 Prüfer, bis zu 9 Gegenprüfer, 1 Bericht. Das liegt über der üblichen Größe von 10; wer kleiner will,
legt die Bereiche 7 und 9 mit anderen zusammen (dann 15).

### Phase 0 – Vorbereitung (ich, ohne Agenten)

1. `git fetch`, Stand `5206eeb` festhalten; Arbeitsordner `work/2026-12-20-audit/` (gitignoriert).
2. Sandbox wie beim letzten Mal: `bwrap` ohne Netz, leere Umgebung, Repo nur lesbar, eigenes `GOCACHE`/`HOME`.
   Jeder Beweis läuft darin.
3. Grundlinie der Werkzeuge, alle Open Source, Ausgaben nach `work/2026-12-20-audit/werkzeuge/`:
   `govulncheck ./...`, `osv-scanner --lockfile go.mod`, `gosec ./...`, `staticcheck ./...`, `semgrep --config p/golang`,
   `go test -race ./...`, `zizmor .github/workflows`, `gitleaks git .`. Die Funde gehen als Hinweise an die Prüfer,
   nicht ungeprüft in den Bericht.
4. Regeln und Befundschema aus `pruefstand/security-audit-skill` (Profil `deep`, `report-schema.json`,
   `validate-findings.cjs`, Abdeckungsliste `validate-coverage-ledger.cjs`).

### Phase 1 – Aufklärung (1 Agent)

Karte aller Eingänge mit Datei und Funktion: jeder Netz-Handler (`channel.serveConn`, alle Anfragearten in `node/`),
jeder Rahmentyp in `wire`, jede GUI-Route in `gui.Handler()`, jeder Befehl am Steuer-Socket, jeder `exec.Command`,
jede Datei, die geschrieben oder gelesen wird (mit Rechten), jede Stelle mit Fremdtext. Ergebnis:
`work/2026-12-20-audit/karte.md`, das alle Prüfer als Startpunkt bekommen. Prüfer dürfen die Karte ergänzen.

### Phase 2 – Prüfung (9 Agenten parallel)

Jeder Prüfer bekommt: Bedrohungsmodell, Karte, Werkzeug-Hinweise seines Bereichs, den alten Bericht (damit er
Behobenes nicht neu meldet, aber prüft, ob die Korrektur noch hält), die Fallstricke aus `AGENTS.md`. Er liefert
Befunde im Schema mit Fundstelle, Angreifer (F/N/E/K/W/L), Auswirkung und einem Beweis-Entwurf.

| # | Bereich | Dateien | Leitfragen |
|---|---|---|---|
| 1 | **Kanal und Identität** | `internal/channel`, `identity`, `trust` | TLS-Konfiguration (nur 1.3, keine Wiederaufnahme mit fremdem Ticket, Prüfung des Fingerabdrucks in `VerifyPeerCertificate`/`VerifyConnection` statt `InsecureSkipVerify` allein). Frist bis zum Kopf, Grenzen `MaxPending*` mit IPv6 und Tailscale-Adressen. `trackIfTrusted`/`DropPeer` ohne Lücke. Rechte und Atomarität von `key.pem`, `peers.json`, Sperrdateien; Symlinks im Einstellungsordner |
| 2 | **Kopplung** | `internal/pairing`, `cmd/seamwalk/koppeln.go` | CPace richtig gebunden (beide Fingerabdrücke und Rollen in CI/AD, sonst Mann in der Mitte trotz Code). `filippo.io/cpace` von 2021 gegen den heutigen Entwurf. Raten des 6-stelligen Codes: Sperre nach drei Fehlversuchen je Code oder je Lauf, neuer Code danach, Wettlauf zweier Versuche. Schlüsseltrennung im HKDF, ein Schlüssel je Nachricht, Wiederholung, Abbruch nach halbem Protokoll (wer speichert was). Was `pairCheck` einem Fremden über belegte Seiten verrät |
| 3 | **Eingabestrom und Besuch** | `internal/wire`, `wire/keymap.go`, `internal/visit` | Rahmen-Parser bei Grenzwerten. **gzip-Bombe** in der Belegung: Grenze nach dem Entpacken, nicht nur die gepackte Länge. Was eine fremde XKB-Belegung im Compositor des Empfängers anrichten kann (Größe, Includes, Aktionen wie `Terminate`, `SwitchScreen`, `Private`) – genügt „ist eine XKB-Keymap“? Rückkehr zur eigenen Belegung auf jedem Weg. Kann ein Nachbar ohne Besuch tippen, oder ein zweiter Nachbar in einen laufenden Besuch? Notbremse gegen einen Sender, der sie wegfiltert |
| 4 | **Anfragen zwischen Nachbarn** | `internal/node/*.go` | Jede Anfrageart gegen N und E: Ping-Meta (Endpunkt, Sitz, Aktiv-Zähler, Fähigkeiten), `anordnen`/`noteSideDrift`/`seite_drueben` (kann N andere Nachbarn umsortieren oder Kanten öffnen), `abmelden`. Dateien: Namen, Pfade, Symlinks im Zielordner, Überschreiben, Teilfiles bei Abbruch, `fitsOnDisk`-Wettlauf. Zwischenablage: Größe, Bildtypen, `IsSecret`. Diktat: Mikrofon nur nach Einstellung, **Ferntranskript wird getippt** – Zeilenumbruch, Steuerzeichen, Shell-Folgen im fokussierten Terminal |
| 5 | **Oberfläche und lokale Schnittstellen** | `internal/gui` mit `web/`, `internal/ctl`, `internal/tray`, `cmd/seamwalk/gui.go` | Wächter gegen W und K: Host-Prüfung gegen DNS-Rebinding, Origin, Ticket-Lebensdauer und Einmaligkeit, Sitzung in `?s=` nur auf `/api/ereignisse`, Zeitvergleich in konstanter Zeit. Hochladen: Größe, Multipart-Grenzen, Pfad in `hochgeladen/`, Aufräumen. `app.js`: jede Stelle mit Daten in DOM (nur `textContent`), `ICONS`. `fenster.html` (0600, Laufzeitordner), Browser-Argv. Steuer-Socket (`SO_PEERCRED`, Rechte, Befehle mit Parametern). D-Bus-Methoden des Tray |
| 6 | **Desktop-Adapter und Fremdprozesse** | `internal/desktop`, `dictation`, `clip` | Jeder `exec.Command`: Argument-Einschleusung (`--` überall), Suche im `PATH` (fremdes Binary vor dem echten), geerbte Umgebung, Zeitlimits, Ausgabe-Größe. `wl-paste`/`xclip`-Abfrage alle 700 ms (Größe, Speicher). Aufnahmen: Ordner, Rechte, Löschen, `MaxRecording`. `notify-send`, `wtype`/`ydotool`/`xdotool` mit Fremdtext |
| 7 | **Erkennung, Konfiguration, Kanten** | `internal/discovery`, `config`, `edge`, `ui` | mDNS- und Tailscale-Antworten parsen (Länge, Unicode, Bidi – reicht `ui.Clean`?). Konfiguration: Lauschadresse im Standard, Werte prüfen, was passiert bei kaputter `config.json`/`peers.json` (Rückfall auf unsicheren Standard?). Kantenregeln: kann ein Zustand entstehen, in dem eine `gesperrt`-Kante offen ist |
| 8 | **Lieferkette und Release** | `go.mod`, `.github/workflows/`, `PKGBUILD`, `contrib/systemd`, `release-please-config.json` | Abhängigkeiten: Pflegezustand von `cpace` (2021) und `go-wayland` (2023), `govulncheck`/`osv-scanner`. Workflows: Rechte je Job, Auslöser, gepinnte Actions, Umfang und Ablauf des `RELEASE_PLEASE_TOKEN`, `readme-uebersetzen.yml` (Prompt-Injektion über README-Text an den Copilot-Agenten, was darf sein PR ändern). PKGBUILD baut aus `$startdir` ohne Prüfsumme. Systemd-Unit: was an Härtung geht (`NoNewPrivileges`, `ProtectSystem`, `PrivateTmp`, `RestrictAddressFamilies`) ohne Desktop-Zugriff zu brechen. Rulesets `main-schutz`/`main-pruefungen`, SECURITY.md, Signatur der Releases |
| 9 | **Fuzzing und Ausdauer** | Querschnitt | Go-Fuzz-Ziele schreiben und je 10 min laufen lassen: `wire`-Parser, `KeymapAssembler`, Nachrichten der Kopplung, `config`/`trust`-Laden, Meta-Parser im Ping, GUI-Handler mit `httptest`. Dazu Erschöpfung: viele Verbindungen, riesige Rahmen, Ping-Flut, SSE-Verbindungen ohne Ende, Uploads parallel. Jeder Absturz und jedes unbegrenzte Wachstum ist ein Befund |

### Phase 3 – Gegenprüfung (je Bereich 1 Agent, sobald sein Prüfer fertig ist)

Ein frischer Agent bekommt nur Code und Befundliste, nicht die Begründung des Prüfers, und versucht jeden Befund zu
**widerlegen**. Was übrig bleibt, bekommt einen Beweis, der in der Sandbox läuft: ein Go-Test, der auf `5206eeb`
scheitert (Angriff gelingt), oder ein Skript mit Ausgabe. Urteil je Befund: bestätigt / plausibel ohne Beweis /
widerlegt. Ohne Befunde startet kein Gegenprüfer.

### Phase 4 – Bericht (1 Agent, dann ich)

Zusammenführen, Dubletten zwischen Bereichen auflösen, Schwere nach Ausnutzbarkeit und Schutzgut (kritisch, hoch,
mittel, niedrig, Hinweis), `validate-findings.cjs` und Abdeckungsliste grün. Ich lese jeden bestätigten Befund und
seinen Beweis selbst nach, bevor er in den Bericht kommt.

### Phase 5 – Behebung (nach Lippis Freigabe, je Befund)

- Reihenfolge nach Schwere. Je Befund: Korrektur, der Beweis aus Phase 3 als Regressionstest, Mutation und
  Ledger-Zeile in `verify/` für neue Eigenschaften, `./pruefen.sh` und `tests/kopflos.sh` grün.
- **Das Repo ist öffentlich.** Befunde ab „hoch“ bleiben bis zum Release in `work/` und werden in einem privaten
  GitHub Security Advisory (mit temporärem privatem Fork) behoben; Commit-Nachrichten nennen dort erst nach dem
  Release Einzelheiten. Mittel und darunter gehen als normale PRs.
- Was nicht behoben wird, kommt mit Grund in den Bericht und per `offen neu` auf die Liste.

### Phase 6 – Abschluss

- Bericht `docs/berichte/2026-12-2x-sicherheitsaudit.md` (Ergebnis, Befunde, Korrektur, Regressionstest, Offenes,
  Abdeckung), Fallstricke in `AGENTS.md`, `SECURITY.md` falls nötig, Floorplan.
- Dieser Plan nach `docs/plaene/erledigt/`.

## Was ich von Lippi brauche

1. Freigabe für den Workflow mit rund 20 Agenten (oder die kleinere Fassung mit 15).
2. Freigabe, `gosec`, `osv-scanner`, `staticcheck` und `semgrep` lokal zu installieren, falls sie fehlen (alle Open
   Source; `govulncheck`, `zizmor`, `gitleaks` laufen schon in CI).
3. Ob Befunde ab „hoch“ über ein privates Security Advisory laufen sollen (Vorschlag: ja).
