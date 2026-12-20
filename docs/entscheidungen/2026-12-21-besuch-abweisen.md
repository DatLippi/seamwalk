# Einen Nachbarn am Empfänger abweisen

Stand: 2026-12-21 · Anlass: Sicherheitsprüfung 2026-12-20, Befund S16. Die Notbremse wirkt auf dem Sender. Am
Empfänger beendeten Rückweg und Entkoppeln einen Besuch, aber nichts hielt den Nachbarn davon ab, sofort wieder
einzutreten.

## Entscheidung

- Neuer Befehl `seamwalk abweisen [NAME] [--minuten N]` (Steuer-Socket `abweisen`, `node.RefuseVisits`,
  `visit.Controller.Refuse`). Er beendet den Besuch von NAME sofort (Verbindung zu, Tasten losgelassen) und lässt
  ihn N Minuten nicht wieder herein; ohne NAME gilt er dem Nachbarn, der diesen Rechner gerade steuert. Standard
  5 Minuten, höchstens 24 Stunden, `--minuten 0` hebt die Abweisung auf.
- `Accept` weist einen abgewiesenen Nachbarn nach dem Eintrittsrahmen ab. Das ist die eigentliche Grenze; sie hängt
  nicht davon ab, was der Nachbar tut.
- Damit der Nachbar nicht bei jeder Berührung der Kante kurz die Maus verliert, sagt der Ping ihm `eingabe=nein`
  (`pingMeta(to)`); er schließt seine Kante hierher. Der Dienst pingt ihn dafür sofort an und noch einmal, wenn die
  Zeit um ist.
- Die Abweisung lebt nur im Dienst. Ein Neustart hebt sie auf; wer einen Nachbarn dauerhaft fernhalten will,
  entkoppelt ihn (so steht es schon in `2026-12-20-platz-aus-ping.md`).
- Der Befehl lässt sich auf eine Taste legen. Die eigene Tastatur des Empfängers geht während eines Besuchs nicht
  über seamwalk, die Taste wirkt also auch, wenn der Besucher gerade tippt.

## Abweichung von der Vorgabe

Die Vorgabe schlug eine kurze Sperrfrist je Nachbar nach dem Ende über den Rückweg vor. Der Rückweg ist aber der
gewöhnliche Weg zurück: Der Besucher schiebt seine Maus über die Eintrittskante, und am Empfänger lässt sich diese
eingespielte Bewegung nicht von der eigenen Maus unterscheiden. Eine automatische Sperre nach jedem Rückweg hätte jedes
schnelle Hin und Her gebremst (auch `tests/kopflos.sh hin_und_her`) und den Missbrauch nur um die Sperrfrist
verschoben. Deshalb ein ausdrücklicher Befehl: Er gilt nur, wenn der Mensch am Empfänger ihn auslöst, und so lange er
es will.

## Verworfen

- **Kantenmodus `gesperrt` auch eingehend:** Der Modus gilt nur ausgehend (`2026-12-20-platz-aus-ping.md`); ihn
  umzudeuten, hätte den Rückweg und die Kette A → B → C verändert.
- **Eintrag in config.json oder peers.json:** Eine dauerhafte Einstellung „eingehend abweisen“ wäre eine zweite Art
  zu entkoppeln. Die Abweisung ist eine Notbremse und hält nur auf Zeit.
- **GUI und Tray:** fürs Erste nicht; der Befehl und eine Tastenbindung decken die Notbremse ab.
