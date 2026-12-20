# Grenzen des Kanals nach dem Kopf und je Absender

Stand: 2026-12-20 · Anlass: Audit 2026-12-20, Befunde S02, S06 und S09 (`internal/channel`, `internal/node`).

## Entscheidung

- **Geführt bis zum Ende.** Jede Verbindung bleibt ab dem Handschlag bis zum Ende von `serveConn` im Server geführt
  (`live`). `DropPeer` schließt Ströme und jede Anfrage, deren Nutzdaten noch nicht ganz da sind. Sobald das letzte
  Byte gelesen ist (`settle`, bei Länge 0 sofort), lässt `DropPeer` die Anfrage zu Ende laufen.
- **Erneut prüfen vor der Wirkung.** `handleClip` und `handleFile` fragen unmittelbar vor ihrer Wirkung
  (Zwischenablage setzen, Datei behalten und melden) `stillPaired`. Damit ist die Lücke zwischen „Nutzdaten ganz da“
  und „Wirkung“ geschlossen; Entkoppeln entfernt den Eintrag immer vor `DropPeer`.
- **Fortschrittsfrist.** Nach dem Kopf darf jedes Lesen der Nutzdaten und jedes Stück der Antwort (64 KiB) höchstens
  `BodyIdle` (30 s) auf die Gegenstelle warten. Nutzdaten, die vor dem letzten Byte enden, sind ein Fehler
  (`io.ErrUnexpectedEOF`), keine verkürzte Zwischenablage.
- **Grenze je Fingerabdruck.** Ein gekoppelter Rechner hält höchstens `MaxLivePerPeer` (16) Verbindungen zugleich
  offen, vor dem Kopf, Anfragen und Ströme zusammen. Die nächste bekommt die Absage „zu viele offene Verbindungen von
  diesem Rechner“. Andere gekoppelte Rechner sind davon nicht betroffen.
- **Accept.** EMFILE und ENFILE gelten als vorübergehend: `Serve` wartet (5 ms, verdoppelt bis 1 s) und nimmt weiter an.
- **Plätze vor dem Kopf.** Fremde Absender zählen je IPv4-Adresse und je IPv6-/64. Die Adresse eines gekoppelten
  Rechners (`trust.Peer.Addr`) zählt je voller Adresse unter eigenem Schlüssel und nicht zu `MaxPending`. So sperrt
  ein Fremder mit vielen Adressen, auch aus demselben /64 im LAN, die gekoppelten Rechner nicht aus.

## Wo die Vorgabe zu eng war

- „Bis zum Ende des Handlers geführt, damit DropPeer sie schließt“ wörtlich genommen hätte die Antwort auf
  „abmelden“ verschluckt: Dessen Handler entkoppelt selbst und ruft `DropPeer`, das dann die eigene Verbindung
  schlösse; `seamwalk entkoppeln` meldete „nicht zu erreichen“. Deshalb bleibt die Anfrage bis zum Ende geführt (für
  die Grenze), aber schließbar nur, solange Nutzdaten fehlen. Was danach wirkt, sichert die erneute Prüfung.
- „Frist abhängig von `laenge`“: Eine Gesamtfrist aus Länge und Mindestrate bricht große Dateien über langsame Wege
  (Relais, schwaches WLAN) ab, ohne dass jemand angreift. Gewählt ist eine Fortschrittsfrist je Lesen. Wie viel ein
  gekoppelter Rechner höchstens bindet, begrenzt `MaxLivePerPeer` (für die Zwischenablage etwa 16 × 20 MB).
- „Plätze für gekoppelte Rechner freihalten“: statt eines festen Anteils von `MaxPending` zählen Adressen gekoppelter
  Rechner gar nicht zur Gesamtgrenze. Ein fester Anteil wäre wieder ein gemeinsamer Topf, den ein Fremder im selben
  /64 hätte füllen können.

## Verworfen

- **Gesamtfrist je Anfrage** (siehe oben).
- **Eine Zwischenablage je Nachbar zugleich:** Ein zweites schnelles Kopieren schlüge fehl, und der Sender hielte den
  Nachbarn bis zum nächsten Ping für aus.
- **Vorab-Puffer in voller Länge** für die Zwischenablage: belegte Speicher schon mit dem Kopf, bevor ein Byte kommt.

## Grenzen

- Eine Adresse eines gekoppelten Rechners, die sich geändert hat (DHCP, wechselnde IPv6-Datenschutzadressen), zählt
  wie ein Fremder, bis ein Ping von ihr ankommt (`handlePing` lernt die Adresse). Dieser Ping braucht selbst einen
  Platz vor dem Kopf. Hält ein Fremder an derselben IPv4-Adresse oder im selben IPv6-/64 dauernd 8 stumme
  Verbindungen offen, bleibt der Rechner mit der neuen Adresse ausgesperrt, bis der Fremde aufhört. Vor der Korrektur
  brauchte das 64 Adressen, jetzt reicht eine im selben /64. Rechner mit unveränderter Adresse betrifft das nicht.
- Ein gekoppelter Rechner kann weiter bis zu 16 Verbindungen mit einem Byte je 30 s halten. Gekoppelt heißt volles
  Vertrauen (README, Abschnitt „Security“); die Grenze verhindert, dass daraus ein Ende des Dienstes wird.

## Prüfung

`TestDropPeerClosesRequestWaitingForBody`, `TestBodyCutShortIsAnError`, `TestAnsweredRequestSurvivesDropPeer`,
`TestStalledBodyEndsAfterIdle`, `TestUnreadResponseEndsAfterIdle`, `TestRequestsPerPeerAreLimited`,
`TestServeKeepsAcceptingAfterTooManyFiles`, `TestPairedAddressKeepsPlaceAgainstManyStrangers`,
`TestIPv6StrangersCountPerPrefix` (`internal/channel`), `TestClipboardRequestCutOffByUnpair`,
`TestFileRequestCutOffByUnpair`, `TestEffectsNeedPeerStillPaired` (`internal/node`). Alle außer
`TestAnsweredRequestSurvivesDropPeer` scheitern auf dem Stand vor der Korrektur. Ledger-Zeile `kanal-vertrauen`
(27 von 27 Mutationen gefangen).
