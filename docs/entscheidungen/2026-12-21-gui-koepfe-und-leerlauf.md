# Oberfläche: Cross-Origin-Resource-Policy und Leerlaufgrenze

Stand: 2026-12-21 · Audit 2026-12-20, Befunde S41 und S42

## Was

- Jede Antwort der Oberfläche trägt `Cross-Origin-Resource-Policy: same-origin` und `X-Content-Type-Options: nosniff`,
  auch jede Absage. Die Schutzköpfe setzt der Wächter jetzt vor der Host-Prüfung, damit auch die Absage an einen
  falschen Host sie trägt.
- Den HTTP-Server baut `gui.Server.HTTPServer`: `ReadHeaderTimeout` 10 s wie bisher, dazu `IdleTimeout` 60 s. Eine
  Keep-alive-Verbindung ohne neue Anfrage schließt der Server nach einer Minute.

## Warum

- Seite, Skript und Symbol enthalten nichts Geheimes und kommen ohne Sitzung. Eine fremde Webseite im selben Browser
  konnte sie trotzdem als `<img>` oder `<script>` laden und am Erfolg erkennen, dass auf einem Port seamwalk läuft.
  Mit `same-origin` verweigert der Browser solche Einbindungen; die eigene Seite lädt alles vom selben Ursprung.
- Ohne Leerlaufgrenze blieb eine Verbindung nach einer abgewiesenen Anfrage für immer offen. Ein anderes Konto auf
  der Maschine konnte so beliebig viele Verbindungen und Goroutinen im GUI-Prozess halten. Der Browser baut eine
  geschlossene Verbindung beim nächsten Klick selbst neu auf; der Ereignisstrom ist eine laufende Antwort und
  betrifft die Leerlaufgrenze nicht.

## Verworfen

- `ReadTimeout`/`WriteTimeout` für die ganze Anfrage: Sie brächen das Hochladen großer Dateien und den Ereignisstrom
  (`/api/ereignisse`) ab.
- Eine Höchstzahl offener Verbindungen ohne Zugang: mehr Code für einen Hinweis-Befund; die Leerlaufgrenze nimmt dem
  Halten die Dauer, und die Zahl der Dateideskriptoren begrenzt der Prozess ohnehin.
- CORP nur auf den statischen Dateien: Ein Kopf für alle Antworten an einer Stelle ist einfacher und deckt auch
  Fehlerseiten.

Prüfung: `TestGuardHeadersOnEveryAnswer`, `TestHTTPServerHasTimeouts`, `TestHTTPServerClosesIdleConnections`;
Ledger-Zeile `gui-zugang`.
