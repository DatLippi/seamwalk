# An einer Kante steht ein Nachbar

Stand: 2026-12-21 · Anlass: Sicherheitsprüfung 2026-12-20, Befund S10. Standen zwei Nachbarn an einer Kante, prüfte
die Freigabe (`sideOpen`) den ersten nach Namen, der Besuch ging aber zum letzten (`neighbourSides`), auch wenn dessen
Übergang gesperrt war. Doppelt belegen ließ sich eine Kante durch zwei gleichzeitige `anordnen` (Prüfung und Schreiben
in zwei Schritten), durch eine Kopplung, die die Belegung nur als Warnung meldete, und durch eine unbekannte `seite` in
peers.json, die als „unten“ galt.

## Entscheidung

- Die Vertrauensliste hält die Regel selbst: `trust.Store.Add`, `Update` (wenn sich die Seite ändert) und das neue
  `SetSide` prüfen die Belegung unter derselben Dateisperre, unter der sie schreiben, und liefern sonst
  `*trust.SideTakenError`. `handleArrange`, `Arrange`, der Ping-Abgleich und `seamwalk anordnen` ohne Dienst nutzen
  `SetSide`. Derselbe Rechner (gleicher Fingerabdruck, auch unter neuem Namen) verdrängt nur sich selbst.
- Eine unbekannte `seite` in peers.json lässt das Laden scheitern, wie schon ein ungültiger Fingerabdruck oder eine
  unbekannte `seite_drueben`. Eine leere Seite bleibt erlaubt und heißt: keine Kante.
- Ziel und Freigabe kommen aus demselben Eintrag (`sidePeers`, je Kante der erste nach Namen). Eine peers.json aus
  einer älteren Version mit zwei Nachbarn an einer Kante lädt weiter; `seamwalk pruefen` und das Protokoll nennen
  den zweiten samt dem Befehl zum Umstellen (`SideConflict`).
- Die Kopplung lehnt beim Speichern ab, wenn die Seite inzwischen belegt ist, statt nur zu warnen. Sagt der Beitretende
  keine Seite (ältere Version), nimmt die wartende Seite die erste freie statt immer „links“.

## Folgen

Eine Kopplung, die genau in diesem Fenster auf eine belegte Seite trifft, ist nur auf einer Seite gespeichert; die
Meldung nennt den Befehl zum Aufräumen auf dem anderen Rechner. Das Fenster ist kurz: `pairCheck` prüft die Seite
schon während des Protokolls.

## Verworfen

- **Bei zwei Nachbarn die Kante ganz schließen:** sicher, aber es sperrte Nutzer einer alten peers.json ohne
  Ankündigung aus. Der erste nach Namen bekommt die Maus, und `pruefen` sagt es.
- **Kopplung bei belegter Seite auf eine freie Seite umstellen:** Der andere Rechner hätte dann eine andere Anordnung
  gespeichert als dieser, und der Ping-Abgleich hätte sie zurückgedreht.
