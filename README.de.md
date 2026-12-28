<!-- translated-from: README.md sha256:b61ca4e80edb -->
<img src="internal/gui/web/icon.svg" alt="" width="72" height="72">

# seamwalk

<!-- languages:start -->
[English](README.md) · **Deutsch** · [Español](README.es.md) · [Português (BR)](README.pt-BR.md)
<!-- languages:end -->

<p align="center">
  <a href="docs/media/seamwalk-film.mp4"><img src="docs/media/seamwalk-film.gif" alt="seamwalk: Eine Maus und eine Tastatur steuern ein 13″-Notebook, einen Desktop und einen 17″-Laptop; Tippen, Kopieren und Einfügen und Dateien wandern über die Nähte mit" width="800"></a>
</p>

Maus, Tastatur, Zwischenablage, Dateien und Diktat über mehrere Linux-Rechner – eingerichtet mit einem
6-stelligen Code, so einfach wie „Mouse without Borders“.

> **Stand der Erprobung:** Auf zwei echten Hyprland-Rechnern mit je einem Monitor sind Hinüber und Zurück, Notbremse
> (Pause und dreimal Esc), Tippen, Scrollen, Klicken, Ziehen, Zwischenablage und Dateien bestätigt
> (`docs/reports/2026-12-08-first-real-run.md`, zuletzt mit dem Stand nach Judge-Runde 2). **In zwei
> unsichtbaren Sway-Desktops geprüft (`tests/headless.sh`), noch nicht an echter Hardware:** die mitreisende
> Tastaturbelegung (AltGr, Shift, Z/Y), Tastenwiederholung, Esc nach Klick und Scrollen, mehrfaches Hin und Zurück, der
> Sperrbildschirm auf beiden Seiten, mehrere Monitore samt Ab- und Anstecken, der Weg über Eck (links hinaus, unten hinein). **Nur gegen Nachbildungen geprüft:**
> Unterdrückung der Tastenkürzel während des Besuchs, kürzere Totzeit bei einem WLAN-Aussetzer. **Nur in virtuellen Maschinen und Containern geprüft:**
> die Maus unter KDE Plasma 6.8 und GNOME 51 (`docs/reports/2026-12-28-portal-spike.md`, `tests/headless-portal.sh`). X11 fehlt noch (Details unter „Grenzen“).

```
  ┌───────────┐    ┌───────────────┐    ┌─────────┐
  │ machine-b │ ◀▶ │ ▸ machine-a ◂ │ ◀▶ │ laptop  │
  └───────────┘    └───────────────┘    └─────────┘
```

- **Maus über die Kante, Tastatur geht mit.** seamwalk macht das selbst, ohne Zusatzprogramm: Ein schmaler Streifen am
  Bildschirmrand fängt den Zeiger ab, der Strom läuft über denselben gesicherten Kanal wie alles andere (Wayland:
  Hyprland und Sway; andere wlroots-Desktops sind nicht erprobt). Die Tastaturbelegung reist mit: Der andere Rechner
  tippt genau wie die eigene Tastatur, auch wenn er eine andere Belegung hat (AltGr, Z/Y, Shift+2). Die Notbremse holt die Maus sofort zurück: Pause oder dreimal Esc binnen einer Sekunde (beides einstellbar).
- **Anordnung:** `seamwalk arrange laptop right` – der andere Rechner übernimmt die Gegenseite von selbst. Über Eck geht auch: `seamwalk arrange laptop left --there bottom` (hier links, drüben die untere Kante), wenn beide Version 0.3.0 oder neuer haben. An einer Kante steht ein Rechner: Koppeln und `arrange` lehnen eine belegte Seite ab, und `seamwalk check` nennt zwei Nachbarn an einer Kante aus einer älteren Version.
- **Zwischenablage:** Strg+C hier, Strg+V dort; Text und Bilder (je Kopie ein Format: Text, wenn er angeboten wird, sonst das Bild – eine Tabellenzelle kommt als Text an), bis 20 MB, ohne Echo. Dateilisten (kopierte Dateien) werden weder geschickt noch angenommen.
  Kopierte Dateien aus dem Dateimanager gehen nicht mit – dafür `seamwalk send`.
- **Dateien:** `seamwalk send urlaub.jpg` landet in `~/Downloads/seamwalk/` des Rechners, auf dem die Maus ist – oder
  war sie gerade hier, bei dem, den sie zuletzt besucht hat; mit `--to NAME` sagt man es selbst. Empfangene Dateien
  kann nur man selbst lesen (Ordner 0700, Dateien 0600), und eine Datei bekommt ihren Namen erst, wenn sie ganz da ist.
- **Diktat:** Taste drücken, sprechen, Taste drücken – transkribiert auf dem Rechner mit der GPU (whisper.cpp),
  eingefügt dort, wo die Maus ist. Fällt der Rechner aus, transkribiert der eigene.
- **Kantenmodus:** nahtlos, oder gesperrt und nur mit Freigabe-Taste offen (halten oder umschalten). Die Kante zu
  einem einzelnen Nachbarn kann einen eigenen Modus haben, auch ganz gesperrt: etwa der Laptop unten bleibt nahtlos, der links ist
  nur mit der Taste oder gar nicht zu erreichen. Eine gesperrte Kante gilt nur für den Weg von hier: Ein Nachbar
  kann weiter herüberkommen, und der Weg zurück zu dem Rechner, der diesen gerade steuert, bleibt so lange offen. Einen
  Nachbarn abweisen: `seamwalk refuse` auf dem gesteuerten Rechner beendet den Besuch sofort und lässt den Nachbarn
  eine Weile nicht herein (5 Minuten, sonst `--minutes`); auf eine Taste gelegt, ist das die Notbremse der
  Empfängerseite.
- **Oberfläche:** `seamwalk gui` öffnet ein Fenster mit Karte (das ganze Netz; jeden Rechner auf jedes Feld ziehen, um die Kanten einzustellen), Koppeln mit Code, Dateien senden, Einstellungen und Prüfung; `seamwalk tray` setzt ein Symbol in die Leiste.
- **Anzeige:** `seamwalk status`, Waybar-Modul, Benachrichtigungen.
- **Sperre gemeinsam:** Sperrt man den Platz-Rechner, sperren die anderen mit (`seamwalk lock`, etwa aus hypridle).

