# Entscheidung: Übersicht als Karte des ganzen Netzes

Datum: 2026-12-20 · Status: umgesetzt (Branch `100x/netz-karte`)

## Was

Die Übersicht der Oberfläche zeigt nicht mehr nur diesen Rechner und seine eigenen Nachbarn auf festen Plätzen, sondern
das ganze Netz auf einem Raster. Jeder Rechner lässt sich auf jedes Feld ziehen; die Karte ist die Einstellung:

- Gekoppelte Rechner, die sich auf der Karte berühren, haben an dieser Seite einen Übergang.
- Gekoppelte Rechner, die sich nicht berühren, stehen „abseits“: weiter gekoppelt, Übergang zu (`trust.Peer.Away`,
  `abseits` in `peers.json`).
- Zwischen nicht gekoppelten Rechnern gibt es nie einen Übergang; die Karte zeigt einen Ketten-Knopf in der Fuge.

## Warum

Lippi wollte „von allen Geräten auch immer alle Geräte sehen“ und „frei alle Geräte von A nach B verschieben“, um die
Übergänge einzustellen. Auf die Rückfrage (Karte nur der eigenen Nachbarn oder ganzes Netz) kam „Ganzes Netz“: Die
Rechner tauschen ihre Übergänge im Ping aus, und ein Zug auf einer Karte stellt auch Übergänge zwischen zwei anderen
gekoppelten Rechnern um.

## Wie

- Netzsicht (`internal/netz/netz.go`): Jeder Dienst meldet im Ping seinen eigenen Eintrag und die gehörten. Weil die
  Berichte nicht beglaubigt sind, gilt über einen direkt gekoppelten Rechner nur dessen eigener Eintrag, ein Stand mehr
  als 10 min voraus zählt nicht, ein Nachbar bringt höchstens 8 fremde Rechner neu hinein, und Einträge verfallen nach
  2 min ohne neueren Stand.
- Karte und Plan (`internal/netz/karte.go`): `LayoutHinted` legt das Netz aufs Raster (offene Übergänge berühren sich,
  abseits mit Abstand, gemerkte Lage aus `karte.json` für lose Teile); `Plan` macht aus einer neuen Lage Aufträge.
- Aufträge (`internal/node/netzkarte.go`): Ist dieser Rechner ein Ende, stellt er selbst um wie `seamwalk anordnen`.
  Sonst geht `netzauftrag` über gekoppelte Rechner (höchstens 6 Stationen) an ein Ende. Ein Auftrag koppelt nie und
  stellt nur einen Übergang zwischen zwei Rechnern um, die miteinander gekoppelt sind. Bremse je Absender und je
  Ursprung (24 in 10 s). Blockieren sich zwei Aufträge (Tausch), stellt `ApplyLayout` einen davon kurz abseits.
- Ein Zug schickt die bewegten Rechner mit (`bewegt`); `netz.Focus` behält nur die Aufträge für deren Übergänge und
  für Kanten, die diese Aufträge brauchen. Was schon vorher nicht aufs Raster passte (Ring mit Übergang über Eck,
  Abweichung irgendwo im Netz), bleibt, bis „So übernehmen“ den ganzen Plan ausführt. Vorher stellte jeder Zug das
  ganze Netz auf das Bild dieser Karte um, auch Übergänge, die niemand angefasst hatte (Richter Runde 1, F1).
- Abseits gilt in beide Richtungen: Der Eingabekanal weist Besuche von einem abseits stehenden Nachbarn ab. Ein
  Nachbar mit seamwalk 0.4.0 oder älter kennt „abseits“ nicht und hält seine Kante offen (F2).
- Erreichbar ist ein entfernter Rechner, wenn ihn ein Nachbar zuletzt erreicht hat; meldet ihn jeder Nachbar als aus,
  ist er aus, auch wenn sein eigener Eintrag noch lebt (bis 2 min). Ist bei einem Auftrag das andere Ende aus, trägt
  das erreichbare Ende ihn ein und die Karte sagt es gelb statt grün (Richter Runde 2, F1).
- Oberfläche: Ziehen mit Maus, Finger oder Pfeiltasten, Vorschau beim Ziehen, sofortiges Aufleuchten des neuen
  Übergangs, „Rückgängig“, Anker gegen Springen. Nur das dunkle Design (Lippi, 2026-12-20).

## Vertrauen über mehrere Stationen

Wer mit einem Rechner gekoppelt ist, kann über ihn Übergänge zwischen anderen Rechnern umstellen, mit denen er selbst
nicht gekoppelt ist. Das ist die Wahl „Ganzes Netz“. Begrenzt wird es so:

- Nur Übergänge zwischen zwei Rechnern, die miteinander gekoppelt sind; nie Koppeln oder Entkoppeln.
- Jeder Rechner kann es für sich abschalten: Einstellung „Umstellen über andere Karten“ (`anordnung_sperren`); die
  eigene Karte und `seamwalk anordnen` bleiben. Das gilt auch für den Seitenabgleich: Eine Seite, die von einer Karte
  kam, ist markiert (`seite_von_karte`, im Ping `seite_karte=ja`), und ein gesperrter Rechner, der beim Umstellen aus
  war, übernimmt sie nicht (O831, 2026-12-21).
- Der Ursprung reist mit (`von`) und steht im Protokoll; er ist eine Angabe der Zwischenstation, keine Beglaubigung.
  Die Bremse je Ursprung zählt deshalb je Station und Ursprung: Eine Station verbraucht nie den Anteil eines anderen.
- Eine Karte nach der anderen: `ApplyLayout` läuft je Rechner nacheinander, ein zweiter Zug plant auf der Sicht nach
  dem ersten. Zwei Rechner, die zugleich ziehen, können sich weiter überschreiben; es gilt der letzte Zug.
- Ein gekoppelter Nachbar darf ohnehin Maus und Tastatur auf diesen Rechner schicken; die Kopplung bleibt die
  Vertrauensgrenze.

Was ein lügender Nachbar noch kann: bis zu 10 min Falsches über entfernte Rechner zeigen und damit Pläne auf eine
falsche Sicht stützen. Die Aufträge landen trotzdem nur bei gekoppelten Rechnern, die selbst prüfen.

## Verworfen

- Nur die eigenen Nachbarn zeigen (frühere Übersicht): erfüllt „alle Geräte sehen“ nicht.
- Eine zentrale Karte auf dem Platz-Rechner: ein Ausfall nähme allen die Karte, und der Platz-Rechner wäre ein
  Sonderfall im Kern.
- Signierte Netzberichte: sinnvoll, sobald Rechner sich über mehrere Stationen vertrauen sollen, ohne gekoppelt zu
  sein; für die Anzeige reichen die Grenzen oben.
- Aufträge nur an direkt gekoppelte Rechner: dann könnte man auf der Karte eines Rechners nichts zwischen zwei
  entfernten umstellen, was der Kern des Wunsches ist.

## Prüfung

`go test ./internal/netz ./internal/node` (Eigenschaften `TestPropPlanMakesMapTheSetting` über 3000 Zufallsnetze,
`TestPropLayoutFitsConsistentNets`, `TestMergeFromResistsLyingNeighbour`), Ledger-Zeilen `netz-plan`, `netz-sicht`,
`netzauftrag` und `kante-modus` mit Mutationen, `tests/netz-dienste.sh` mit fünf echten Diensten.
