# Netz und Dienst: Entkoppeln ohne `neuladen`, Funde im Netz, Zähler ohne Ende, Bremsen je Nachbar

Stand: 2026-12-21 · Anlass: Audit 2026-12-20, Befunde S22, S29, S30, S31, S33 und S43 (`internal/channel`,
`internal/node`, `cmd/seamwalk`).

## Entscheidung

- **Entkoppeln, wenn `neuladen` nicht ankommt (S22).** `seamwalk entkoppeln` (und die Oberfläche) meldet einen Fehler
  (`staleService`), wenn nicht feststeht, dass ein laufender Dienst die neue Liste übernommen hat: ohne
  `XDG_RUNTIME_DIR` ist nicht zu prüfen, ob einer läuft; ein Steuer-Socket, der `neuladen` nicht beantwortet, zählt
  ebenso. Läuft kein Dienst, ist nichts zu melden. Der Nachbar ist in jedem Fall aus `peers.json` entfernt. Der Dienst
  liest die Vertrauensliste außerdem in jedem Ping-Takt (`PingEvery`, 15 s) selbst neu (`syncStore`) und beendet dabei,
  was ein verschwundener Nachbar noch offen hat, auch Einträge aus `TakeGone` nach einer eigenen Änderung.
- **Funde im Netz prüfen (S29).** Nach drei verpassten Pings pingt `noteMiss` alle Funde unter dem Namen des Nachbarn
  zugleich an (`probeFound`, höchstens 16, über `Client.CallAt` mit dem gespeicherten Fingerabdruck, Frist 3 s nach der Suche). Gespeichert wird
  die erste Adresse, die durch den Handschlag kommt. Falsche mDNS-Einträge vor dem echten halten ihn nicht mehr fern.
- **Zähler „wer hat die Maus“ ohne Ende (S30).** Der Zähler läuft über; „neuer“ heißt höchstens 2^63 voraus
  (Seriennummern-Arithmetik wie RFC 1982, `newerSeq`). Es gibt keinen Grenzwert mehr, an den ein Nachbar ihn treiben
  könnte; nach jedem gemeldeten Wert gewinnt der nächste echte Wechsel wieder bei allen.
- **Bremsen je Nachbar (S31).** `sperren` wird je Nachbar höchstens alle 3 s ausgeführt, weitere bekommen eine Absage.
  Adresse, Port und Platz-Angabe aus eingehenden Pings speichert der Dienst in einem Schreibvorgang und höchstens alle
  10 s je Nachbar; eine übersprungene Änderung kommt mit dem nächsten Ping (ein Dienst pingt alle 15 s). Meldungen
  „Datei von …“ kommen je Nachbar einmal sofort, weitere Dateien binnen 5 s fasst eine Meldung am Ende des Fensters
  zusammen („4 weitere Dateien“). Das Protokoll nennt weiterhin jede Datei mit Pfad.
- **Sitzungs-Tickets aus (S33).** Server und Client setzen `SessionTicketsDisabled`. Bei einer Wiederaufnahme prüfte Go
  `VerifyPeerCertificate` nicht; ein entkoppelter Rechner kam durch den Handschlag, erst die zweite Prüfung hielt ihn
  auf. Jede Verbindung ist ohnehin eine eigene Anfrage, ein voller Handschlag kostet hier wenig.
- **Abgewiesene Handschläge gedrosselt (S43).** Je Absender (IPv4-Adresse, IPv6-/64) höchstens eine Zeile pro Minute,
  die nächste nennt die Zahl der gedrosselten Versuche. Die Drossel merkt sich 256 Absender; alle weiteren zählen
  gemeinsam. Ein Fremder bringt so höchstens 257 Zeilen pro Minute ins Protokoll statt einer je Versuch.

## Wo die Vorgabe zu eng war

- **„Name nur aus der Vertrauensliste“ (Korrekturvorschlag zu S30)** ist nicht umgesetzt: In der Kette b–a–c lernt c
  von a, dass b die Maus hat, obwohl c mit b nicht gekoppelt ist. Ein gekoppelter Nachbar kann sich ohnehin selbst als
  aktiv melden; der Schaden des Befunds war der tote Zähler, nicht der Name.
- **„Sprünge begrenzen“ (S30)** ist verworfen zugunsten der Seriennummern-Arithmetik: Ein frisch gestarteter Rechner
  beginnt bei 0 oder 1 und muss den Zähler des Verbunds in einem Sprung übernehmen, wie groß er auch ist. Mit einer
  Sprunggrenze bliebe er nach langer Laufzeit des Verbunds abgehängt; mit einer Ausnahme für frische Rechner könnte ein
  Nachbar genau diesen an den Rand setzen.
- **„Vor jeder Annahme peers.json nach mtime neu laden“ (S22)** ist nicht umgesetzt; der Takt reicht. Ein entkoppelter
  Rechner kommt höchstens noch bis zum nächsten Takt (15 s) herein, und das nur, wenn `neuladen` nicht ankam. Dann
  sagt der Befehl es jetzt.
- **Ping-Änderungen:** Gedrosselt werden die Änderungen, die `peers.json` schreiben (Adresse, Port, Platz). Fähigkeiten
  (`eingabe`, `belegung`, `ueber_eck`) und „aktiv“ ändern nur den Speicher und bleiben ungedrosselt, damit Kanten und
  „wer hat die Maus“ nicht hinterherhinken.

## Verworfen

- **`VerifyConnection` statt Tickets aus (S33):** hielte auch bei Wiederaufnahme, aber Tickets bringen bei einer
  Verbindung je Anfrage zwischen zwei Rechnern im LAN nichts, und ohne sie gibt es den Sonderfall gar nicht.
- **Funde nacheinander prüfen (S29):** Jeder stumme Fund kostete bis zu 5 s Wartezeit, und `PingAll` wartet auf
  `noteMiss`. Gleichzeitig geprüft endet die Suche mit dem ersten echten Treffer.
- **Erfolg melden, wenn ein Sperren gedrosselt wird (S31):** Wer innerhalb von 3 s entsperrt und erneut sperrt, bliebe
  auf diesem Rechner unbemerkt entsperrt. Die Absage steht im Protokoll des Senders.