Start: `go build -o seamwalk ./cmd/seamwalk && ./seamwalk demo`

Prüflauf: 2026-12-21 – `./check.sh`

## Ausprobieren ohne zweiten Rechner

```
./seamwalk demo
```

Startet zwei seamwalk-Knoten auf diesem Gerät, koppelt sie mit Code und spielt alles einmal durch:
Zwischenablage hin und zurück, Bild, Datei mit Prüfsumme, Diktat über den anderen Rechner, die Maus geht über die
Kante hinüber und zurück, ein Fremder wird abgewiesen. Maus, Tastatur, Mikrofon und Zwischenablage dieses Rechners
bleiben unberührt; jeder Schritt zeigt seine Zeit.

## Einrichten

Voraussetzungen: Linux mit Wayland (Hyprland, Sway, KDE Plasma, GNOME; siehe Grenzen) oder X11, Go ≥ 1.27.5 zum Bauen. Die Maus
gibt seamwalk unter Wayland weiter und empfängt sie: unter Hyprland und Sway mit den wlroots-Protokollen, unter KDE Plasma (ab 6.7) und GNOME (ab 51) über die Portale des Desktops, sobald du es dort erlaubt hast. Je nach Desktop: `wl-clipboard` und `wtype` (wlroots/Hyprland), `ydotool` (KDE/GNOME), `xclip` und
`xdotool` (X11), unter KDE/GNOME dazu ein laufender `ydotoold`; `pipewire` für die Aufnahme, `avahi` zum Finden im Heimnetz, `whisper.cpp` fürs Diktat, `xkbcli` (libxkbcommon), um die Belegung eines besuchenden Rechners zu übernehmen.

Arch: `makepkg -si` im Repo baut und installiert das Paket samt der systemd-User-Unit `seamwalk.service`.

Ohne das Arch-Paket (Debian, Fedora, openSUSE, Arch ohne makepkg): seamwalk mit `go build ./cmd/seamwalk` bauen und nach
`~/.local/bin` kopieren, dann `seamwalk setup --service` – es schreibt die User-Unit `seamwalk.service` nach
`~/.config/systemd/user/`.

Unter Sway und unter Hyprland ohne uwsm startet `graphical-session.target` nicht; dort laufen die Dienste nach dem
Anmelden nur, wenn die Sitzung sie startet, und sie sehen die Sitzungsvariablen (`WAYLAND_DISPLAY`,
`HYPRLAND_INSTANCE_SIGNATURE`) erst nach `import-environment`. Eine Zeile in der Sitzungs-Konfiguration erledigt beides
(`exec` statt `exec-once` bei Sway):

```
exec-once = systemctl --user import-environment WAYLAND_DISPLAY HYPRLAND_INSTANCE_SIGNATURE SWAYSOCK XDG_CURRENT_DESKTOP DISPLAY && systemctl --user start seamwalk
```

`seamwalk setup` und `seamwalk check` sagen Bescheid, wenn das nötig ist.

Auf jedem Rechner:

```
systemctl --user enable --now seamwalk
seamwalk setup        # Firewall-Vorschlag, Tastenbindungen; KDE und GNOME: Erlaubnis für die Maus
```

Unter KDE und GNOME fragt der Desktop selbst mit zwei Dialogen, ob seamwalk Maus und Tastatur teilen darf. seamwalk
lässt ihn erst fragen, wenn du zugestimmt hast: in `seamwalk setup` (nur dieser Schritt: `seamwalk setup --mouse`) oder
mit dem Knopf auf der Übersichtsseite. Beide sagen vorher, was anzuklicken ist. Unter KDE in beiden Dialogen „Allow the
application to do this without asking next time“ ankreuzen (so heißt das Feld im englischen Plasma), im zweiten ist das
Kästchen zuerst leer; unter GNOME in beiden den Schalter einschalten. Lehnst du ab, gehen Zwischenablage, Dateien und
Diktat ohne die Maus, und seamwalk fragt nicht von selbst noch einmal. `seamwalk check`, `seamwalk status` und die Karte
sagen, warum die Maus irgendwo nicht hinüber kann.

Koppeln – auf Rechner A:

```
seamwalk pair
```

A zeigt einen Code in großen Ziffern und seine Adresse. Auf Rechner B:

```
seamwalk pair 192.0.2.10        # oder den Namen, wenn mDNS ihn findet (seamwalk find)
  Where does the other machine (192.0.2.10) stand as seen from here? [left/right/top/bottom] (right)     # Vorschlag: erste freie Seite
  Code from 192.0.2.10: 481207
```

Danach kennen sich beide dauerhaft und beide zeigen die Karte. Gespeichert wird erst, wenn beide Seiten einverstanden sind; lehnt eine ab, behält keine etwas, und der Code gilt
weiter. Abgelehnt wird ein Rechner mit demselben Namen wie man selbst (dann auf einem `name` in der config.json
ändern) und ein neuer Rechner unter einem Namen, der schon gekoppelt ist. Ist es derselbe Rechner, nur neu
installiert, auf der Seite mit dem alten Eintrag `seamwalk pair --replace` nehmen. Der Code gilt zwei Minuten,
nur einmal, und nach drei falschen Eingaben oder sechs Ablehnungen ist er gesperrt. Den Code gibt man in der Abfrage oder über
die Standardeingabe ein (`echo CODE | seamwalk pair ADDRESS`), nie in der Befehlszeile, die jedes Konto auf dem
Rechner mitlesen kann. Ändert sich die Adresse eines Nachbarn (neue IP vom
Router, anderer Port), lernt der Dienst sie aus dessen nächstem Ping. Haben beide
Rechner neue Adressen bekommen, sucht der Dienst nach drei verpassten Pings den Nachbarn unter seinem Namen im Netz
(mDNS bzw. Tailscale) neu und übernimmt nur eine Adresse, die mit dem gespeicherten Fingerabdruck antwortet. Steht schon ein Rechner auf der gewählten Seite, lehnt die Seite, die schon einen Nachbarn dort
hat, die Kopplung ab und nennt das passende `--side` (an einer Kante steht nur ein Rechner); der Code gilt
dann weiter.

