# AGENTS.md – seamwalk

## Worum es geht

seamwalk teilt Maus, Tastatur, Zwischenablage, Dateien und Diktat zwischen Linux-Rechnern. Maus und Tastatur trägt
der eigene Eingabekern (`internal/input`, `internal/visit`, `internal/wire`); lan-mouse ist abgelöst und wird nirgends
installiert.
Der Code entstand als Neubau mit dem 100x-Ablauf (Arbeitskopie `seamwalk-100x`, privat) und wurde hierher übernommen.
Das Repo ist öffentlich (seit 2026-12-08, v0.1.0): Sitzungsprotokolle (`sessions/`) bleiben lokal und gitignoriert,
CI und Sicherheitsprüfungen stehen in `.github/workflows/`, die Prüfung vor dem Umschalten ist
`vor-veroeffentlichung.sh` aus der Ablage-Vorlage `oeffentlich`.

## Regeln

- Für alle gebaut: jeder gängige Linux-Desktop, Heimnetz als Standard. Tailscale ist ein Netz-Modus; der Code setzt
  es nirgends voraus.
- Alles Desktop-Abhängige (Einfügen, Zwischenablage, Zeiger, Audio, Benachrichtigung) steckt hinter einem Adapter in
  `internal/desktop`, erkannt beim Start. Neuer Desktop = neuer Adapter, kein Sonderfall im Kern.
- Verbindungen nur zwischen gekoppelten Rechnern: TLS 1.3 mit gegenseitiger Prüfung der Fingerabdrücke
  (`internal/channel`); Kopplung per 6-stelligem Code mit CPace (`internal/pairing`).
- Standard-Bausteine sind Open Source; Superwhisper nur als Zusatz-Adapter.
- Keine Daten von Lippis Rechnern (Hostnamen, IPs, Tailnet-Namen) in Code, Tests oder Doku. Beispiele heißen
  `rechner-a`, `rechner-b`, Adressen aus 192.0.2.0/24.
- Befehle, Ausgaben und Doku auf Deutsch; Bezeichner im Code englisch.
- Eingabe: `internal/input` (Schnittstelle `Backend`, `Fake` für Tests) und `internal/input/wayland` (Hyprland/wlroots:
  Layer-Shell-Streifen, Pointer-Constraints, Virtual-Pointer/-Keyboard). Neue Desktops = neues Backend. Der Kern bleibt
  frei von Wayland. Entscheidung `docs/entscheidungen/2026-12-08-eigener-eingabekern.md`, Plan
  `docs/plaene/2026-12-08-eigener-kern.md`.
- „Wer hat die Maus“ hat pro Besuch einen Besitzer: `internal/visit.Controller` (Sender und Empfänger, Notbremse-Taste,
  Ping, Wächterstreifen auf dem Empfänger). Der Dienst (`node.onVisit`) spiegelt das nur nach `active`.

- Oberfläche: `internal/gui` (Webserver auf 127.0.0.1, Seite aus `internal/gui/web/` per `go:embed`, kein Bausystem,
  kein Framework, nichts von außen) spricht über die Schnittstelle `gui.Backend`; die setzt `cmd/seamwalk/gui.go` mit
  den vorhandenen Funktionen der Befehle um (`arrangePeer`, `unpairPeer`, `storePeer`, `joinWithSides`), damit
  Terminal und Oberfläche dieselbe Logik haben. Das Symbol im Systemabschnitt ist `internal/tray` (StatusNotifierItem
  und dbusmenu über `godbus`, kein cgo). Entscheidung `docs/entscheidungen/2026-12-08-gui.md`.

## Prüfen

- `./pruefen.sh` (`gofmt`, `go vet ./...`, `go test ./...`, Build, `seamwalk vorfuehren`).
- Tests laufen nur gegen Nachbildungen (Fake-Desktop, `input.Fake`, Fake-Diktat). Das Wayland-Backend nur über den
  Live-Test starten (`SEAMWALK_LIVE=1`): es greift nach Maus und Tastatur. Ein Dienst mit `desktop: fake` nimmt
  `input.Fake`.
- Mit `go vet`/`go test -race` vor jedem Commit; `verify/ledger.tsv` führt `besuch-besitzer` und `rahmen-gueltig`
  (Mutationen in `verify/edits/`, nach Änderungen an `visit`/`wire` mit `100x verify mutate` erneuern).
- Vor jedem Commit Doku und `floorplan/` nachziehen (Regel A10).
- `main` ist geschützt: Force-Push und Löschen sind für alle gesperrt (Ruleset `main-schutz`). PR mit grünen Prüfungen
  `pruefen`, `secrets`, `workflows` (Ruleset `main-pruefungen`); Admins dürfen direkt pushen. Versionen und CHANGELOG
  kommen aus dem Release-PR von release-please, daher Commit-Nachrichten nach Conventional Commits.
- Öffentliches Repo: Nach jedem Floorplan-Build `"root":"/home/…"` in `floorplan/graph.json` und `floorplan/index.html`
  durch `"root":null` ersetzen (der lokale Pfad gehört nicht ins Repo); vor dem Push
  `vor-veroeffentlichung.sh .` aus der Ablage-Vorlage `oeffentlich` laufen lassen.

