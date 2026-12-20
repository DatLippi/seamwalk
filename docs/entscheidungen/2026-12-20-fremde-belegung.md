# Fremde Tastaturbelegung nur geprüft und einmal je Besuch

Stand: 2026-12-20 · Anlass: Audit vom 2026-12-20, Befunde S04, S05, S24, S25 (Belegung des Senders im Besuch).

## Ausgangslage

Der Sender schickt zu Beginn eines Besuchs seine XKB-Belegung mit, der Empfänger gibt sie seiner virtuellen Tastatur.
Der Compositor übersetzt sie mit libxkbcommon synchron in seiner Hauptschleife. Daraus folgten vier Fehler:

- Eine Belegung, die nicht übersetzt, beendet die Wayland-Verbindung (wlroots meldet „no memory“). Das Backend endet,
  der Dienst beendet sich, systemd startet ihn neu.
- libxkbcommon folgt `include`-Pfaden, auch absoluten. Eine Belegung mit include auf eine FIFO ohne Schreiber hielt
  Sway an, bis jemand in die FIFO schrieb.
- Belegungen kamen zu jedem Zeitpunkt des Besuchs und beliebig oft an; jede ging an den Compositor.
- Jeder Belegungswechsel ließ im Dienst einen Deskriptor samt Belegungsdatei des Compositors offen.

## Entscheidung

- **Eine Belegung je Besuch, nur direkt nach dem Eintritt.** Der Sender schickt sie ohnehin vor allem anderen. Sobald
  sie durch ist (eingespielt oder verworfen) oder ein anderer Rahmen kam, wirken weitere Belegungsrahmen nicht mehr
  (`visit`, `receiver.kmShut`).
- **Kein Nachladen von Dateien.** `wire.CheckKeymap` weist eine Belegung ab, in der include, augment, override, replace
  oder alternate als eigenes Wort vorkommt, gleich wo (auch in Zeichenketten und Kommentaren) und ohne Rücksicht auf
  Groß- und Kleinschreibung. Das ist strenger als „nur mit Pfad“: Eine Belegung, wie sie ein Compositor ausgibt, ist
  fertig übersetzt und enthält keines dieser Wörter (geprüft an de, us, fr, ru, jp, ara, il, dvorak, neo und an
  us,de mit Optionen). Eine Suche ohne Zerlegung in Tokens kann sich nicht anders verzählen als libxkbcommon
  (Escapes in Zeichenketten, Tastennamen in `<…>`). Zeichennamen wie `includes` bleiben erlaubt.
- **Probeübersetzung vor dem Compositor.** `Backend.UseKeymap` gibt eine fremde Belegung erst weiter, wenn
  `xkbcli compile-keymap` sie übersetzt hat: als eigener Prozess, Include-Pfad ein Ordner, den es nicht gibt, leere
  Umgebung, Frist 2 s, außerhalb der Wayland-Sperre. Fällt sie durch, bleibt die bisherige Belegung, die Verbindung
  besteht weiter, der Besuch tippt mit der eigenen.
- **Ohne xkbcli keine fremde Belegung.** `seamwalk pruefen` warnt, das PKGBUILD nennt libxkbcommon als optionale
  Abhängigkeit (Arch liefert xkbcli dort mit, Debian in libxkbcommon-tools). Auf Arch ist libxkbcommon mit jedem
  Wayland-Compositor da.
- **Nichts doppelt.** Gleicht die fremde Belegung der eigenen, gilt die eigene (keine Übersetzung). Die Belegung, die
  die virtuelle Tastatur schon hat, geht nicht noch einmal hin; die zuletzt geprüfte wird nicht noch einmal geprüft.
- **Eine wl_keyboard je Verbindung.** go-wayland reicht je Lesevorgang nur den ersten Deskriptor weiter. Die zweite
  Tastatur, die `Open` nur für die Anfangsbelegung anlegte, bekam jeden Wechsel mit, und ihr Deskriptor blieb offen.
  Jetzt liest `Open` die Anfangsbelegung über dieselbe Tastatur, die später abfängt.

## Verworfen

- **libxkbcommon im Prozess:** braucht cgo, das Paket baut mit `CGO_ENABLED=0`.
- **Probe über eine zweite Wayland-Verbindung mit eigener virtueller Tastatur:** prüft genau wie der Compositor, legt
  aber für jede Probe ein Eingabegerät an und kostet eine Übersetzung in der Hauptschleife des Compositors.
- **Nur eigener Prüfer ohne xkbcli, sonst durchlassen:** Ein Prüfer, der die ganze XKB-Grammatik kennt, wäre ein
  Nachbau von libxkbcommon; jede Lücke darin kostet wieder die Verbindung. Ohne xkbcli auf die fremde Belegung zu
  verzichten, kostet nur Komfort (der Besuch tippt mit der Belegung des Empfängers).
- **Belegung erst nach Rückfrage beim Compositor über eine Wegwerf-Verbindung wieder aufnehmen** (Backend verbindet
  sich nach einem Protokollfehler neu): größerer Umbau, und der Compositor hätte die kaputte Belegung trotzdem
  übersetzen müssen.

## Grenzen

- Übersetzt xkbcli eine Belegung, der Compositor aber nicht (anderes libxkbcommon im Compositor als im System), endet
  die Verbindung weiter. Auf den üblichen Systemen nutzen beide dieselbe Bibliothek.
- Die Deskriptor-Grenze von go-wayland bleibt: Der Deskriptor einer Sendung des Compositors hängt an ihrem ersten Byte.
  Ist die Belegungsmeldung nicht die erste Nachricht der Sendung oder nicht die einzige mit Deskriptor, bekommt sie -1,
  und der Deskriptor bleibt offen. Mit einer Tastatur je Verbindung kam das im kopflosen Lauf (20 Wechsel) nicht vor.
  Vollständig wäre eine eigene Leseschleife in `wl` mit einer Warteschlange für Deskriptoren.

## Prüfung

`TestKeymapWithFileReferenceIsRejected` (wire), `TestOnlyOneKeymapPerVisitRightAfterEnter` (visit),
`TestForeignKeymap*` (wayland, mit Ersatz-xkbcli), `TestKopflos*` (wayland gegen einen unsichtbaren Sway,
`tests/kopflos.sh fremde_belegung`). Ledger-Zeilen `belegung-reist`, `belegung-einmal`, `belegung-geprueft`.