`seamwalk check` sieht alles durch: Wayland-Protokolle für die Maus, Desktop-Werkzeuge, Diktat, Dienst, jeden Nachbarn mit Antwortzeit.

## Umstieg von 0.6

Version 0.7.0 spricht überall Englisch: Befehle, Meldungen, Oberfläche, Einstellungen und das Protokoll zwischen den Rechnern.

- **Einstellungen:** Der erste seamwalk-Befehl nach dem Update schreibt `config.json` und `peers.json` von 0.6 einmal ins neue Format um, behält jedes Original daneben als `*.v0.6` (eine verlinkte Datei wird an ihrem Ziel umgeschrieben und bleibt ein Link) und benennt `karte.json` in `map.json` um; es sagt das in zwei Zeilen. Kopplungen bleiben gültig. Der Dienst löscht beim ersten Start die alten Cache-Ordner für Aufnahmen und hochgeladene Dateien.
- **Dienst einmal neu starten:** `systemctl --user restart seamwalk seamwalk-tray`. Solange noch ein Dienst von 0.6 läuft, lehnen die Befehle das Umschreiben ab und sagen das, weil dieser Dienst sonst wieder das alte Format schreiben würde.
- **Alle Rechner aktualisieren:** Rechner mit 0.6 und 0.7 arbeiten nicht zusammen – weder Maus, Zwischenablage, Dateien noch Koppeln. Ein Rechner mit 0.7 nennt einen Nachbarn mit 0.6 oder älter „runs seamwalk 0.6 or older – update it“ (in `neighbors`, `check` und der Oberfläche), und ein Rechner mit 0.6 bekommt ebenfalls den Hinweis, zu aktualisieren; nur wenn ein Rechner mit 0.6 einem wartenden mit 0.7 beitritt, nennt er einen falschen Port oder Version 0.5, und die wahre Ursache ist die Version.
- **Units:** `seamwalk setup --service` noch einmal aufrufen, damit die installierten Units `seamwalk daemon` aufrufen (das Arch-Paket bringt die neuen Units mit); `seamwalk check` nennt eine Unit, die noch den alten Namen aufruft.
- **Alte Befehlsnamen** (`koppeln`, `dienst`, `kante wechseln`, `--seite` …) gehen in 0.7.x weiter, mit einem Hinweis auf stderr, und fallen in 0.8.0 weg. Tastenbindungen, `lock_cmd` von hypridle und Skripte auf die neuen Namen umstellen (siehe „Befehle“).
- **Skripte, die `status --json` lesen:** Alle Schlüssel und Werte sind jetzt englisch (`machine`, `active`, `mic`, `edge`, `neighbors`, `mesh` …; Werte wie `seamless`, `locked`, `left`). Die Felder, die ein Skript liest, mit `seamwalk status --json` abgleichen.
- **Waybar:** Das Modul ruft jetzt `seamwalk status --follow --waybar` auf, seine Klicks `seamwalk edge switch` und `seamwalk dictation toggle`, und die CSS-Klassen (und die Schlüssel von `format-icons`) heißen anders: `hier` → `here`, `dort` → `there`, `gesperrt` → `locked`, `diktat` → `dictation`, `aus` → `off`, `fehler` → `error`. `contrib/waybar/config.jsonc` und `style.css` neu übernehmen.

## Oberfläche

```
seamwalk gui        # Fenster öffnen (Chrome, Chromium, Brave …; sonst der Standardbrowser)
seamwalk tray       # Symbol im Systemabschnitt der Leiste; Klick öffnet das Fenster
```

- **Übersicht** („Overview“): Karte des ganzen Netzes: Jeder Rechner, den ein gekoppelter Nachbar kennt, erscheint, auch die, mit denen dieser Rechner nicht gekoppelt ist (die Rechner geben ihre Kanten im Ping weiter). Jeder Rechner lässt sich auf jedes Feld ziehen oder mit den Pfeiltasten schieben. Rechner, die sich auf der Karte berühren, bekommen an dieser Seite eine offene Kante; gekoppelte, die sich nicht berühren, stehen abseits („Away“: gekoppelt, Kante zu); zwischen nicht gekoppelten gibt es nie eine Kante (ein Ketten-Knopf in der Fuge sagt, wie man sie koppelt). Eine Änderung zwischen zwei anderen Rechnern geht als Auftrag über gekoppelte Rechner (höchstens sechs Stationen) an einen von beiden; ein Rechner mit ausgeschaltetem „Arranging from other maps“ lehnt ab. Beim Loslassen leuchtet die neue Kante sofort auf, „Undo“ nimmt den Zug zurück. Ein Zug ändert nur die Kanten der Rechner, die er bewegt hat; was schon vorher nicht zur Karte passte, bleibt, bis „Apply as shown“ die ganze Karte übernimmt. Abseits hält auch einen Nachbarn mit älterem seamwalk draußen, der es nicht kennt; `neighbors`, `check` und `status` zeigen ihn als „away“. Der Knopf „•••“ auf der Karte jedes anderen Rechners (oder ein Klick auf die Karte, Enter auf der Tastatur) öffnet seine Aktionen; bei einem Nachbarn: den Kantenmodus dieser Kante (wie alle Kanten, nahtlos, nur mit Taste, gesperrt), verschieben, über Eck, entkoppeln; eine gesperrte Kante zeigt ein Schloss an der Fuge, und die Fuge zu einem Nachbarn, der offline ist, wird blass. Unter der Karte: Hinweise, je Nachbar, der offline ist, eine Zeile mit dem Grund, wenn die Karten zu schmal dafür sind, eine Ausklappe „What do these mean?“ mit der Legende und den Wörtern „Key only“, „Seat machine“ und „visit“, Notbremse und Zähler der Zwischenablage. Daneben: Kantenmodus samt Freigabe, Diktat und Sperre; unten der Verlauf („Mouse is on …“). Entscheidung `docs/decisions/2026-12-20-network-map.md`.
- **Koppeln:** „Show code“ (große Ziffern, Adresse, Rest der Gültigkeit, Fehlversuche) oder „Join“ mit Adresse und
  Code; die im Netz gefundenen Rechner stehen oben in „Join“, ein Klick trägt die Adresse ein.