## Fallstricke

- Oberfläche: Der Schutz (`Server.guard`) hängt an drei Dingen zugleich: Schlüssel-Cookie, Host-Kopf, bei Änderungen
  `X-Seamwalk` und Origin; `TestPropGuardNeverLetsUnauthorisedThrough` und die Zeile `gui-zugang` im Ledger sichern das.
  Neue Wege gehören in `Handler()` und in die Liste der Wege dieses Tests. Die Seite setzt Angezeigtes nur über
  `textContent` (Hilfsfunktion `h`), nie über `innerHTML` mit Daten; die einzige Ausnahme sind die festen Symbole in `ICONS`.
- Die Prüfung der Oberfläche ruft `seamwalk pruefen` als Unterprozess und liest die Zeilen (`parseCheck`); ändert sich
  das Zeichen vor einer Zeile (✓ ✗ ! ·), `parseCheck` und sein Test mitziehen.
- Einstellungen speichert die Oberfläche nur in die config.json; der Dienst liest sie beim Start. Der Rechnername ist
  gesperrt (er steckt im Zertifikat). Der Kantenmodus wirkt sofort über den Steuer-Socket.
- Hochgeladene Dateien liegen kurz in `~/.cache/seamwalk/hochgeladen/hoch-*/` (nicht in `XDG_RUNTIME_DIR`: das ist im
  Arbeitsspeicher) und werden nach dem Senden gelöscht.
- Die Seite für eine Probe im Browser: `seamwalk gui --kein-fenster --bleiben` mit einem eigenen `SEAMWALK_HOME` und
  `desktop: fake`; die Zeile `gui` in `tests/zwei-dienste.sh` prüft Schlüssel, Anordnen, Hochladen und Prüfung ohne Browser.

- go-wayland (2023) ist nicht thread-sicher und schreibt Strings mit falscher Länge. Darum läuft alles Wayland über
  `internal/input/wayland/wl` (`Session.Mu`, eigene `Loop`, `PutString`-Umgehung). Handler laufen mit gehaltener Sperre
  und dürfen den Kanal `Events()` nur ohne Warten füllen (Puffer 4096, bei Überlauf zählt `Dropped()`).
- Der Live-Test `SEAMWALK_LIVE=1 go test ./internal/input/wayland/` bewegt den echten Zeiger; ohne die Variable
  läuft er nicht.
- Randstreifen mindestens 8 px: der Zeiger erreicht nur Breite-3. Eintritt knapp hinter der Kante (1,5 %), sonst löst
  der Streifen sofort wieder aus.

- Ausfallwege des Besuchs: Eine Kante öffnet nur zu einem Nachbarn, der auf den letzten Ping geantwortet hat und im Ping
  `eingabe=ja` meldet (`sideOpen`, `online`, `canInput`); ein Dial-Fehler setzt ihn auf offline. `visit.dialTimeout` 1,5 s,
  `pingEvery` 0,5 s, `deadAfter` 2 s; `forward` blockiert nie (volle Schlange bei einer Taste beendet den Besuch). Endet
  `vis.Run`, endet der Dienst mit Fehler, systemd startet ihn neu.
- Notbremse: eingestellte Taste (`notbremse_taste`, Standard Pause) und dreimal Esc binnen 1 s (`notbremse_esc`, Standard an; `visit.forward`, Text in `BrakeText`);
  `pruefen` und `einrichten` nennen sie. Der Platz-Rechner ohne Besuch hält die Maus gegen jede fremde Behauptung
  (`learnActive`).
- Kette A → B → C: `endReceive` beendet auch das Weitersenden von B (`Vorgänger weg`), sonst bliebe B nach Notbremse oder
  Leitungsausfall auf A an C hängen; Test `TestChainEndsWhenFirstVisitEnds`.
- Monitore: `wayland/outputs.go` liest Lage und Größe über xdg-output; Streifen gehen an den äußersten Monitor ihrer
  Seite (`OuterOutput`), `WarpPoint` rechnet den Eintritt dorthin um. Ohne xdg-output bleibt es beim Verhalten für einen
  Monitor. Am echten Mehrmonitor-Aufbau ungeprüft.
- Zwischenablage: `PreferMime` nimmt Text vor Bild (Tabellenzellen bieten beides an).
- Tastenkürzel: Beim Abfangen fordert das Backend `zwp_keyboard_shortcuts_inhibit_manager_v1` für den Streifen an
  (`proto/inhibit`, erzeugt mit `go-wayland-scanner`); `pruefen` meldet, wenn der Compositor es nicht anbietet.
- Rahmenformat des Eingabestroms (`internal/wire`): 2 Byte Länge, 1 Byte Art, big-endian, höchstens 64 Byte; NaN,
  Unendlich und Kanten > Bottom werden abgewiesen, Anteile auf 0–1 geklemmt. Neue Arten brauchen einen Test in
  `wire_test.go` und eine Mutation in `verify/edits/rahmen-gueltig.json`.
