# Grenzen am Desktop: Zwischenablage, Tippen, Meldungen, Rekorder

Stand: 2026-12-21 · Anlass: Sicherheitsprüfung 2026-12-20, niedrige Befunde und Hinweise S13, S14, S17, S18, S26, S35,
S44.

## Entscheidung

### Zwischenablage

- **Nur Text und Bilder.** Übertragen wird nur ein Typ, für den `desktop.Transferable` gilt: ein gültiger MIME-Typ, der
  mit `text/` oder `image/` beginnt, außer `text/uri-list`. Der Absender wählt nur solche Typen (`PreferMime`), der
  Empfänger lehnt alle anderen ab (`handleClip`: „Typ … wird nicht angenommen (nur Text und Bilder)“). Bisher filterte
  nur der Absender; ein Nachbar konnte eine Dateiliste (`x-special/gnome-copied-files`) schicken, die beim Einfügen im
  Dateimanager dort Ordner verschoben hätte. Dieselbe Regel auf beiden Seiten verhindert auch, dass ein Absender einen
  Typ schickt, den der Empfänger ablehnt (der Absender hielte ihn sonst für nicht erreichbar).
- **Lesen mit Größen- und Zeitgrenze.** `Clipboard.Read` bekommt die Grenze `zwischenablage_max_bytes` und liest über
  `readTool`: Beim ersten Byte über der Grenze endet das Werkzeug, Read meldet `ErrTooBig`, und der Dienst zeigt „zu
  groß“ wie bisher. Jede Abfrage hat eine Frist von 10 s; ein Programm, das die Auswahl hält und nicht antwortet,
  hält das Teilen nicht mehr bis zum Neustart an. Unter X11 liest der Beobachter alle 700 ms ebenfalls nur bis zur
  Grenze; eine zu große Kopie zählt einmal als Änderung, damit die Meldung kommt.
- **Geheime Kopie auch im Wettlauf.** Typen und Daten kommen bei `wl-paste` und `xclip` aus getrennten Aufrufen; ein
  Schritt für beides bieten die Werkzeuge nicht. `readChecked` fragt die Typenliste darum vor und nach den Daten ab.
  Ist eine der beiden geheim (`x-kde-passwordManagerHint`) oder unterscheiden sie sich, wird die Kopie verworfen
  (`ErrSecret`, `ErrChanged`). Der Beobachter meldet den neuen Inhalt ohnehin. Es bleibt ein Rest: Wechselt der
  Inhalt während des Lesens zweimal und liegt am Ende wieder eine Kopie mit derselben Typenliste wie am Anfang, fällt
  das nicht auf. Dafür müssten zwei Kopien innerhalb von Millisekunden kommen.

### Tippen

- **Jedes Transkript wird gesäubert, nicht nur das ferne.** `typedText` (vorher `remoteText`) läuft in
  `finishDictation` für jedes Transkript. Auch das eigene Backend kann eine fremde Aufnahme hören (Mikro-Rechner,
  Rückfall), und was whisper dann ausgibt, bestimmt der Nachbar mit.
- **ydotool bekommt nur ASCII.** ydotool 1.0.x schlägt Bytes ab 0x80 vorzeichenbehaftet in seiner Tastentabelle nach;
  Umlaute verschwanden still oder würden zu falschen Tasten. Der Adapter für KDE und GNOME lehnt solchen Text mit
  `ErrNotTypable` ab, und das Diktat legt ihn stattdessen in die Zwischenablage, mit Hinweis und Meldung („… der Text
  liegt in der Zwischenablage, mit Strg+V einfügen“). Das Ergebnis trägt `zwischenablage` (`DictationResult.Clipboard`);
  `seamwalk diktat`, Oberfläche und Tray sagen dann „in die Zwischenablage gelegt“ statt „eingefügt“. wtype und xdotool
  tippen Unicode und bleiben, wie sie sind.

### Meldungen

- **Text wörtlich.** Die Meldedienste lesen den Text einer Meldung als Markup (body-markup: Fett, Links).
  `desktop.NotifyArgs` maskiert darin `<`, `>`, `&`. Der Titel ist nach der Spezifikation reiner Text und bleibt
  unmaskiert, sonst zeigte etwa GNOME „&amp;“; er besteht aus festen Wörtern und Rechnernamen (a–z, 0–9, Bindestrich).
- Der Tray zeigt seine Meldungen jetzt auch über `NotifyArgs` (vorher ohne `--` und ohne Säubern).
- `ui.Clean` entfernt zusätzlich alle unsichtbaren Formatzeichen (Unicode Cf: Nullbreiten, weiches Trennzeichen,
  Byte-Order-Mark, Tag-Zeichen) und macht die Zeilen- und Absatztrenner U+2028/2029 zu Leerzeichen. Die Verbinder
  U+200C und U+200D bleiben: Emoji-Folgen und persische oder indische Schrift brauchen sie.

### Rekorder

- `pw-record`/`parecord` bekommen SIGTERM, wenn seamwalk stirbt (`Pdeathsig`). Unter der systemd-Unit räumte schon
  systemd die Kontrollgruppe ab; von Hand gestartet blieb das Mikrofon nach einem Absturz offen. Pdeathsig hängt am
  Thread, der den Prozess startet; Go beendet Threads nur, wenn eine Goroutine mit `runtime.LockOSThread` endet, und so
  eine startet keinen Rekorder.

## Verworfen

- **Für ydotool Nicht-ASCII einzeln über Tastencodes tippen:** ydotool kennt nur US-Tastencodes; ob eine Taste ein Ä
  ergibt, hängt an der Belegung des Rechners. Das wäre ein eigener Tastatur-Adapter für KDE und GNOME.
- **Nicht-ASCII-Text für ydotool nur ablehnen:** Auf deutschen KDE- und GNOME-Rechnern hätte fast jedes Diktat nur einen
  Fehler gebracht. Über die Zwischenablage kommt der Text an, mit einem Tastendruck mehr.
- **Den Titel einer Meldung auch maskieren:** Dienste, die den Titel als reinen Text zeigen, zeigten dann Entitäten.
- **Alle Cf-Zeichen entfernen:** Ohne U+200D zerfallen Emoji-Folgen, ohne U+200C ändern sich Wörter in persischer
  Schrift.

## Folgen

- Der Absender schickt nur noch Text und Bilder; eine Kopie, die nur andere Typen anbietet (etwa `application/…`),
  bleibt lokal.
- Mit ydotool landet ein Diktat mit Umlauten in der Zwischenablage. Ist die gemeinsame Zwischenablage an, geht es von
  dort wie jede Kopie an die Nachbarn.
- Ein älterer seamwalk, der einen anderen Typ schickt, bekommt eine Ablehnung und hält den Nachbarn bis zum nächsten
  Ping für nicht erreichbar.
- Prüfungen: Ledger-Zeilen `zwischenablage-lesen`, `tippen-ascii`, `rekorder-endet` (neu), `fern-tippen` und
  `fremde-texte` (erweitert).