- **Dateien:** Dateien hineinziehen oder auswählen, Ziel wählen („Automatic“: wo die Maus zuletzt war); darunter die empfangenen Dateien mit „Open folder“.
- **Einstellungen:** alle Felder der config.json mit Erklärung, außer dem Kantenmodus, den die Übersicht sofort umschaltet; Werte, die eine Funktion still abschalten würden (Kopiergrenze unter 1 MB, unsinnige Sprache), weist Speichern ab; ein Neustart des Dienstes (Knopf im Banner) übernimmt sie. „Arranging from other maps“ (Standard: an) legt fest, ob andere Rechner die Kanten dieses Rechners über ihre Karte umstellen dürfen.
- **Prüfung:** dieselben Zeilen wie `seamwalk check`; eine Abhilfe steht in einer eigenen Zeile unter ihrem Befund, die Grenzen sind am Ende eingeklappt.

Der Server lauscht nur auf `127.0.0.1` (zufälliger Port) und liegt im Binary, es gibt nichts zu installieren. Für jedes
Fenster holt `seamwalk gui` mit dem Zugangsschlüssel ein Einmal-Ticket (zwei Minuten gültig) und gibt dem Browser nur eine
Startseite im eigenen Laufzeitordner, die nur du lesen kannst, so stehen weder Schlüssel noch Ticket in der Befehlszeile des
Browsers. Die Seite tauscht das Ticket gegen einen Sitzungsschlüssel, den sie in ihrem Tab behält und bei jeder Anfrage als
Kopf mitschickt (kein Cookie, ein anderer Server auf 127.0.0.1 sieht ihn also nie). Dazu kommen der richtige
Host-Kopf und bei Änderungen der Kopf `X-Seamwalk`; fremde Webseiten im selben Browser kommen so nicht heran. Ein zweiter
Aufruf von `seamwalk gui` öffnet nur ein weiteres Fenster am laufenden Server, und erst nachdem dieser bewiesen hat, dass er
den Zugangsschlüssel kennt (der Schlüssel selbst verlässt den Befehl nie); fehlt der Beweis, etwa weil ein abgestürzter
Lauf seine Adresse hinterlassen hat, startet ein neuer Server. Der Server endet von selbst, wenn das Fenster zu
ist (`--stay` hält ihn, `--no-window` nennt nur die Adresse). `seamwalk setup --service` schreibt neben der
Dienst-Unit auch `seamwalk-tray.service`, den Starter `~/.local/share/applications/seamwalk.desktop` und das Symbol
(`~/.local/share/icons/hicolor/scalable/apps/seamwalk.svg`); das Paket bringt beides unter `/usr/share` mit. Das Symbol im
Systemabschnitt braucht eine Leiste mit Systemabschnitt (Omarchy: Widget `omarchy.tray`, Waybar: Modul `tray`).

## Befehle

`seamwalk BEFEHL --help` sagt, was ein Befehl tut, und nennt seine Optionen.

| Befehl | Wirkung |
|---|---|
| `pair [ADDRESS] [--side S] [--replace]` | ohne Adresse: Code zeigen und warten · mit Adresse: dort koppeln · `--replace`: gleichnamigen alten Eintrag ersetzen |
| `neighbors` | gekoppelte Rechner, erreichbar, Antwortzeit |
| `arrange [NAME SIDE] [--there SIDE]` | Karte zeigen · Seite ändern; `--there` setzt die Kante drüben für einen Übergang über Eck (braucht den Dienst auf beiden Seiten) (die Gegenseite stellt sich drüben selbst ein; eine belegte Seite wird abgelehnt; war der andere aus, übernimmt er die neuere Einstellung beim nächsten Ping von selbst) |
| `unpair NAME` | Rechner vergessen; der Nachbar bekommt Bescheid und vergisst uns ebenfalls. Erreicht der Befehl den laufenden Dienst nicht, meldet er einen Fehler, und der Dienst zieht binnen 15 s nach |
| `find` | seamwalk-Rechner im Netz suchen |
| `status [--follow] [--json\|--waybar]` | wer hat die Maus, Kante, Mikro, Diktat · `--follow --json` gibt je Änderung eine JSON-Zeile |
| `send FILE… [--to NAME]` | Dateien dorthin, wo die Maus ist bzw. zuletzt war |
| `dictation toggle` | Aufnahme an · aus, transkribieren, einfügen |
| `edge seamless\|hold\|toggle` | Kantenmodus (bleibt gespeichert) |
| `edge press\|release\|switch` | Freigabe-Taste |
| `edge seamless\|hold\|toggle\|locked\|default --neighbor NAME` | eigener Modus nur für den Weg von hier zu NAME (`default`: wieder wie alle Kanten); steht in `peers.json` |
| `lock` | die gekoppelten Rechner mitsperren (für hypridle `lock_cmd`) |
| `refuse [NAME] [--minutes N]` | Besuch von NAME beenden (ohne NAME: von dem Nachbarn, der diesen Rechner gerade steuert) und ihn N Minuten nicht hereinlassen (Standard 5, `0` hebt es auf); der Nachbar schließt seine Kante hierher; gilt bis zum Neustart des Dienstes |
| `gui [--no-window] [--stay]` | grafische Oberfläche (Fenster); `--no-window` nennt nur die Adresse |
| `tray` | Symbol im Systemabschnitt: Maus-Stand, Menü (Diktat, Nachbarn sperren, Dienst starten, Symbol beenden), Klick öffnet die Oberfläche |
| `setup [--service]` | Firewall-Vorschlag, systemd-Units (Dienst und Symbol), Tastenbindungen |
| `check` | Gesamtprüfung mit den Grenzen |
| `demo [--keep]` | zwei Knoten auf diesem Gerät, alles einmal durch |
| `daemon` | Dienst im Vordergrund (sonst per systemd) |

## Einstellungen

`~/.config/seamwalk/config.json` (wird beim ersten Aufruf angelegt):

