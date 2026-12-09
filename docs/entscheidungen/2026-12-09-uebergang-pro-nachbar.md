# Eigener Modus pro Übergang

Stand: 2026-12-09 · Anlass: Wunsch des Besitzers während der Grind-Runde 1 („den Übergang zwischen rechner-a und
rechner-b sperren, rechner-a und rechner-c bleiben nahtlos“).

## Entscheidung

- Jeder Nachbar kann einen eigenen Modus für den Weg **von diesem Rechner** zu ihm haben: nahtlos, halten,
  umschalten oder gesperrt. Leer heißt „wie alle Kanten“ (`kante` in `config.json`).
- Gespeichert in `peers.json` beim Nachbarn (`kante`), nicht in `config.json`: Der Modus gehört zum Übergang und
  verschwindet mit dem Entkoppeln. Neu koppeln (`koppeln --ersetzen`, neuer Name desselben Rechners) behält ihn.
- `gesperrt` gibt es nur pro Übergang. Für alle Kanten gibt es weiter nur nahtlos, halten, umschalten.
- Die Platz-Regel hat Vorrang: Der Weg zurück zum Platz-Rechner bleibt offen, auch wenn er gesperrt ist. Sonst
  könnte die Maus auf einem fremden Rechner hängen bleiben.
- Die Freigabe-Taste ist dieselbe wie für alle Kanten. `kante wechseln` schaltet im nahtlosen Modus nur dann alle
  Kanten auf „umschalten“, wenn kein Übergang selbst „umschalten“ hat; sonst schaltet sie nur diese Übergänge.
- Ein unbekannter Eintrag in `peers.json` gilt als „wie alle“ statt als offen oder zu.

## Verworfen

- **Sperre auf beiden Seiten gleichzeitig** (der Nachbar übernimmt sie über den Kanal): braucht eine neue Nachricht
  und Abgleich wie bei der Seite. Der Bedarf war nur die Richtung vom Platz weg; der Rückweg ist ohnehin durch die
  Platz-Regel offen. Kann später kommen.
- **Eigener Tastenzustand pro Übergang**: mehr Tasten, mehr Bindungen; eine Taste für alle gesperrten Übergänge
  reicht für zwei bis drei Nachbarn.

## Prüfung

`internal/edge/props_test.go` (erschöpfend, mit eigenem Modus und kaputtem Eintrag), `TestPeerEdgeOnlyThatTransition`
in `internal/node/node_test.go` (drei Rechner), Ledger-Zeile `kante-modus`.
