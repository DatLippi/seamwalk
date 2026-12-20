# Grenzen für Transkription und ankommende Dateien

Stand: 2026-12-20 · Anlass: Sicherheitsprüfung 2026-12-20, Befunde S07 (Transkription ohne Gleichzeitigkeitsgrenze)
und S08 (freier Platz je Datei geprüft, nicht über alle laufenden Übertragungen).

## Entscheidung

### Transkription

- Auf einem Rechner läuft **eine Transkription zur Zeit**, die eigene und die für Nachbarn zusammen
  (`transcribeRun`). whisper.cpp lädt das Modell je Aufruf und belegt GPU oder CPU; zwei gleichzeitig sind nicht
  schneller als nacheinander.
- Hinter der laufenden dürfen **zwei Anfragen von Nachbarn warten** (`TranscribeQueue`); jede weitere lehnt der
  Rechner sofort ab, mit der Meldung „… transkribiert gerade schon und hat 2 weitere in der Warteschlange – gleich
  noch einmal versuchen“. Der Platz in der Warteschlange wird genommen, bevor die Aufnahme (bis 19 MiB) gelesen wird:
  Abgelehnte Anfragen halten keinen Speicher.
- Das eigene Diktat wartet ohne Platzgrenze in der Warteschlange: Es gibt je Rechner höchstens eines (Phase
  „transkribiert“), und es soll nicht an fremden Anfragen scheitern.
- Eine Transkription für einen Nachbarn läuft mit dem Kontext der Verbindung (`channel.Request.UntilHangup`): Schließt
  der Nachbar die Verbindung, endet der whisper-Prozess. Bisher lief er mit dem Kontext des Dienstes bis zur Frist von
  120 s weiter.
- **Keine Einstellung, wer transkribieren darf.** Jeder gekoppelte Nachbar darf es, wie bisher. Gründe: Koppeln heißt
  schon volles Vertrauen (ein Nachbar tippt und klickt bei einem Besuch); was die Transkription von sich aus
  gefährlich machte, war die fehlende Grenze, nicht der Zugriff. Eine Einstellung bräuchte als Standard „alle“, damit
  `diktat.server` auf den anderen Rechnern weiter geht, und änderte dann für niemanden etwas. Anders als beim Mikrofon
  (`diktat.mikro_verleihen`) erfährt der Nachbar über die Transkription nichts von diesem Rechner.

### Ankommende Dateien

- Prüfen und Vormerken einer Datei sind ein Schritt unter einer Sperre (`reserveDisk`, `diskMu`): Der freie Platz
  muss für die neue Datei **und den Rest aller laufenden Übertragungen** reichen, DiskReserve (1 GiB) bleibt frei.
- Vorgemerkt bleibt nur, was eine Übertragung **noch schreiben wird** (angekündigte Länge minus Geschriebenes,
  `countingWriter`). Was schon in der Datei steht, zieht der freie Platz selbst ab; sonst würde eine fast fertige
  große Datei jede weitere abweisen.
- Ein Nachbar schickt höchstens **vier Dateien gleichzeitig** (`MaxFilesPerPeer`). seamwalk selbst schickt eine nach
  der anderen (`senden`, Oberfläche); vier lassen Raum für zwei Befehle nebeneinander.

## Verworfen

- **Wartende Transkriptionen ohne Grenze, nur eine laufende**: hält je wartender Anfrage bis zu 19 MiB Aufnahme im
  Speicher und lässt einen Nachbarn die Warteschlange für alle anderen beliebig lang machen.
- **Kontext der Verbindung für alle Anfragen** (im Kanal, nicht nur für die Transkription): Der Kanal kann erst nach
  den Nutzdaten auf das Ende der Verbindung lauschen, und Handler wie die Zwischenablage starten Programme mit dem
  Kontext. Die Transkription ist die einzige Anfrage, die lange rechnet; sie fragt den Kontext ausdrücklich an.
- **Ganze angekündigte Länge vormerken, bis die Datei fertig ist**: einfacher, weist aber Dateien ab, für die Platz
  ist, solange eine große Übertragung läuft.
- **Einstellung `diktat.transkription_verleihen`**: siehe oben.

## Prüfung

`TestTranscribeRunsOneAtATimeWithShortQueue`, `TestTranscribeEndsWhenNeighbourHangsUp`,
`TestConcurrentFilesShareDiskReserve`, `TestFilesPerPeerAreLimited`, `TestDiskReservationCountsOnlyUnwrittenBytes`
in `internal/node/node_test.go`; Ledger-Zeilen `transkription-grenze` und `datei-platz` mit Mutationen in
`verify/edits/`.