| Feld | Standard | Bedeutung |
|---|---|---|
| `name` | Hostname | Name dieses Rechners (a–z, 0–9, Bindestrich); eine Datei ohne `name` bekommt den Hostnamen |
| `port`, `pair_port` | 4243, 4244 | eigener Kanal (tcp, auch für die Maus), Kopplung (tcp) |
| `brake_key` | 119 (Pause) | evdev-Code der Taste, die beim Weitergeben die Maus sofort zurückholt; die Taste selbst wird nicht weitergereicht. Den Code einer Taste zeigt `sudo evtest` oder `wev`; `0` schaltet sie ab |
| `brake_esc` | `true` | dreimal Esc binnen einer Sekunde holt die Maus ebenfalls zurück (für Tastaturen ohne Pause); wer Esc oft mehrfach drückt, setzt `false`. Sind beide Notbremsen aus, warnt `seamwalk check` |
| `network` | `lan` | `lan` (mDNS) oder `tailscale` (Rechner aus dem Tailnet, lauscht nur dort) |
| `announce` | `true` | per mDNS sichtbar sein |
| `seat` | `false` | hier sitzt man: die Maus beginnt hier, und Nachbarn mit `dictation.mic` = `seat` nehmen hier auf, solange man sie von hier steuert (die Nachbarn erfahren eine Änderung beim nächsten Ping) |
| `edge` | `seamless` | `seamless`, `hold`, `toggle` |
| `arrange_locked` | `false` | `true`: Karten anderer Rechner können diesen Rechner nicht umstellen (Aufträge und Anordnen von einer Karte werden abgewiesen, auch wenn sie später über den Seitenabgleich kommen, weil dieser Rechner aus war); die eigene Karte und `seamwalk arrange` gehen weiter. In der Oberfläche: Einstellungen, „Arranging from other maps“ |
| `clipboard`, `clipboard_max_bytes` | `true`, 20 MB | gemeinsame Zwischenablage an/aus, Grenze |
| `dictation.server` | leer | Rechner, der transkribiert; leer = dieser |
| `dictation.backend`, `dictation.model`, `dictation.language` | `whisper`, –, `auto` | `whisper` (whisper.cpp, Modell `ggml-*.bin`), `superwhisper`, `fake`; Sprache `auto` oder ein Kürzel wie `de` |
| `dictation.mic` | `target` | `target` (wo die Maus ist), `seat` (der Platz-Rechner, wenn er diesen Rechner gerade steuert, sonst hier) oder ein Rechnername |
| `dictation.lend_mic` | `seat` | wer mit dem Mikrofon dieses Rechners aufnehmen darf: `seat` (nur wenn er der Platz-Rechner ist), `all` (jeder gekoppelte Nachbar), `off` (niemand); jede Aufnahme für einen Nachbarn zeigt eine Meldung |
| `shared_lock` | `true` | sperrt ein Nachbar mit `seamwalk lock`, sperrt dieser Rechner mit (`loginctl lock-session`) |
| `desktop` | erkannt | `hyprland`, `wlroots`, `kde`, `gnome`, `x11`, `fake` (Testbetrieb; die Oberfläche bietet ihn nur an, wenn er schon eingestellt ist) |
| `downloads` | `~/Downloads/seamwalk` | Zielordner für empfangene Dateien; seamwalk legt ihn mit 0700 an, ein eingestellter Ordner behält seine Rechte |

## Tasten

seamwalk bindet keine Tasten selbst; `seamwalk setup` zeigt die Zeilen. Für Hyprland:

```
bind  = SUPER, F12, exec, seamwalk dictation toggle
bind  = , Scroll_Lock, exec, seamwalk edge switch     # Freigabe umschalten
# oder statt dessen halten:
# bind  = , Scroll_Lock, exec, seamwalk edge press
# bindr = , Scroll_Lock, exec, seamwalk edge release
```

Die Kantentaste wirkt nur auf dem Rechner, auf dem sie gebunden ist: Auf dem Platz-Rechner (dort sitzt man) schaltet sie dessen Kante;
während die Maus drüben ist, läuft sie auf dem anderen Rechner und schaltet dessen Sperre, wenn sie dort ebenfalls gebunden ist. Dort bleibt die Kante im Modus `toggle`
offen, bis man wieder auf dem Platz-Rechner ist.

Sperre gemeinsam mit hypridle (`~/.config/hypr/hypridle.conf`):

```
general {
    lock_cmd = seamwalk lock; pidof hyprlock || hyprlock
}
```

Die Diktat-Taste gehört auf jeden Rechner: seamwalk bringt den Tastendruck dorthin, wo die Maus ist, und dort
startet das Diktat.

## Waybar

`contrib/waybar/config.jsonc` und `style.css` (im Paket unter `/usr/share/seamwalk/waybar/`): zeigt, wer die Maus
hat, ◆ hier, ◇ dort, ▣ gesperrt, ● Diktat läuft; rot `error`, wenn die config.json kaputt ist (Grund im Tooltip).
Klick schaltet die Kante, Rechtsklick das Diktat.

## Sicherheit

- Kopplung mit CPace (PAKE, draft-irtf-cfrg-cpace-21 über ristretto255, eigene Umsetzung in `internal/cpace`, gegen die Testvektoren des Entwurfs geprüft; Rechner mit 0.6.0 oder älter müssen erst aktualisiert werden, der andere Rechner nennt sie): Wer den Code nicht kennt, bekommt einen anderen Schlüssel; ein Mithörer kann den Code
  nicht nachträglich raten. Der beitretende Rechner beweist den Schlüssel zuerst, erst dann antwortet der wartende.
  Beide weisen außerdem nach, dass sie den Schlüssel zu dem Fingerabdruck besitzen, den sie schicken; wer den Code
  kennt, kann so keinen fremden Fingerabdruck eintragen lassen. Ein Rechner mit 0.3.3 oder älter wird mit dem Hinweis
  abgelehnt, beide zu aktualisieren. Verbindungen, die keinen Code raten (stumm, Müll), kosten keinen Versuch und halten
  niemanden auf.
- Danach nur TLS 1.3 mit gegenseitiger Prüfung der Zertifikats-Fingerabdrücke. Ein ungekoppelter Rechner scheitert im
  Handschlag und bekommt kein Byte Anwendungsdaten; `seamwalk unpair` sperrt sofort: wartende Verbindungen, noch
  laufende Übertragungen, ein laufender Besuch und eine Aufnahme für diesen Rechner enden gleich, und eine schon
  vollständige Zwischenablage oder Datei wird nicht mehr übernommen.
