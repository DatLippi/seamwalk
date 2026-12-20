# Ablage empfangener Dateien und Prüfung von peers.json

Stand: 2026-12-21 · Anlass: Sicherheitsprüfung 2026-12-20, Befunde S19 (führender Bindestrich mit „- -“ umgehbar),
S36 (Empfangsordner 0755, Dateien 0644 ohne `UMask=0077`), S37 (Datei liegt während der Übertragung unter ihrem
endgültigen Namen) und S38 (ungültige `kante`/`seite` in peers.json öffnen still).

## Entscheidung

### Dateinamen (S19)

`SafeName` schneidet Leerraum und Bindestriche am Anfang abwechselnd ab, bis sich nichts mehr ändert. Ein Durchgang
reichte nicht: Aus „- --x“ wurde „--x“, ein Name, den `tar cf a.tar *` im Download-Ordner als Option liest.

### Rechte (S36)

- Der Zielordner entsteht mit **0700**, die Datei mit **0600**, unabhängig von der UMask. Bisher verließ sich der
  Dienst auf `UMask=0077` der Unit; bei einem Start von Hand galten 0755 und 0644.
- Der **eigene Standardordner** `~/Downloads/seamwalk` wird auch dann auf 0700 gesetzt, wenn ihn eine ältere Fassung
  offen angelegt hat. Er gehört seamwalk.
- Ein **eingestellter Ordner** (`downloads` in config.json, etwa `~/Downloads`) gehört dem Nutzer: seamwalk ändert
  seine Rechte nicht, nur die Dateien darin sind 0600. Fehlt er, entsteht er mit 0700.
- Fehlende Elternordner (meist `~/Downloads`) entstehen mit den üblichen Rechten (0755 abzüglich UMask), wie sie
  xdg-user-dirs anlegen würde. Der Ordner des Nutzers ist kein Teil von seamwalk.
- „Ordner öffnen“ in der Oberfläche nimmt denselben Weg (`node.EnsureDownloadDir`).

### Teilname bis zum letzten Byte (S37)

- Eine ankommende Datei liegt bis zum letzten Byte unter `.seamwalk-teil-*` im Zielordner (gleiches Dateisystem,
  also ein Umbenennen ohne Kopie). Erst wenn Länge und Kopplung stimmen, bekommt sie ihren freien Namen.
- Das Umbenennen darf nie eine fremde Datei überschreiben. `freePath` belegt den freien Namen exklusiv mit einer
  leeren Datei, `rename` ersetzt genau diese. Verworfen: `link` + `unlink` (geht nicht auf FAT/exFAT, etwa einem
  USB-Stick als Zielordner) und `renameat2(RENAME_NOREPLACE)` (nicht auf jedem Dateisystem, etwa manchen
  FUSE-Dateisystemen).
- Beim Start löscht der Dienst Teildateien eines abgebrochenen Laufs (Absturz, Stromausfall). Ein laufender Empfang
  hält seine Teildatei mit `flock`; eine gehaltene bleibt liegen, falls ein zweiter Dienst denselben Ordner nutzt.
  Verworfen: eine Altersgrenze (eine langsame Übertragung kann beliebig alt werden) und die PID im Namen (PIDs werden
  wiederverwendet).
- Einen Dateinamen mit dem Teilpräfix nimmt der Dienst von Nachbarn nicht an, sonst hielte das Aufräumen beim
  nächsten Start eine fertige Datei für einen Rest. Die Liste „Empfangen“ der Oberfläche zeigt Teildateien nicht.
- Verworfen: ein eigener Unterordner für Teildateien. Er bliebe dauerhaft im Ordner des Nutzers liegen, und eine
  Datei gleichen Namens, die ein Nachbar vorher schickt, hätte ihn blockiert.

### peers.json (S38)

- Eine ungültige `seite`, `seite_drueben` oder ein unbekannter `kante`-Wert bricht das Laden ab, mit Datei und Rechner
  in der Meldung, wie bei config.json. Bisher galt ein unbekannter Modus als „wie alle“ (im Modus nahtlos also offen)
  und eine ungültige Seite als „unten“.
- `Add` und `Update` speichern nichts, was beim Lesen scheitern würde; sonst sperrte ein einziger Eintrag die ganze
  Datei für alle Prozesse. Der Store ohne Datei (Tests, Vorführung) bleibt nachsichtig.
- `edge.KindFor` behandelt einen unbekannten eigenen Modus zusätzlich als **gesperrt**. Mit der Prüfung beim Lesen
  kommt er nicht mehr an; falls doch, bleibt die Kante zu.
- Folge: Ein von Hand beschädigter Eintrag hält den Dienst beim Start an (systemd zeigt die Meldung), und ein
  laufender Dienst behält bei `Reload` den alten Stand. Auch `seamwalk entkoppeln` braucht dann zuerst die
  Korrektur von Hand. Das ist gewollt: Erreichbar ist der Fall nur durch Handbearbeitung, und ein klarer Abbruch ist
  besser als eine still offene Kante.

## Prüfung

`internal/node/dateien_test.go` (`TestSafeNameNeverStartsWithDash`, `TestReceivedFilesPrivateRegardlessOfUmask`,
`TestFileArrivesUnderPartNameUntilComplete`, `TestStalePartsRemovedAtStart`), `TestPeersFileRejectsInvalidSideAndEdge`
in `internal/trust/`, `TestUnknownPeerEdgeStaysClosed` in `internal/edge/`; Ledger-Zeilen `datei-ablage`,
`vertrauensliste-namen` und `kante-modus` mit Mutationen.