- „Wer ist aktiv“: Der Sender setzt `active` auf das Ziel; der Empfänger meldet sich bei den übrigen Nachbarn (nicht beim
  Sender, sonst überholt eine verspätete Meldung den Rückweg) und nur solange der Besuch läuft; kommt die Maus zurück,
  meldet sich der Sender bei allen. `setActive` zählt `activeSeq` nur bei echter Änderung hoch.
- Die Maus weitergeben und empfangen gibt es nur unter Wayland/wlroots; X11, KDE und GNOME brauchen eigene Backends.
- Das Kopplungsprotokoll liest erst die erste Nachricht und prüft dann den Zustand – sonst schließt der wartende
  Rechner, bevor der andere geschrieben hat (broken pipe statt klarer Meldung).
- Kopplung speichert erst nach Zustimmung beider Seiten: Der Beitretende schickt nach dem Hello des wartenden Rechners
  eine versiegelte Bestätigung (dritter Schlüssel aus HKDF, jeder Schlüssel versiegelt genau eine Nachricht), der
  wartende Rechner antwortet mit einem Quittungsbyte. Neue Nachrichten im Protokoll brauchen einen eigenen Schlüssel.
- Adresse und Port eines Nachbarn lernt der Dienst aus dessen Ping (Absender-IP, `port`); in Tests
  ist das immer 127.0.0.1.
- Die wartende Seite prüft beim Koppeln auch die Seite (`pairCheck`): Ist die Gegenseite des Vorschlags dort schon
  belegt, lehnt sie ab und nennt das passende `--seite`. Das Hello des Beitretenden trägt dafür `seite`.
- `seamwalk anordnen` lehnt eine belegte Seite ab (wie `koppeln`); beim Ping meldet jeder Nachbar mit `seite_von_dir` und
  `seite_zeit`, wo er den Anfragenden sieht und seit wann. Weicht das ab, gilt die neuere Einstellung: der Rechner mit
  der älteren übernimmt sie beim Ping (`noteSideDrift`); fehlt die Zeit, warnen `nachbarn`, `pruefen` und das Log.
- `seamwalk entkoppeln` schickt dem Nachbarn „abmelden“ (`handleFarewell`), damit er uns auch vergisst; der Beitretende
  probiert bei belegter Seite selbst die übrigen durch, wenn der Mensch keine gewählt hat (`sideClashMark`).
- `senden` ohne `--an`: aktiver Nachbar, sonst der einzige, sonst der zuletzt besuchte (`lastVisited`).
- Die User-Unit kommt aus `Unit()` und steht in `contrib/systemd/`; Sway und
  Hyprland ohne uwsm starten `graphical-session.target` nicht – `einrichten` und `pruefen` sagen es.
- Kopien mit dem Typ `x-kde-passwordManagerHint` (Passwortverwalter) liest der Adapter nie (`desktop.IsSecret`).
- Aufnahmen enden nach `dictation.MaxRecording` von selbst (`limitRecording`); `stop` ist danach beliebig oft aufrufbar.
- Das Zertifikat des Kanals trägt den neutralen Namen „seamwalk“; bei bestehenden Identitäten bleibt der alte
  Name im Zertifikat, bis `identity/` neu erzeugt wird.
- „Wer hat die Maus“ trägt einen Zähler (`activeSeq`, Meta `aktiv`, im Ping `aktiv_zaehler`): der höhere gewinnt, so
  kennt auch ein Rechner, der nicht direkt mit dem Ziel gekoppelt ist, die Maus. Der Sitz-Rechner startet mit Zähler 1.
- Fällt der aktive Nachbar aus (zwei verpasste Pings) oder wird er entkoppelt, geht „aktiv“ zurück auf den Sitz-Rechner
  (`resetActiveIfLost`, `dropActive`, auch beim Entkoppeln und in `Reload`); ein Rechner, mit dem man nicht gekoppelt ist,
  bleibt unbeurteilt. `Target` (senden ohne `--an`) überspringt Rechner, die zwei Pings verpasst haben (`looksOff`).
  Die Kanten stellt `refreshEdges` aus Modus, Kantentaste und Nachbarn; Streifen gibt es nur zu Nachbarn, die da stehen.
  Eine Kantentaste (`druecken`, `loslassen`, `wechseln`) wirkt nur auf diesem Rechner; ein Besuch beendet eine gehaltene
  Taste (`edge.Release` in `onVisit`). Bei gleichem Zähler gewinnt der größere Name (`learnActive`).
- Beim Start wird die vorhandene Zwischenablage nur gemerkt (`clip.Sync.Baseline`), nicht verschickt.
- Der X11-Zwischenablage-Poller liest alle 700 ms den ganzen Inhalt; ein Vergleich nur der TARGETS würde geänderten
  Text gleichen Typs übersehen (offen, nur bei großen Bildern spürbar).
- Unix-Socket-Pfade sind auf 108 Bytes begrenzt: Tests mit Sockets legen sie unter einem kurzen Ordner an.

## Ablage im Projekt

Pläne `docs/plaene/`, Entscheidungen `docs/entscheidungen/`, Berichte `docs/berichte/`, Rohdaten `work/`
(gitignoriert), Waybar- und systemd-Beispiele `contrib/`.