- Jeder gekoppelte Rechner hält höchstens 16 Verbindungen zugleich offen, und eine Übertragung, die 30 s nicht
  vorankommt, endet. Ein Fremder mit vielen Adressen (IPv6 je /64 gezählt) sperrt gekoppelte Rechner an
  ihrer bekannten Adresse nicht aus; ein gekoppelter Rechner, dessen Adresse sich gerade geändert hat, zählt wie ein
  Fremder, bis sein erster Ping durchkommt, und ein Fremder im selben IPv6-/64 kann ihn so lange fernhalten, wie er
  weitermacht.
- Fluten kann ein gekoppelter Rechner auch nicht: Er löst höchstens alle 3 s ein Sperren aus, geänderte Angaben in
  seinen Pings werden höchstens alle 10 s gespeichert, viele Dateien kurz hintereinander bringen eine Meldung und eine
  Zusammenfassung, und abgewiesene Handschläge stehen je Absender höchstens einmal pro Minute im Protokoll. Den Zähler
  „wer hat die Maus“ kann er nicht an ein Ende treiben. Sitzungs-Tickets sind aus, jede Verbindung prüft den
  Fingerabdruck neu.
- Dateinamen verlieren jeden Pfad; nichts landet außerhalb des Zielordners. Unvollständige Dateien werden gelöscht.
- Ein Rechner, der Dateien empfängt, hält Platz für alle laufenden Übertragungen frei, so bleibt 1 GiB frei, auch wenn mehrere Dateien gleichzeitig ankommen; ein Nachbar schickt höchstens vier Dateien zugleich.
- Ein Rechner darf nur sich selbst als „aktiv“ melden.
- Mit dem Mikrofon aufnehmen dürfen Nachbarn standardmäßig nur am Platz-Rechner (`dictation.lend_mic`); Aufnahmen
  liegen in `~/.cache/seamwalk/recordings` (nur für dich lesbar) und werden nach dem Transkribieren gelöscht.
- Auf dem Rechner mit Diktat-Backend darf jeder gekoppelte Nachbar transkribieren lassen; es läuft eine Transkription zur Zeit, zwei weitere warten (eine je Nachbar), jede weitere wird mit einer Meldung abgelehnt. Legt der Nachbar auf, endet seine Transkription. Lehnt der Transkriptions-Rechner ab, sagt der lokale Rückfall das.
- Ein Nachbar, der sich Platz-Rechner nennt, gewinnt damit nichts: Er öffnet keine gesperrte Kante und bekommt kein
  Mikrofon; `seamwalk check` warnt, wenn sich mehr als ein Rechner Platz-Rechner nennt.
- Gekoppelt heißt volles Vertrauen: Ein gekoppelter Nachbar darf bei dir tippen und klicken (er öffnet dazu einen Strom
  an der Kante, an der er steht). Kopple nur Rechner, denen du so weit traust.
- Die Maus geht nur zu Nachbarn, die auf den letzten Ping geantwortet haben und die Maus empfangen können; zu einem
  ausgeschalteten Rechner bleibt die Kante zu. Ein Besuch endet nach 2 s ohne Lebenszeichen, hängt die Leitung bei
  voller Warteschlange, endet er sofort; gehaltene Tasten werden dann losgelassen.
- Zwischenablage: Kopien, die ihr Programm als geheim markiert (`x-kde-passwordManagerHint`: KeePassXC, KDE), bleiben
  lokal, auch wenn die Markierung erscheint, während seamwalk die Kopie liest. Programme ohne diese Markierung (`pass -c`, `wl-copy`, die meisten Kommandozeilen-Werkzeuge) sind für seamwalk
  gewöhnlicher Text: Ein so kopiertes Passwort geht an alle Rechner und steht dort in deren Zwischenablage-Verlauf.
  Wer das nicht will, setzt `clipboard` auf `false`.

## Grenzen

- Die Maus weitergeben und empfangen geht nur unter Wayland. X11 braucht ein eigenes Backend, das noch fehlt; solche
  Rechner nehmen an Zwischenablage, Dateien und Diktat teil, aber nicht an der Maus.
- Die Maus unter KDE und GNOME ist neu und bisher nur in virtuellen Maschinen geprüft (Plasma 6.8, GNOME 51). Ältere
  Versionen (ab Plasma 6.1 und GNOME 46) können gehen, fragen aber bei jeder Anmeldung. Ein Besucher tippt mit der
  Tastaturbelegung des KDE- oder GNOME-Rechners, ein Fenster lässt sich nicht über die Kante ziehen, und ein gesperrter
  Rechner nimmt keinen Besuch an. KDE zeigt bei jedem Verlassen die Meldung „Input Capture Started“; ihr
  Einstellungsknopf schaltet sie ab. GNOME zeigt sein orangefarbenes Freigabezeichen, solange seamwalk die Maus teilen
  darf; ein Klick darauf kann das abschalten.
- Mehrere Monitore: Jede Kante liegt am äußersten Monitor ihrer Seite (Lage über xdg-output), eintritt am Rand dieses
  Monitors. Wird ein Monitor ab- oder angesteckt, ziehen die Streifen mit. Geprüft in unsichtbaren Sway-Desktops mit
  versetzten Monitoren und Skalierung, noch nicht an einem echten Mehrmonitor-Aufbau. Bietet der Compositor xdg-output
  nicht an, warnt `seamwalk check`.
- An einer Kante mit Nachbar beobachtet seamwalk ein unsichtbares Band von 8 Pixeln: Dort kommt man an Bildlaufleisten, heiße Ecken und die äußersten Pixel einer Leiste nicht mehr heran; wer dort etwas braucht, sperrt die Kante (`edge hold` oder `toggle`), sperrt nur die Kante zu diesem Nachbarn (`edge locked --neighbor NAME`) oder lässt die Seite ohne Nachbar.
- Sperrbildschirm: Sperrt der sendende Rechner während eines Besuchs, endet der Besuch, und die Maus ist wieder daheim.
  Sperrt der empfangende, tippt die Tastatur in sein Passwortfeld; der Rückweg über die Kante ist nach dem Entsperren
  wieder da, die Notbremse geht jederzeit.
