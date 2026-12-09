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

Alle Punkte dieses Abschnitts sind am 2026-12-09 umgesetzt (O355, O356): Bericht `docs/berichte/2026-12-09-offene-punkte.md`.
Die Ledger-Zeilen sind erneuert und halten.
