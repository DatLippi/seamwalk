# Grenzen für Transkription und ankommende Dateien

Stand: 2026-12-20 · Anlass: Sicherheitsprüfung 2026-12-20, Befunde S07 (Transkription ohne Gleichzeitigkeitsgrenze)
und S08 (freier Platz je Datei geprüft, nicht über alle laufenden Übertragungen).

## Entscheidung

### Transkription

- Auf einem Rechner läuft **eine Transkription zur Zeit**, die eigene und die für Nachbarn zusammen
  (`transcribeRun`). whisper.cpp lädt das Modell je Aufruf und belegt GPU oder CPU; zwei gleichzeitig sind nicht
  schneller als nacheinander.
- Hinter der laufenden dürfen **zwei Anfragen von Nachbarn warten** (`TranscribeQueue`); jede weitere lehnt der
  Rechner sofort ab, mit der Meldung „Warteschlange für Transkriptionen auf … ist voll (3 Plätze belegt) – gleich noch
  einmal versuchen“. Der Platz in der Warteschlange wird genommen, bevor die Aufnahme (bis 19 MiB) gelesen wird:
  Abgelehnte Anfragen halten keinen Speicher.
- **Ein Platz je Nachbar** (`takeTranscribeSlot`, `transcribeBy`): Ein Nachbar hat höchstens eine Anfrage zur Zeit,
  die zweite lehnt der Rechner ab („… schon eine Transkription – erst die fertig werden lassen“). Weil der Platz vor
  den Nutzdaten genommen wird, könnte ein Nachbar sonst mit drei stummen Anfragen die ganze Warteschlange belegen,
  ohne dass etwas läuft. Ein Diktat schickt ohnehin eine Aufnahme nach der anderen.
- Das eigene Diktat wartet ohne Platzgrenze in der Warteschlange: Es gibt je Rechner höchstens eines (Phase
  „transkribiert“), und es soll nicht an fremden Anfragen scheitern.
- Eine Transkription für einen Nachbarn läuft mit dem Kontext der Verbindung (`channel.Request.UntilHangup`): Schließt
  der Nachbar die Verbindung, endet der whisper-Prozess. Bisher lief er mit dem Kontext des Dienstes bis zur Frist von
  120 s weiter.
- **Eine Lesefrist ist kein Auflegen.** `UntilHangup` löscht die Lesefrist der Verbindung, nachdem die Nutzdaten gelesen
  sind, und erst dann lauscht der Wächter auf das Ende. Der Kanal kann für die Nutzdaten eine Fortschrittsfrist setzen (Befund S06,
  30 s); bliebe sie stehen, endete jede Transkription, die länger rechnet, und jede wartende Anfrage nach 30 s, obwohl
  der Nachbar noch auf die Antwort wartet. Kam die Aufnahme nicht vollständig an, ist der Nachbar schon weg: Der
  Kontext endet sofort, ohne Wächter, weil der Kanal dann selbst noch auf der Verbindung liest.
- Lehnt der Transkriptions-Rechner ab, transkribiert der Nachbar lokal und der Hinweis nennt die Ablehnung
  („Transkriptions-Rechner … hat abgelehnt (…) – lokal transkribiert“), statt „nicht erreichbar“ zu melden.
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
- Vorgemerkt wird die angekündigte Länge, auch wenn noch keine Daten fließen. Ein Nachbar kann so bis zu 4 × 16 GiB
  vormerken und anderen Nachbarn Dateien verwehren, solange seine Übertragungen offen sind. Das bleibt so: Ein
  gekoppelter Nachbar kann dieselbe Menge auch wirklich schicken, und die Dateien blieben dann liegen; eine Vormerkung
  verschwindet mit der Verbindung. Die Meldung nennt den vorgemerkten Platz.

## Verworfen

- **Wartende Transkriptionen ohne Grenze, nur eine laufende**: hält je wartender Anfrage bis zu 19 MiB Aufnahme im
  Speicher und lässt einen Nachbarn die Warteschlange für alle anderen beliebig lang machen.
- **Kontext der Verbindung für alle Anfragen** (im Kanal, nicht nur für die Transkription): Der Kanal kann erst nach
  den Nutzdaten auf das Ende der Verbindung lauschen, und Handler wie die Zwischenablage starten Programme mit dem
  Kontext. Die Transkription ist die einzige Anfrage, die lange rechnet; sie fragt den Kontext ausdrücklich an.
- **Ganze angekündigte Länge vormerken, bis die Datei fertig ist**: einfacher, weist aber Dateien ab, für die Platz
  ist, solange eine große Übertragung läuft.
- **Einstellung `diktat.transkription_verleihen`**: siehe oben.
- **Eine Warteschlange ohne Grenze je Nachbar**: Ein Nachbar belegt mit stummen Anfragen alle Plätze, die anderen
  bekommen die Ablehnung, obwohl nichts läuft.
- **Vormerkung erst, wenn Daten fließen**: Dann prüft jede Datei wieder für sich, und gleichzeitige Dateien schreiben
  die Platte über die Reserve hinaus voll (der Befund S08 selbst).

## Prüfung

`TestTranscribeRunsOneAtATimeWithShortQueue`, `TestSilentRequestsOfOneNeighbourLeaveQueueForOthers`,
`TestTranscribeEndsWhenNeighbourHangsUp`, `TestRefusedRemoteTranscriptionIsNamedInNote`,
`TestConcurrentFilesShareDiskReserve`, `TestFilesPerPeerAreLimited`, `TestDiskReservationCountsOnlyUnwrittenBytes`
in `internal/node/node_test.go`, `TestUntilHangupOutlastsReadDeadline` und
`TestUntilHangupEndsAtOnceOnTruncatedBody` in `internal/channel/channel_test.go`;
Ledger-Zeilen `transkription-grenze` und `datei-platz` mit Mutationen in `verify/edits/`.
