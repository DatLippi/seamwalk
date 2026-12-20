# Platz-Angabe eines Nachbarn öffnet nichts

Stand: 2026-12-20 · Anlass: Sicherheitsprüfung 2026-12-20, Befund S01 (dazu der Hinweis S34). Ein gekoppelter
Nachbar konnte sich per Ping (`platz=true`) zum Platz-Rechner erklären. Das öffnete einen Übergang, der hier auf
`gesperrt` stand, und holte bei `diktat.mikro = platz` die Aufnahme zu ihm.

## Entscheidung

- `platz` im Ping (und in der Kopplung) bleibt die Angabe des Nachbarn. Sie steht weiter in `peers.json` und wird
  angezeigt („(Platz)“, Schild „Platz“), gewährt aber nichts.
- **Kanten:** Offen ohne Rücksicht auf den Modus ist nur der Rückweg zu dem Nachbarn, von dem dieser Rechner gerade
  einen Besuch empfängt (`edge.Mode.Allowed(peer, receivingFrom)`). Den Streifen dafür hält `visit.Controller` ohnehin
  (EdgeWatch an der Eintrittskante). Damit bleibt niemand auf einem fremden Rechner hängen, und `gesperrt` gilt auch
  zum Platz-Rechner. Die Ledger-Zeile `kante-modus` sagt das jetzt so.
- **Mikrofon:** `diktat.mikro = platz` nimmt nur bei einem Nachbarn auf, der sich Platz-Rechner nennt **und** diesen
  Rechner gerade steuert (laufender Besuch von ihm). Sonst wird hier aufgenommen. Ein Besucher tippt hier ohnehin,
  das Mikrofon gibt ihm also nichts dazu.
- **Zwei Platz-Rechner:** Nennen sich mehrere Rechner Platz-Rechner (dieser eingeschlossen), warnt `seamwalk pruefen`
  (`node.SeatConflict`), und der Dienst schreibt es ins Protokoll, sobald ein Ping es auslöst.
- **S34:** Der Kantenmodus gilt nur für den Weg von hier hinaus; ein eingehender Besuch wird unabhängig davon
  angenommen. Das steht jetzt in README, AGENTS.md und im Kopf von `internal/edge/edge.go`. Eine Einstellung
  „eingehend abweisen“ je Nachbar gibt es nicht; ein Nachbar, dem man keine Steuerung zutraut, wird entkoppelt.

## Abweichung von der Vorgabe

Die Vorgabe nannte als zweiten Weg zum offenen Rückweg „der Platz ist lokal festgelegt“. Eine lokale Festlegung, welcher
Nachbar der Platz-Rechner ist, gibt es nicht, und sie wäre ein neues Feld mit eigener Bedienung. Gebraucht wird sie
nicht: Wer den Weg zu einem Nachbarn immer offen haben will, lässt den Übergang dorthin auf „nahtlos“ (oder „wie
alle“). Das ist die lokale Festlegung, und sie wirkt jetzt so, wie sie dasteht. Für das Mikrofon ist ein Rechnername
in `diktat.mikro` die lokale Festlegung; „platz“ folgt dem laufenden Besuch.

## Verworfen

- **Platz nur aus der Kopplung übernehmen, nicht aus dem Ping:** Ältere `peers.json` unterscheiden das nicht, und eine
  geänderte Einstellung käme nur durch neues Koppeln an. Die Kopplung ist außerdem ebenfalls eine Angabe des Nachbarn.
- **`dropActive` an die Platz-Angabe binden:** „Aktiv“ kann ein Nachbar schon über den Zähler im Ping setzen
  (`learnActive`); die Platz-Angabe gibt dort nichts dazu. Das bleibt einem eigenen Befund vorbehalten.
- **Rückweg in `sideOpen` aus `visPrev`:** `visPrev` hinkt dem Controller nach (Notify kommt nach Refresh); nach
  dem Ende eines Besuchs bliebe der Streifen offen. `sideOpen` fragt deshalb ohne Besuch, nur der Status nutzt `visPrev`.

## Einschränkung

Kette A → B → C mit `diktat.mikro = platz` auf C: C wird von B gesteuert, nicht von A, und nimmt deshalb selbst auf,
auch wenn C mit A gekoppelt ist. Vorher nahm A auf.

## Prüfung

`TestSeatClaimByPingKeepsLockedTransitionShut`, `TestSeatClaimByPingDoesNotTakeMicrophone`,
`TestMicOnSeatOnlyWhileSeatControlsThisMachine`, `TestLockedReturnPathOpenOnlyDuringVisitFromThatPeer`,
`TestSeatConflictNamesEveryClaimant` (`internal/node/platz_test.go`), `TestReturnPathOpenOnlyForVisitingPeer` und
`TestPropEdgeMode` (`internal/edge/`). Ledger-Zeilen `kante-modus` (geändert) und `platz-angabe` (neu). Die vier
Knotentests scheitern auf dem Stand vor der Änderung.
