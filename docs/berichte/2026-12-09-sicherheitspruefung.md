# Sicherheitsprüfung 2026-12-09

Stand: 2026-12-09 · Prüfung des ganzen Repos auf Stand `2a96d64` mit dem Skill `security-audit` (Cloudflare), Profil
`quick`. Gelesen wurde der Quelltext; jeder Befund wurde mit einem Test in einer Sandbox ohne Netz gezeigt (bwrap, leere
Umgebung, Repo nur lesbar). Die Rohdaten des Laufs (Befundliste, Abdeckung, Tests der Prüfer) liegen außerhalb des Repos.

## Ergebnis

Die Grenze gegen Fremde im Netz hält: TLS 1.3 mit gegenseitigem Fingerabdruck, CPace-Kopplung mit Sperre nach drei
Fehlversuchen, Dateinamen ohne Pfad, GUI-Wächter mit Host, Cookie, `X-Seamwalk` und Origin. Die Schwächen lagen beim
**Widerruf** (Entkoppeln wirkte nicht auf schon Laufendes), beim **Mikrofon** und beim **GUI-Schlüssel gegenüber anderen
Konten auf demselben Rechner**.

## Befunde und Korrektur

| Schwere | Befund | Korrektur | Regressionstest |
|---|---|---|---|
| mittel | Eine vor dem Entkoppeln geöffnete, noch leere Verbindung durfte danach Anfragen stellen (`einfuegen`, `sperren`) | `serveConn` hält die Frist bis zum Kopf und prüft den Fingerabdruck nach dem Kopf erneut; offene Verbindungen und Ströme je Fingerabdruck, `Server.DropPeer` schließt sie | `TestHeldConnectionRejectedAfterUnpair`, `TestDropPeerEndsStream` |
| mittel | Ein laufender Eingabestrom überstand das Entkoppeln: Bewegungen und Tasten kamen weiter an | `visit.Controller.Drop` beendet Besuch und Strom; die Empfangsschleife prüft bei jedem Rahmen, ob der Nachbar noch an der Kante steht | `TestDropEndsVisitOfUnpairedPeer` |
| mittel | Der GUI-Schlüssel stand in der Befehlszeile des Browsers (`/proc/<pid>/cmdline`, für jedes Konto lesbar) | `seamwalk gui` schreibt eine Startseite (0600) in den Laufzeitordner und gibt dem Browser nur deren Pfad | `TestLauncherKeepsTokenOutOfArgv` |
| niedrig | Ein zweiter Prozess mit altem Stand der Vertrauensliste schrieb einen entkoppelten Rechner zurück | `Add`/`Update`/`Remove` lesen `peers.json` unter `flock` (`peers.json.sperre`) neu, ändern und schreiben; `TakeGone` meldet dem Dienst, wer verschwunden ist | `TestStaleStoreDoesNotRestoreRemovedPeer` |
| niedrig | Jeder gekoppelte Nachbar konnte das Mikrofon starten, ohne Einstellung, Meldung oder Logzeile | Einstellung `diktat.mikro_verleihen` (`platz` Standard, `alle`, `aus`); Meldung und Logzeile bei jedem Start | `TestMicLentOnlyBySeatByDefault` |
| niedrig | Die Aufnahme eines Nachbarn lief nach dem Entkoppeln weiter, ihre Datei blieb liegen; gleichzeitige Starts hinterließen verwaiste Rekorder | `node.forget` beendet und löscht die Aufnahme; Starten und Eintragen unter `recMu`, Start nur für noch gekoppelte Rechner | `TestFarewellEndsRecordingAndRemovesFile` |
| niedrig | Aufnahmen lagen mit 0644 im gemeinsamen `/tmp` | eigener Ordner `~/.cache/seamwalk/aufnahme` (0700), alte Aufnahmen werden beim Start gelöscht | `TestRecordingDirIsPrivate` |

Jeder Test scheitert ohne die Korrektur (für den Kanal-Test durch Entfernen der zweiten Prüfung gezeigt).

## Offen

- **Braucht Prüfung:** Ob der Browser das GUI-Cookie auch an einen anderen Port auf 127.0.0.1 schickt (Cookies sind nicht
  an Ports gebunden). Prüfung am Testrechner mit einem zweiten Server im selben Browserprofil. Abhilfe wäre ein
  Einmal-Ticket in der Adresse, das gegen ein eigenes Cookie-Geheimnis getauscht wird.
- **Nicht gesucht (Profil `quick`):** fremde Texte (mDNS-Namen, Fehlertexte, Dateinamen) gehen ungefiltert ins Terminal und
  an `notify-send`; `listenHost` fällt im Tailscale-Modus auf alle Schnittstellen zurück, wenn `tailscale ip -4` scheitert;
  `einfuegen` und die Ferntranskription tippen ohne die Regeln des Besuchs.
- **Härtung:** Grenze gleichzeitiger Anfragen im Kanal; Größengrenze für empfangene Dateien; `notify-send` mit `--`;
  `aktiv_zaehler` gegen Überlauf prüfen; `anordnen` von außen gegen belegte Seiten prüfen; gitleaks-Image per Digest;
  Chmod-Fehler und `SO_PEERCRED` am Steuer-Socket; `govulncheck` in der CI; `UMask=0077` in der Unit.
- Die Ledger-Zeilen `kanal-vertrauen`, `besuch-besitzer`, `datei-ablage`, `vertrauensliste-namen` und `system-ende-zu-ende` decken
  geänderte Dateien ab und sind mit `100x verify mutate` zu erneuern.
