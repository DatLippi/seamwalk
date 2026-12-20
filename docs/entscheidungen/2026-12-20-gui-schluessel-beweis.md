# Oberfläche: Ticket gegen Beleg, Server beweist sich

Stand: 2026-12-20 · Anlass: Audit 2026-12-20, Befund S03 (liegengebliebene `gui.json`).

## Ausgangslage

`seamwalk gui` fand eine laufende Oberfläche über `gui.json` im Laufzeit-Ordner und schickte ihr den Dauer-Schlüssel im
Kopf `X-Seamwalk-Schluessel`, um ein Ticket zu holen. Ob dort noch die eigene Oberfläche lauschte, prüfte nur ein
TCP-Verbindungsversuch. Endete die Oberfläche ohne Aufräumen (SIGHUP beim Schließen des Terminals, SIGKILL, Absturz),
zeigte `gui.json` auf einen freien Port. Ein anderes Konto auf dem Rechner konnte ihn belegen und bekam beim nächsten
`seamwalk gui` den Schlüssel, und `seamwalk gui` öffnete dessen Seite im App-Fenster ohne Adressleiste.

## Entscheidung

- **Der Schlüssel verlässt den Befehl nicht.** `POST /api/ticket` trägt eine frische Nonce (32 Byte, Hex, Kopf
  `X-Seamwalk-Nonce`) und den Beleg `HMAC-SHA256(Schlüssel, "seamwalk-gui-ticket\0" + Nonce)` (Kopf `X-Seamwalk-Beleg`).
  Der Server gibt ein Ticket nur bei gültiger Nonce und passendem Beleg aus. Den Schlüssel selbst nimmt er nicht mehr an.
- **Der Server beweist sich.** Die Antwort trägt neben dem Ticket `beweis` =
  `HMAC-SHA256(Schlüssel, "seamwalk-gui-server\0" + Nonce)`. `seamwalk gui` nutzt das Ticket nur, wenn der Beweis
  stimmt. Die zwei Etiketten sorgen dafür, dass ein fremder Server den Beleg nicht als Beweis zurückspiegeln kann.
- **Fehlt der Beweis, startet eine eigene Oberfläche.** Sie überschreibt `gui.json`. Eine ältere Oberfläche löscht
  `gui.json` beim Beenden nur, solange die Datei noch ihren eigenen Inhalt hat.
- **SIGHUP beendet jeden Befehl geordnet** (neben Strg+C und SIGTERM), damit die `defer`-Aufräumer laufen. Gegen SIGKILL
  und Abstürze hilft das nicht. Dafür ist der Beweis da.

## Abweichung von der Vorgabe des Audits

Vorgeschlagen war ein Zwischenschritt: erst eine Herausforderung mit der Nonce, und erst nach dem Beweis des Servers den
Schlüssel im Kopf schicken. Das Verfahren hier braucht eine Anfrage weniger und schickt den Schlüssel überhaupt nicht.
Damit fällt auch das Zeitfenster zwischen Beweis und Ticketanfrage weg, in dem der Server hätte wechseln können.

## Verworfen

- **PID oder UID des lauschenden Sockets prüfen** (über `/proc/net/tcp` und `/proc/<pid>/fd`): Das hängt an Linux-Details
  und lässt das Zeitfenster zwischen Prüfung und Anfrage offen. Der Beweis über den Schlüssel deckt beides ab und ist
  ohne Plattformcode testbar.
- **Gesehene Nonces auf dem Server merken (gegen Wiederholung):** Einen Beleg sieht nur, wer den Port hält, an den
  `seamwalk gui` sich wendet. Solange die eigene Oberfläche läuft, hält sie ihn selbst. Ein Fremder sieht Belege also nur
  zu einem Schlüssel, dessen Oberfläche schon beendet ist. Jeder Start erzeugt einen neuen Schlüssel.

## Prüfung

`TestTicketNeedsProofAndServerProvesKey` (Server), `TestFetchTicketNeverHandsKeyToForeignServer`,
`TestFetchTicketFromOwnServer`, `TestSIGHUPRemovesGUIJSON`, `TestEndingGUIKeepsNewerGUIJSON` (Befehl). Ledger-Zeilen
`gui-zugang` (16 von 16 Mutationen gefangen) und `gui-schluessel` (5 von 5).

Nicht abgedeckt: Bei einem gleichzeitigen Update kann ein altes `seamwalk gui` keinen Beweis von einer neuen Oberfläche
lesen und umgekehrt. Dann startet eine zweite Oberfläche. Das ist harmlos, denn die alte endet, sobald ihr Fenster zu ist.