- Tastaturbelegung: Der sendende Rechner schickt seine Belegung zu Beginn des Besuchs mit; der Empfänger nutzt sie für
  diesen Besuch und kehrt danach zur eigenen zurück. Der Empfänger übernimmt je Besuch eine Belegung, nur gleich zu Beginn und erst, wenn
  `xkbcli` (libxkbcommon) sie probeweise übersetzt hat; eine Belegung, die nicht übersetzt oder Dateien nachlädt
  (`include`), lehnt er ab, und der Besuch tippt mit seiner eigenen. Ohne `xkbcli` bleibt es immer bei der eigenen
  Belegung; `seamwalk check` sagt das.
- Die Tastenwiederholung macht der empfangende Rechner, in seinem eigenen Tempo. Stockt das Netz länger als die
  Verzögerung bis zur Wiederholung (meist 0,6 s), während eine Taste gehalten wird, wiederholt sich das Zeichen drüben,
  bis das Loslassen ankommt.
- Höchstens vier Nachbarn je Rechner, einer je Kante; für einen fünften erst einen entkoppeln.
- Ziehen über die Kante gibt es unter Wayland nicht – Dateien mit `seamwalk send`.
- KDE und GNOME: Das Diktat tippt dort über `ydotool type`, das Zeichen als US-Tastencodes schickt – auf einer deutschen
  Belegung können y/z vertauscht sein. Zeichen außerhalb von ASCII (Akzente, Umlaute) kann `ydotool` nicht tippen: Ein solcher
  Text wird nicht getippt, sondern in die Zwischenablage gelegt, und eine Meldung sagt, ihn mit Strg+V einzufügen. Unter Hyprland, Sway und X11 tippt `wtype` bzw. `xdotool`.
- GNOME: Die gemeinsame Zwischenablage braucht das Wayland-Protokoll data-control, das GNOME nicht anbietet;
  `seamwalk check` probiert es aus und meldet es. KDE und GNOME sind nicht auf echter Hardware erprobt.
- Oberfläche: Die Seite ist in kopflosem Chrome und Chromium mit Klickfolgen (Koppeln, Ziehen über den Ziehweg des Browsers, Dateien bis 1,5 GiB, Einstellungen, Diktat) gegen zwei echte Dienste geprüft; `seamwalk gui` öffnet ein App-Fenster. Firefox ist nicht geprüft. Das Symbol im Systemabschnitt meldet sich an der Omarchy-Leiste an und wird von ihr abgefragt; Bild und Menü-Klick an einer echten Leiste sind noch nicht gesehen. GNOME zeigt solche Symbole nur mit Erweiterung. Ohne Chromium-Browser öffnet der Standardbrowser die Seite als gewöhnlichen Tab.
- Ein Paket fürs AUR fehlt: `PKGBUILD` baut aus dem ausgecheckten Repo.
- Getestet ist alles mit Nachbildungen (Fake-Desktop, Fake-Eingabe, Fake-Diktat) und zwei echten Diensten auf einem
  Rechner; der Wayland-Zugriff hat einen Live-Test (`SEAMWALK_LIVE=1 go test ./internal/input/wayland/`, bewegt den
  echten Zeiger). Ein Lauf des fertigen Dienstes auf zwei echten Hyprland-Rechnern ist von Hand bestätigt
  (`docs/reports/2026-12-08-first-real-run.md`); `tests/headless.sh` lässt den echten Eingabecode zwischen zwei unsichtbaren Sway-Desktops laufen
  (Belegungen, Wiederholung, Sperrbildschirm, Monitore). Unbestätigt sind Tastenkürzel (SUPER+…) während des Besuchs
  (der Inhibitor ist eingebaut, ob Hyprland ihn für den Streifen beachtet, steht aus), mehrere Monitore, AltGr bei
  anderer Belegung, Neustart des Empfängers mitten im Besuch und der Sperrbildschirm. Die Firewall muss den Kanalport
  (4243/tcp) und den Kopplungsport (4244/tcp) zulassen.
- Rechner mit 0.6 und 0.7 arbeiten nicht zusammen; alle Rechner aktualisieren (siehe „Umstieg von 0.6“).

## Entwickeln

```
./check.sh          # gofmt, vet, Tests mit Race-Detector, Englisch-Prüfung, Build, Vorführung, zwei echte Dienste, kopflos, PKGBUILD
tests/headless.sh   # nur der Wayland-Lauf: zwei unsichtbare Sways (braucht sway und xkbcli), etwa 1,5 Minuten
tests/headless-portal.sh   # nur KDE und GNOME über ihre Portale, in Containern (braucht podman; baut einmal ein Image von 3 GB), etwa 1 Minute
```

Ohne `sway` und `xkbcli` sagt `./check.sh`, dass es den Wayland-Lauf überspringt. Ohne podman oder
vor dem Bau des Images überspringt es den Lauf mit KDE und GNOME. Der CI-Rechner hat nichts davon, die CI prüft also
weder das Wayland-Backend noch KDE und GNOME; vor einem Release `tests/headless.sh` und
`NEWEST=1 tests/headless-portal.sh` (KDE und GNOME von heute) lokal laufen lassen.
Versionsnummern schreibt release-please in `cmd/seamwalk/main.go` und `PKGBUILD` (Marke `x-release-please-version`,
Einstellungen in `release-please-config.json`).

Eigenschaften, die nie brechen dürfen, stehen in `verify/ledger.tsv` (Kopplung, Kanal, Kante, Besuch, Rahmenformat,
Zwischenablage, Dateiablage, Zugangsschutz der Oberfläche, Tray-Menü, Gesamtsystem); die Prüfungen sind die `props_test.go`-Dateien, erschöpfend über kleine Modelle oder als
Stichprobe. `verify/red/` zeigt je Eigenschaft einen eingepflanzten Fehler, an dem die Prüfung scheitert.

