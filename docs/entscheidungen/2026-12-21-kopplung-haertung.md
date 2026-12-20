# Kopplung gegen Fremde und Code-Kenner gehärtet

Stand: 2026-12-21 · Anlass: Sicherheitsaudit 2026-12-20, niedrige Befunde S11, S12, S20, S21, S27, S28 und der
Hinweis S39 (Bericht `docs/berichte/2026-12-20-sicherheitsaudit.md`).

## Entscheidung

### Code nicht in der Befehlszeile (S11)

- `seamwalk koppeln ADRESSE --code CODE` gibt es nicht mehr. Die Befehlszeile steht in `/proc/<pid>/cmdline`, die
  jedes Konto auf dem Rechner lesen kann; ein zweites Konto hätte den Code mitlesen und, während der Beitretende noch
  nach der Seite gefragt wird, selbst zuerst koppeln können.
- Wer `--code` angibt, bekommt sofort eine Meldung mit dem Weg, der bleibt: den Code in der Abfrage eingeben oder über
  die Standardeingabe geben (`echo CODE | seamwalk koppeln ADRESSE`). Die Abfrage liest die Standardeingabe auch ohne
  Terminal; `echo` ist in der Shell eingebaut und erscheint nicht in der Prozessliste.
- Verworfen: `--code` mit Warnung behalten. Eine Warnung verhindert das Mitlesen nicht, und der einzige Nutzer im
  Projekt (`tests/zwei-dienste.sh`) kommt mit der Standardeingabe aus.

### Besitznachweis im Hello (S12)

- Jede Seite schickt im versiegelten Hello ihr Zertifikat (`zertifikat`, DER) und eine ECDSA-Signatur (`beleg`) über
  einen Wert, der per HKDF aus dem CPace-Schlüssel dieses Versuchs und ihrer Rolle (beitretend, wartend) entsteht. Die
  Gegenseite prüft: Port 1–65535, Fingerabdruck = SHA-256 über genau dieses Zertifikat, nicht der eigene, Signatur
  gültig. Erst dann sieht `pairCheck` das Hello.
- Damit kann jemand, der den Code kennt, keinen öffentlichen Fingerabdruck eines anderen Nachbarn (den jeder
  TLS-Handschlag zeigt) unter neuem oder altem Namen eintragen lassen, und ein kaputter Fingerabdruck verbraucht den
  Code nicht mehr einseitig. Ein weitergereichter Nachweis passt nicht: Er gilt nur für den CPace-Schlüssel seines
  Versuchs und für seine Richtung.
- Verworfen: den Fingerabdruck erst beim ersten TLS-Kontakt übernehmen. Das hätte einen halb gekoppelten Zustand in
  der Vertrauensliste gebraucht; der Nachweis im bestehenden Hello braucht keine neue Nachricht.

### Verträglichkeit mit 0.3.3

- Ältere Versionen schicken keinen Nachweis und überlesen die neuen Felder. Beide Richtungen enden mit einer
  Ablehnung, die „ältere seamwalk-Version … auf beiden Rechnern aktualisieren“ nennt, keine Seite speichert, und
  niemand hängt: Ein neuer wartender Rechner lehnt den älteren Beitretenden mit `replyRejected` ab (den versteht
  0.3.3); ein neuer Beitretender verweigert dem älteren wartenden Rechner die Bestätigung, der zeigt dann
  „… lehnt ab: …“.
- Wer noch einen Rechner mit 0.3.3 hat, muss ihn vor dem nächsten Koppeln aktualisieren. Bestehende Kopplungen
  bleiben, der Kanal ist unverändert.

### Fremde ohne Code (S27, S28)

- Verbindungen zum Kopplungs-Port laufen bis zu ihrer ersten Nachricht nebeneinander; je Absender (IPv4-Adresse,
  IPv6 je /64) höchstens 8, insgesamt höchstens 64, darüber wird die Verbindung sofort geschlossen. Stumme
  Verbindungen halten so nur ihren eigenen Platz und keinen Beitretenden von einer anderen Adresse auf. Ab der ersten
  Nachricht rät weiter immer nur einer (`turn`), damit niemand den Code gleichzeitig mehrfach raten kann.
- Nur ein echter Rateversuch kostet einen Fehlversuch: eine gültige CPace-Nachricht, nach der das Hello falsch ist
  oder ausbleibt. Eine ungültige erste Nachricht (Müll) erzeugt keinen Schlüssel und verrät nichts über den Code; sie
  zählt nicht mehr. Drei echte Rateversuche sperren weiterhin. Das bleibt bewusst so: Ohne Sperre könnte ein Fremder
  in 120 Sekunden beliebig oft raten. Wer rät, steht mit seiner Adresse in der Liste der Versuche.
- Verbindungen ohne Rateversuch erscheinen höchstens einmal je Absender und höchstens achtmal je Sitzung in der Liste
  der Versuche. Mit höchstens drei Fehlversuchen und sechs Ablehnungen bleibt die Liste in Terminal und Oberfläche
  kurz, statt mit jeder Verbindung zu wachsen.

### Abbrechen (S21)

- Endet der Kontext (Strg+C, „Abbrechen“ in der Oberfläche), schließt `ServeCheck` auch die laufende Verbindung, und
  `serveOne` stimmt unmittelbar vor `Finish(true)` nicht mehr zu. `ServeCheck` kehrt erst zurück, wenn kein Versuch
  mehr läuft. Die Oberfläche wartet auf das Ende des Versuchs (`pairRun.done`, höchstens 3 s) statt in Schritten zu
  pollen.
- Auch der Beitretende stimmt nach einem Abbruch nicht mehr zu; dann speichert keine Seite.

### Ablehnungen (S39)

- Ablehnungen nach bewiesenem Code (Name, Seite, Besitznachweis, Ablehnung durch den Beitretenden) kosten weiter
  keinen Fehlversuch, aber nach sechs sperrt die Sitzung (`MaxRejections`, `Session.Reject`). Der Beitretende probiert
  belegte Seiten selbst durch (höchstens drei Ablehnungen), dazu bleibt Platz für einen zweiten Anlauf.
- Verworfen: die Gründe knapper fassen. Sie nennen den passenden nächsten Schritt (`--seite …`, `--ersetzen`), und
  wer den Code kennt, steht ohnehin vor dem Bildschirm des wartenden Rechners.

### Fremde Ablehnungsgründe (S20)

- Ein Grund, den die Gegenseite schickt, wird schon beim Empfang mit `ui.Clean` gesäubert (`Rejected.Reason`), in
  beiden Richtungen. Bisher gab `joinErr` das Feld ungesäubert ins Terminal.

## Prüfung

- Regressionstests: `internal/pairing/grenzen_test.go`, `internal/pairing/beleg_test.go`,
  `cmd/seamwalk/koppeln_beleg_test.go`; die Fälle für S11, S12, S20, S21, S27, S28 und S39 scheitern auf dem Stand
  von 0.3.3.
- Ledger: neue Zeilen `kopplung-beleg` und `kopplung-fremde`, erweitert `kopplung-sitzung` (Ablehnungen im
  erschöpfenden Modell) und `fremde-texte` (Grund aus dem Netz).