Aufbau: `cmd/seamwalk` (Befehle), `internal/pairing` (Code), `internal/cpace` (CPace), `internal/channel` (mTLS-Kanal),
`internal/trust` (Vertrauensliste), `internal/input` (Eingabe-Schnittstelle, Fake) mit `internal/input/wayland`
(Wayland-Backend), `internal/input/ei` (Eingabeprotokoll von KDE und GNOME) und `internal/input/portal` (Erlaubnis, Sitzungen, Empfangen und Senden eines Besuchs dort), `internal/wire` (Rahmenformat des Eingabestroms), `internal/visit` (Besuch: wer hat die Maus),
`internal/node` (Dienst), `internal/mesh` (Netzkarte),
`internal/desktop` (Adapter je Desktop), `internal/clip`, `internal/dictation`, `internal/edge`,
`internal/discovery`, `internal/ctl` (Steuer-Socket), `internal/demo` (Vorführung = Ende-zu-Ende-Test),
`internal/ui` (Terminal-Aussehen), `internal/gui` (Webserver und Seite der Oberfläche, im Binary), `internal/tray` (Symbol
im Systemabschnitt über D-Bus), `internal/legacy` (einmaliges Umschreiben der Einstellungen von 0.6). Regeln für Agenten: `AGENTS.md`.

Mitwirken: `CONTRIBUTING.md` (Commit-Nachrichten nach Conventional Commits, `./check.sh` muss grün sein).
Sicherheitslücken bitte privat melden, siehe `SECURITY.md`. CI (`.github/workflows/ci.yml`) führt `./check.sh` aus,
`security.yml` prüft mit gitleaks, zizmor und OpenSSF Scorecard, `release.yml` erzeugt Releases mit release-please.

Lizenz: GPL-3.0-only.

## Stand

Stand: 2026-12-28 · Status: aktiv, öffentlich seit 2026-12-08, aktuelles Release v0.7.0 (bricht Bestehendes: überall Englisch, siehe „Umstieg von 0.6“; Entscheidung `docs/decisions/2026-12-21-english-only.md`); eigener Eingabekern fertig, Handtests an echter Hardware stehen aus
- **Umbau (seit 2026-12-08):** seamwalk fängt Maus und Tastatur selbst ab und spielt sie selbst ein, ohne lan-mouse
  (Entscheidung `docs/decisions/2026-12-08-own-input-core.md`, Plan `docs/plans/2026-12-08-own-core.md`).
  Fertig: Wayland-Backend, Rahmenformat, Strom über den gesicherten Kanal, Besuchs-Steuerung mit Notbremse und
  Wächterstreifen, lan-mouse entfernt, Schritt 4 (Tastaturbelegung reist mit, mehrere Monitore samt An- und Abstecken,
  Sperrbildschirm, Neuaufnahme der Zeigersperre; Bericht `docs/reports/2026-12-09-spike-leftovers.md`). Offen: Schritt 4
  an echter Hardware bestätigen (siehe Grenzen).
- Neubau mit dem 100x-Ablauf (frischer Code); der frühere Stand mit lan-mouse ist abgelöst.
- Veröffentlicht am 2026-12-08 als v0.1.0: CI, Sicherheitsprüfungen, Community-Dateien, Historie neu begonnen. Die frühere Historie (mit Sitzungsprotokollen) liegt privat in `lippistudio/seamwalk-historie`.
- Fertig: Kopplung, eigener Kanal, Maus und Tastatur über die Kante (eigener Kern), Anordnung, Zwischenablage, Dateien,
  Diktat mit Rückfall, Status und Waybar, Finden per mDNS/Tailscale, Paket und systemd-Unit, grafische Oberfläche
  (`seamwalk gui`, seit 2026-12-20 mit einer Karte des ganzen Netzes) und Symbol im Systemabschnitt (`seamwalk tray`; Entscheidung `docs/decisions/2026-12-08-gui.md`).
- 0.7.0 (veröffentlicht am 2026-12-28): alles auf Englisch – Code, Befehle, Oberfläche, Einstellungen, Protokoll und Doku; Einstellungen von 0.6 werden einmal umgeschrieben, alte Befehlsnamen gehen bis 0.8.0. Die deutschen Originale der Pläne, Entscheidungen und Berichte bleiben als Archiv in `docs/plaene/`, `docs/entscheidungen/` und `docs/berichte/`.
- Offen: Handproben an echter Hardware (Tastenkürzel, mehrere Monitore, AltGr, Sperrbildschirm); KDE und GNOME auf echter Hardware; ein Backend für X11; Erprobung der Zwischenablage unter KDE/GNOME.
- Nicht gebaut (Zusatzwünsche): `seamwalk jump` (Zeiger per Taste auf einen Rechner) und ein eigenes
  Omarchy-Bar-Plugin; das Waybar-Modul deckt die Anzeige ab.
- Geprüft: zwölf Judge-Runden vor dem Umbau (mit lan-mouse) und die Judge-Runden danach (2026-12-09/10: Code, Verhalten, Oberfläche, Ship-Test, die siebte Runde sagte „ready to ship“), 55 Eigenschaften im Ledger, alle halten und sind samt Mutationen geprüft (46 davon am 2026-12-21 erneut, die neun für KDE und GNOME am 2026-12-28); Bericht
  `docs/reports/2026-12-07-verification.md`. Karte des Projekts: `floorplan/index.html`.
- Sicherheitsprüfung 2026-12-09 (Bericht `docs/reports/2026-12-09-security-review.md`): Entkoppeln beendet gehaltene
  Verbindungen, Besuche und Aufnahmen sofort, die Vertrauensliste wird unter einer Dateisperre geschrieben, das Mikrofon
  verleiht standardmäßig nur der Platz-Rechner, der Schlüssel der Oberfläche steht nicht mehr in der Befehlszeile des Browsers. Seitdem nutzt die
  Oberfläche ein Einmal-Ticket und einen Sitzungskopf statt eines Cookies, fremde Texte werden vor Terminal und Meldung von
  Steuerzeichen befreit, die Fernanfrage zum Einfügen ist entfernt, und der Kanal begrenzt offene Verbindungen, Dateigröße und
  Plattenplatz (Bericht `docs/reports/2026-12-09-open-items.md`).
- Diktate enden nach zehn Minuten von selbst (Meldung); der nächste Druck transkribiert, was bis dahin aufgenommen ist.
- Offen: `offen liste --projekt seamwalk`; alle Handtests an echter Hardware stehen gesammelt in einem Punkt (O743).
