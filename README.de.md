<!-- translated-from: README.md sha256:214f9313d2a0 -->
<img src="internal/gui/web/icon.svg" alt="" width="72" height="72">

# seamwalk

<!-- languages:start -->
[English](README.md) · **Deutsch** · [Español](README.es.md) · [Português (BR)](README.pt-BR.md)
<!-- languages:end -->

<p align="center">
  <a href="docs/media/seamwalk-film.mp4"><img src="docs/media/seamwalk-film.gif" alt="seamwalk: Eine Maus und eine Tastatur steuern ein 13″-Notebook, einen Desktop und einen 17″-Laptop; Tippen, Kopieren und Einfügen und Dateien wandern über die Nähte mit; danach das seamwalk-Fenster mit Netzkarte, Kopplungscode und empfangenen Dateien" width="800"></a><br>
  <sub>Musik erzeugt mit Google Flow Music (Lyria 4)</sub>
</p>

Maus, Tastatur, Zwischenablage, Dateien und Diktat über mehrere Linux-Rechner – eingerichtet mit einem
6-stelligen Code, so einfach wie „Mouse without Borders“.

> **Stand der Erprobung:** Auf zwei echten Hyprland-Rechnern mit je einem Monitor sind Hinüber und Zurück, Notbremse
> (Pause und dreimal Esc), Tippen, Scrollen, Klicken, Ziehen, Zwischenablage und Dateien bestätigt
> (`docs/berichte/2026-12-08-echtlauf-erster-test.md`, zuletzt mit dem Stand nach Judge-Runde 2). **In zwei
> unsichtbaren Sway-Desktops geprüft (`tests/kopflos.sh`), noch nicht an echter Hardware:** die mitreisende
> Tastaturbelegung (AltGr, Shift, Z/Y), Tastenwiederholung, Esc nach Klick und Scrollen, mehrfaches Hin und Zurück, der
> Sperrbildschirm auf beiden Seiten, mehrere Monitore samt Ab- und Anstecken, der Weg über Eck (links hinaus, unten hinein). **Nur gegen Nachbildungen geprüft:**
> Unterdrückung der Tastenkürzel während des Besuchs, kürzere Totzeit bei einem WLAN-Aussetzer. KDE, GNOME und X11
> fehlen noch (Details unter „Grenzen“).

```
  ┌───────────┐    ┌───────────────┐    ┌─────────┐
  │ rechner-b │ ◀▶ │ ▸ rechner-a ◂ │ ◀▶ │ laptop  │
  └───────────┘    └───────────────┘    └─────────┘
```

- **Maus über die Kante, Tastatur geht mit.** seamwalk macht das selbst, ohne Zusatzprogramm: Ein schmaler Streifen am
  Bildschirmrand fängt den Zeiger ab, der Strom läuft über denselben gesicherten Kanal wie alles andere (Wayland:
  Hyprland und Sway; andere wlroots-Desktops sind nicht erprobt). Die Tastaturbelegung reist mit: Der andere Rechner
  tippt genau wie die eigene Tastatur, auch wenn er eine andere Belegung hat (AltGr, Z/Y, Shift+2). Die Notbremse holt die Maus sofort zurück: Pause oder dreimal Esc binnen einer Sekunde (beides einstellbar).
- **Anordnung:** `seamwalk anordnen laptop rechts` – der andere Rechner übernimmt die Gegenseite von selbst. Über Eck geht auch: `seamwalk anordnen laptop links --drueben unten` (hier links, drüben die untere Kante), wenn beide Version 0.3.0 oder neuer haben. An einer Kante steht ein Rechner: Koppeln und `anordnen` lehnen eine belegte Seite ab, und `seamwalk pruefen` nennt zwei Nachbarn an einer Kante aus einer älteren Version.
- **Zwischenablage:** Strg+C hier, Strg+V dort; Text und Bilder (je Kopie ein Format: Text, wenn er angeboten wird, sonst das Bild – eine Tabellenzelle kommt als Text an), bis 20 MB, ohne Echo. Dateilisten (kopierte Dateien) werden weder geschickt noch angenommen.
  Kopierte Dateien aus dem Dateimanager gehen nicht mit – dafür `seamwalk senden`.
- **Dateien:** `seamwalk senden urlaub.jpg` landet in `~/Downloads/seamwalk/` des Rechners, auf dem die Maus ist – oder
  war sie gerade hier, bei dem, den sie zuletzt besucht hat; mit `--an NAME` sagt man es selbst. Empfangene Dateien
  kann nur man selbst lesen (Ordner 0700, Dateien 0600), und eine Datei bekommt ihren Namen erst, wenn sie ganz da ist.
- **Diktat:** Taste drücken, sprechen, Taste drücken – transkribiert auf dem Rechner mit der GPU (whisper.cpp),
  eingefügt dort, wo die Maus ist. Fällt der Rechner aus, transkribiert der eigene.
- **Kantenmodus:** nahtlos, oder gesperrt und nur mit Freigabe-Taste offen (halten oder umschalten). Ein einzelner
  Übergang kann einen eigenen Modus haben, auch ganz gesperrt: etwa der Laptop unten bleibt nahtlos, der links ist
  nur mit der Taste oder gar nicht zu erreichen. Ein gesperrter Übergang gilt nur für den Weg von hier: Ein Nachbar
  kann weiter herüberkommen, und der Weg zurück zu dem Rechner, der diesen gerade steuert, bleibt so lange offen. Einen
  Nachbarn abweisen: `seamwalk abweisen` auf dem gesteuerten Rechner beendet den Besuch sofort und lässt den Nachbarn
  eine Weile nicht herein (5 Minuten, sonst `--minuten`); auf eine Taste gelegt, ist das die Notbremse der
  Empfängerseite.
- **Oberfläche:** `seamwalk gui` öffnet ein Fenster mit Karte (das ganze Netz; jeden Rechner auf jedes Feld ziehen, um die Übergänge einzustellen), Koppeln mit Code, Dateien senden, Einstellungen und Prüfung; `seamwalk tray` setzt ein Symbol in die Leiste.
- **Anzeige:** `seamwalk status`, Waybar-Modul, Benachrichtigungen.
- **Sperre gemeinsam:** Sperrt man den Platz-Rechner, sperren die anderen mit (`seamwalk sperren`, etwa aus hypridle).

Start: `go build -o seamwalk ./cmd/seamwalk && ./seamwalk vorfuehren`

Prüflauf: 2026-12-20 – `./pruefen.sh`

## Ausprobieren ohne zweiten Rechner

```
./seamwalk vorfuehren
```

Startet zwei seamwalk-Knoten auf diesem Gerät, koppelt sie mit Code und spielt alles einmal durch:
Zwischenablage hin und zurück, Bild, Datei mit Prüfsumme, Diktat über den anderen Rechner, die Maus geht über die
Kante hinüber und zurück, ein Fremder wird abgewiesen. Maus, Tastatur, Mikrofon und Zwischenablage dieses Rechners
bleiben unberührt; jeder Schritt zeigt seine Zeit.

## Einrichten

Voraussetzungen: Linux mit Wayland (Hyprland, Sway, KDE; GNOME siehe Grenzen) oder X11, Go ≥ 1.27.5 zum Bauen. Die Maus
weitergeben und empfangen kann seamwalk heute unter Wayland mit wlroots-Protokollen (Hyprland, Sway). Je nach Desktop: `wl-clipboard` und `wtype` (wlroots/Hyprland), `ydotool` (KDE/GNOME), `xclip` und
`xdotool` (X11), unter KDE/GNOME dazu ein laufender `ydotoold`; `pipewire` für die Aufnahme, `avahi` zum Finden im Heimnetz, `whisper.cpp` fürs Diktat, `xkbcli` (libxkbcommon), um die Belegung eines besuchenden Rechners zu übernehmen.

Arch: `makepkg -si` im Repo baut und installiert das Paket samt der systemd-User-Unit `seamwalk.service`.

Ohne das Arch-Paket (Debian, Fedora, openSUSE, Arch ohne makepkg): seamwalk mit `go build ./cmd/seamwalk` bauen und nach
`~/.local/bin` kopieren, dann `seamwalk einrichten --dienst` – es schreibt die User-Unit `seamwalk.service` nach
`~/.config/systemd/user/`.

Unter Sway und unter Hyprland ohne uwsm startet `graphical-session.target` nicht; dort laufen die Dienste nach dem
Anmelden nur, wenn die Sitzung sie startet, und sie sehen die Sitzungsvariablen (`WAYLAND_DISPLAY`,
`HYPRLAND_INSTANCE_SIGNATURE`) erst nach `import-environment`. Eine Zeile in der Sitzungs-Konfiguration erledigt beides
(`exec` statt `exec-once` bei Sway):

```
exec-once = systemctl --user import-environment WAYLAND_DISPLAY HYPRLAND_INSTANCE_SIGNATURE SWAYSOCK XDG_CURRENT_DESKTOP DISPLAY && systemctl --user start seamwalk
```

`seamwalk einrichten` und `seamwalk pruefen` sagen Bescheid, wenn das nötig ist.

Auf jedem Rechner:

```
systemctl --user enable --now seamwalk
seamwalk einrichten        # Firewall-Vorschlag, Tastenbindungen
```

Koppeln – auf Rechner A:

```
seamwalk koppeln
```

A zeigt einen Code in großen Ziffern und seine Adresse. Auf Rechner B:

```
seamwalk koppeln 192.0.2.10        # oder den Namen, wenn mDNS ihn findet (seamwalk finden)
  Wo steht der andere Rechner (192.0.2.10) von hier aus? [links/rechts/oben/unten] (rechts)     # Vorschlag: erste freie Seite
  Code von 192.0.2.10: 481207
```

Danach kennen sich beide dauerhaft und beide zeigen die Karte. Gespeichert wird erst, wenn beide Seiten einverstanden sind; lehnt eine ab, behält keine etwas, und der Code gilt
weiter. Abgelehnt wird ein Rechner mit demselben Namen wie man selbst (dann auf einem `name` in der config.json
ändern) und ein neuer Rechner unter einem Namen, der schon gekoppelt ist. Ist es derselbe Rechner, nur neu
installiert, auf der Seite mit dem alten Eintrag `seamwalk koppeln --ersetzen` nehmen. Der Code gilt zwei Minuten,
nur einmal, und nach drei falschen Eingaben oder sechs Ablehnungen ist er gesperrt. Den Code gibt man in der Abfrage oder über
die Standardeingabe ein (`echo CODE | seamwalk koppeln ADRESSE`), nie in der Befehlszeile, die jedes Konto auf dem
Rechner mitlesen kann. Ändert sich die Adresse eines Nachbarn (neue IP vom
Router, anderer Port), lernt der Dienst sie aus dessen nächstem Ping. Haben beide
Rechner neue Adressen bekommen, sucht der Dienst nach drei verpassten Pings den Nachbarn unter seinem Namen im Netz
(mDNS bzw. Tailscale) neu und übernimmt nur eine Adresse, die mit dem gespeicherten Fingerabdruck antwortet. Steht schon ein Rechner auf der gewählten Seite, lehnt die Seite, die schon einen Nachbarn dort
hat, die Kopplung ab und nennt das passende `--seite` (an einer Kante steht nur ein Rechner); der Code gilt
dann weiter.

`seamwalk pruefen` sieht alles durch: Wayland-Protokolle für die Maus, Desktop-Werkzeuge, Diktat, Dienst, jeden Nachbarn mit Antwortzeit.

## Oberfläche

```
seamwalk gui        # Fenster öffnen (Chrome, Chromium, Brave …; sonst der Standardbrowser)
seamwalk tray       # Symbol im Systemabschnitt der Leiste; Klick öffnet das Fenster
```

- **Übersicht:** Karte des ganzen Netzes: Jeder Rechner, den ein gekoppelter Nachbar kennt, erscheint, auch die, mit denen dieser Rechner nicht gekoppelt ist (die Rechner geben ihre Übergänge im Ping weiter). Jeder Rechner lässt sich auf jedes Feld ziehen oder mit den Pfeiltasten schieben. Rechner, die sich auf der Karte berühren, bekommen an dieser Seite einen Übergang; gekoppelte, die sich nicht berühren, stehen „abseits“ (gekoppelt, Übergang zu); zwischen nicht gekoppelten gibt es nie einen Übergang (ein Ketten-Knopf in der Fuge sagt, wie man sie koppelt). Eine Änderung zwischen zwei anderen Rechnern geht als Auftrag über gekoppelte Rechner (höchstens sechs Stationen) an einen von beiden; ein Rechner mit ausgeschaltetem „Umstellen über andere Karten“ lehnt ab. Beim Loslassen leuchtet der neue Übergang sofort auf, „Rückgängig“ nimmt den Zug zurück. Ein Zug ändert nur die Übergänge der Rechner, die er bewegt hat; was schon vorher nicht zur Karte passte, bleibt, bis „So übernehmen“ die ganze Karte übernimmt. „Abseits“ hält auch einen Nachbarn mit älterem seamwalk draußen, der es nicht kennt; `nachbarn`, `pruefen` und `status` zeigen ihn als „abseits“. Das Menü „…“ einer Karte stellt den Übergang zu diesem Rechner ein (wie alle Kanten, nahtlos, nur mit Taste, gesperrt); ein gesperrter Übergang zeigt ein Schloss an der Fuge. Unter der Karte: Hinweise, Legende, Notbremse und Zähler der Zwischenablage. Daneben: Kantenmodus samt Freigabe, Diktat und Sperre; unten der Verlauf („Maus ist auf …“). Entscheidung `docs/entscheidungen/2026-12-20-netzkarte.md`.
- **Koppeln:** „Code zeigen“ (große Ziffern, Adresse, Rest der Gültigkeit, Fehlversuche) oder „Beitreten“ mit Adresse und
  Code; die im Netz gefundenen Rechner stehen oben in „Beitreten“, ein Klick trägt die Adresse ein.
- **Dateien:** Dateien hineinziehen oder auswählen, Ziel wählen; darunter die empfangenen Dateien mit „Ordner öffnen“.
- **Einstellungen:** alle Felder der config.json mit Erklärung, außer dem Kantenmodus, den die Übersicht sofort umschaltet; Werte, die eine Funktion still abschalten würden (Kopiergrenze unter 1 MB, unsinnige Sprache), weist Speichern ab; ein Neustart des Dienstes (Knopf im Banner) übernimmt sie. „Umstellen über andere Karten“ (Standard: an) legt fest, ob andere Rechner die Übergänge dieses Rechners über ihre Karte umstellen dürfen.
- **Prüfung:** dieselben Zeilen wie `seamwalk pruefen`.

Der Server lauscht nur auf `127.0.0.1` (zufälliger Port) und liegt im Binary, es gibt nichts zu installieren. Für jedes
Fenster holt `seamwalk gui` mit dem Zugangsschlüssel ein Einmal-Ticket (zwei Minuten gültig) und gibt dem Browser nur eine
Startseite im eigenen Laufzeitordner, die nur du lesen kannst, so stehen weder Schlüssel noch Ticket in der Befehlszeile des
Browsers. Die Seite tauscht das Ticket gegen einen Sitzungsschlüssel, den sie in ihrem Tab behält und bei jeder Anfrage als
Kopf mitschickt (kein Cookie, ein anderer Server auf 127.0.0.1 sieht ihn also nie). Dazu kommen der richtige
Host-Kopf und bei Änderungen der Kopf `X-Seamwalk`; fremde Webseiten im selben Browser kommen so nicht heran. Ein zweiter
Aufruf von `seamwalk gui` öffnet nur ein weiteres Fenster am laufenden Server, und erst nachdem dieser bewiesen hat, dass er
den Zugangsschlüssel kennt (der Schlüssel selbst verlässt den Befehl nie); fehlt der Beweis, etwa weil ein abgestürzter
Lauf seine Adresse hinterlassen hat, startet ein neuer Server. Der Server endet von selbst, wenn das Fenster zu
ist (`--bleiben` hält ihn, `--kein-fenster` nennt nur die Adresse). `seamwalk einrichten --dienst` schreibt neben der
Dienst-Unit auch `seamwalk-tray.service`, den Starter `~/.local/share/applications/seamwalk.desktop` und das Symbol
(`~/.local/share/icons/hicolor/scalable/apps/seamwalk.svg`); das Paket bringt beides unter `/usr/share` mit. Das Symbol im
Systemabschnitt braucht eine Leiste mit Systemabschnitt (Omarchy: Widget `omarchy.tray`, Waybar: Modul `tray`).

## Befehle

| Befehl | Wirkung |
|---|---|
| `koppeln [ADRESSE] [--seite S] [--ersetzen]` | ohne Adresse: Code zeigen und warten · mit Adresse: dort koppeln · `--ersetzen`: gleichnamigen alten Eintrag ersetzen |
| `nachbarn` | gekoppelte Rechner, erreichbar, Antwortzeit |
| `anordnen [NAME SEITE] [--drueben SEITE]` | Karte zeigen · Seite ändern; `--drueben` setzt die Kante drüben für einen Übergang über Eck (braucht den Dienst auf beiden Seiten) (die Gegenseite stellt sich drüben selbst ein; eine belegte Seite wird abgelehnt; war der andere aus, übernimmt er die neuere Einstellung beim nächsten Ping von selbst) |
| `entkoppeln NAME` | Rechner vergessen; der Nachbar bekommt Bescheid und vergisst uns ebenfalls. Erreicht der Befehl den laufenden Dienst nicht, meldet er einen Fehler, und der Dienst zieht binnen 15 s nach |
| `finden` | seamwalk-Rechner im Netz suchen |
| `status [--folgen] [--json\|--waybar]` | wer hat die Maus, Kante, Mikro, Diktat · `--folgen --json` gibt je Änderung eine JSON-Zeile |
| `senden DATEI… [--an NAME]` | Dateien dorthin, wo die Maus ist bzw. zuletzt war |
| `diktat umschalten` | Aufnahme an · aus, transkribieren, einfügen |
| `kante nahtlos\|halten\|umschalten` | Kantenmodus (bleibt gespeichert) |
| `kante druecken\|loslassen\|wechseln` | Freigabe-Taste |
| `kante nahtlos\|halten\|umschalten\|gesperrt\|standard --nachbar NAME` | eigener Modus nur für den Weg von hier zu NAME (`standard`: wieder wie alle Kanten); steht in `peers.json` |
| `sperren` | die gekoppelten Rechner mitsperren (für hypridle `lock_cmd`) |
| `abweisen [NAME] [--minuten N]` | Besuch von NAME beenden (ohne NAME: von dem Nachbarn, der diesen Rechner gerade steuert) und ihn N Minuten nicht hereinlassen (Standard 5, `0` hebt es auf); der Nachbar schließt seine Kante hierher; gilt bis zum Neustart des Dienstes |
| `gui [--kein-fenster] [--bleiben]` | grafische Oberfläche (Fenster); `--kein-fenster` nennt nur die Adresse |
| `tray` | Symbol im Systemabschnitt: Maus-Stand, Menü (Diktat, Sperren, Dienst starten), Klick öffnet die Oberfläche |
| `einrichten [--dienst]` | Firewall-Vorschlag, systemd-Units (Dienst und Symbol), Tastenbindungen |
| `pruefen` | Gesamtprüfung mit den Grenzen |
| `vorfuehren [--behalten]` | zwei Knoten auf diesem Gerät, alles einmal durch |
| `dienst` | Dienst im Vordergrund (sonst per systemd) |

## Einstellungen

`~/.config/seamwalk/config.json` (wird beim ersten Aufruf angelegt):

| Feld | Standard | Bedeutung |
|---|---|---|
| `name` | Hostname | Name dieses Rechners (a–z, 0–9, Bindestrich) |
| `port`, `kopplungs_port` | 4243, 4244 | eigener Kanal (tcp, auch für die Maus), Kopplung (tcp) |
| `notbremse_taste` | 119 (Pause) | evdev-Code der Taste, die beim Weitergeben die Maus sofort zurückholt; die Taste selbst wird nicht weitergereicht. Den Code einer Taste zeigt `sudo evtest` oder `wev`; `0` schaltet sie ab |
| `notbremse_esc` | `true` | dreimal Esc binnen einer Sekunde holt die Maus ebenfalls zurück (für Tastaturen ohne Pause); wer Esc oft mehrfach drückt, setzt `false`. Sind beide Notbremsen aus, warnt `seamwalk pruefen` |
| `netz` | `lan` | `lan` (mDNS) oder `tailscale` (Rechner aus dem Tailnet, lauscht nur dort) |
| `im_netz_melden` | `true` | per mDNS sichtbar sein |
| `platz` | `false` | hier sitzt man: die Maus beginnt hier, und Nachbarn mit `diktat.mikro` = `platz` nehmen hier auf, solange man sie von hier steuert (die Nachbarn erfahren eine Änderung beim nächsten Ping) |
| `kante` | `nahtlos` | `nahtlos`, `halten`, `umschalten` |
| `anordnung_sperren` | `false` | `true`: Karten anderer Rechner können diesen Rechner nicht umstellen (Aufträge und Anordnen von einer Karte werden abgewiesen, auch wenn sie später über den Seitenabgleich kommen, weil dieser Rechner aus war); die eigene Karte und `seamwalk anordnen` gehen weiter. In der Oberfläche: Einstellungen, „Umstellen über andere Karten“ |
| `zwischenablage`, `zwischenablage_max_bytes` | `true`, 20 MB | gemeinsame Zwischenablage an/aus, Grenze |
| `diktat.server` | leer | Rechner, der transkribiert; leer = dieser |
| `diktat.backend`, `diktat.modell`, `diktat.sprache` | `whisper`, –, `de` | `whisper` (whisper.cpp, Modell `ggml-*.bin`), `superwhisper`, `fake` |
| `diktat.mikro` | `ziel` | `ziel` (wo die Maus ist), `platz` (der Platz-Rechner, wenn er diesen Rechner gerade steuert, sonst hier) oder ein Rechnername |
| `diktat.mikro_verleihen` | `platz` | wer mit dem Mikrofon dieses Rechners aufnehmen darf: `platz` (nur wenn er der Platz-Rechner ist), `alle` (jeder gekoppelte Nachbar), `aus` (niemand); jede Aufnahme für einen Nachbarn zeigt eine Meldung |
| `sperre_gemeinsam` | `true` | sperrt ein Nachbar mit `seamwalk sperren`, sperrt dieser Rechner mit (`loginctl lock-session`) |
| `desktop` | erkannt | `hyprland`, `wlroots`, `kde`, `gnome`, `x11`, `fake` |
| `downloads` | `~/Downloads/seamwalk` | Zielordner für empfangene Dateien; seamwalk legt ihn mit 0700 an, ein eingestellter Ordner behält seine Rechte |

## Tasten

seamwalk bindet keine Tasten selbst; `seamwalk einrichten` zeigt die Zeilen. Für Hyprland:

```
bind  = SUPER, F12, exec, seamwalk diktat umschalten
bind  = , Scroll_Lock, exec, seamwalk kante wechseln     # Freigabe umschalten
# oder statt dessen halten:
# bind  = , Scroll_Lock, exec, seamwalk kante druecken
# bindr = , Scroll_Lock, exec, seamwalk kante loslassen
```

Die Kantentaste wirkt nur auf dem Rechner, auf dem sie gebunden ist: Auf dem Platz-Rechner (dort sitzt man) schaltet sie dessen Kante;
während die Maus drüben ist, läuft sie auf dem anderen Rechner und schaltet dessen Sperre, wenn sie dort ebenfalls gebunden ist. Dort bleibt die Kante im Modus `umschalten`
offen, bis man wieder auf dem Platz-Rechner ist.

Sperre gemeinsam mit hypridle (`~/.config/hypr/hypridle.conf`):

```
general {
    lock_cmd = seamwalk sperren; pidof hyprlock || hyprlock
}
```

Die Diktat-Taste gehört auf jeden Rechner: seamwalk bringt den Tastendruck dorthin, wo die Maus ist, und dort
startet das Diktat.

## Waybar

`contrib/waybar/config.jsonc` und `style.css` (im Paket unter `/usr/share/seamwalk/waybar/`): zeigt, wer die Maus
hat, ◆ hier, ◇ dort, ▣ gesperrt, ● Diktat läuft; rot „fehler“, wenn die config.json kaputt ist (Grund im Tooltip).
Klick schaltet die Kante, Rechtsklick das Diktat.

## Sicherheit

- Kopplung mit CPace (PAKE, draft-irtf-cfrg-cpace-21 über ristretto255, eigene Umsetzung in `internal/cpace`, gegen die Testvektoren des Entwurfs geprüft; Rechner mit 0.5.0 oder älter koppeln mit der älteren Variante und müssen erst aktualisiert werden): Wer den Code nicht kennt, bekommt einen anderen Schlüssel; ein Mithörer kann den Code
  nicht nachträglich raten. Der beitretende Rechner beweist den Schlüssel zuerst, erst dann antwortet der wartende.
  Beide weisen außerdem nach, dass sie den Schlüssel zu dem Fingerabdruck besitzen, den sie schicken; wer den Code
  kennt, kann so keinen fremden Fingerabdruck eintragen lassen. Ein Rechner mit 0.3.3 oder älter wird mit dem Hinweis
  abgelehnt, beide zu aktualisieren. Verbindungen, die keinen Code raten (stumm, Müll), kosten keinen Versuch und halten
  niemanden auf.
- Danach nur TLS 1.3 mit gegenseitiger Prüfung der Zertifikats-Fingerabdrücke. Ein ungekoppelter Rechner scheitert im
  Handschlag und bekommt kein Byte Anwendungsdaten; `seamwalk entkoppeln` sperrt sofort: wartende Verbindungen, noch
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
- Mit dem Mikrofon aufnehmen dürfen Nachbarn standardmäßig nur am Platz-Rechner (`diktat.mikro_verleihen`); Aufnahmen
  liegen in `~/.cache/seamwalk/aufnahme` (nur für dich lesbar) und werden nach dem Transkribieren gelöscht.
- Auf dem Rechner mit Diktat-Backend darf jeder gekoppelte Nachbar transkribieren lassen; es läuft eine Transkription zur Zeit, zwei weitere warten (eine je Nachbar), jede weitere wird mit einer Meldung abgelehnt. Legt der Nachbar auf, endet seine Transkription. Lehnt der Transkriptions-Rechner ab, sagt der lokale Rückfall das.
- Ein Nachbar, der sich Platz-Rechner nennt, gewinnt damit nichts: Er öffnet keinen gesperrten Übergang und bekommt kein
  Mikrofon; `seamwalk pruefen` warnt, wenn sich mehr als ein Rechner Platz-Rechner nennt.
- Gekoppelt heißt volles Vertrauen: Ein gekoppelter Nachbar darf bei dir tippen und klicken (er öffnet dazu einen Strom
  an der Kante, an der er steht). Kopple nur Rechner, denen du so weit traust.
- Die Maus geht nur zu Nachbarn, die auf den letzten Ping geantwortet haben und die Maus empfangen können; zu einem
  ausgeschalteten Rechner bleibt die Kante zu. Ein Besuch endet nach 2 s ohne Lebenszeichen, hängt die Leitung bei
  voller Warteschlange, endet er sofort; gehaltene Tasten werden dann losgelassen.
- Zwischenablage: Kopien, die ihr Programm als geheim markiert (`x-kde-passwordManagerHint`: KeePassXC, KDE), bleiben
  lokal, auch wenn die Markierung erscheint, während seamwalk die Kopie liest. Programme ohne diese Markierung (`pass -c`, `wl-copy`, die meisten Kommandozeilen-Werkzeuge) sind für seamwalk
  gewöhnlicher Text: Ein so kopiertes Passwort geht an alle Rechner und steht dort in deren Zwischenablage-Verlauf.
  Wer das nicht will, setzt `zwischenablage` auf `false`.

## Grenzen

- Die Maus weitergeben und empfangen geht heute nur unter Wayland mit den wlroots-Protokollen (Hyprland, Sway). KDE und
  GNOME (Portale) und X11 brauchen eigene Backends und fehlen noch; solche Rechner nehmen an Zwischenablage, Dateien
  und Diktat teil, aber nicht an der Maus.
- Mehrere Monitore: Jede Kante liegt am äußersten Monitor ihrer Seite (Lage über xdg-output), eintritt am Rand dieses
  Monitors. Wird ein Monitor ab- oder angesteckt, ziehen die Streifen mit. Geprüft in unsichtbaren Sway-Desktops mit
  versetzten Monitoren und Skalierung, noch nicht an einem echten Mehrmonitor-Aufbau. Bietet der Compositor xdg-output
  nicht an, warnt `seamwalk pruefen`.
- Der Randstreifen ist 8 Pixel breit und unsichtbar: An Kanten mit Nachbar kommt man an Bildlaufleisten, heiße Ecken und den äußersten Rand einer Leiste nicht mehr heran; wer dort etwas braucht, sperrt die Kante (`kante halten` oder `umschalten`), sperrt nur diesen Übergang (`kante gesperrt --nachbar NAME`) oder lässt die Seite ohne Nachbar.
- Sperrbildschirm: Sperrt der sendende Rechner während eines Besuchs, endet der Besuch, und die Maus ist wieder daheim.
  Sperrt der empfangende, tippt die Tastatur in sein Passwortfeld; der Rückweg über die Kante ist nach dem Entsperren
  wieder da, die Notbremse geht jederzeit.
- Tastaturbelegung: Der sendende Rechner schickt seine Belegung zu Beginn des Besuchs mit; der Empfänger nutzt sie für
  diesen Besuch und kehrt danach zur eigenen zurück. Ein Rechner mit seamwalk v0.1.0 versteht das nicht; dort gilt wie
  bisher seine eigene Belegung. Der Empfänger übernimmt je Besuch eine Belegung, nur gleich zu Beginn und erst, wenn
  `xkbcli` (libxkbcommon) sie probeweise übersetzt hat; eine Belegung, die nicht übersetzt oder Dateien nachlädt
  (`include`), lehnt er ab, und der Besuch tippt mit seiner eigenen. Ohne `xkbcli` bleibt es immer bei der eigenen
  Belegung; `seamwalk pruefen` sagt das.
- Die Tastenwiederholung macht der empfangende Rechner, in seinem eigenen Tempo. Stockt das Netz länger als die
  Verzögerung bis zur Wiederholung (meist 0,6 s), während eine Taste gehalten wird, wiederholt sich das Zeichen drüben,
  bis das Loslassen ankommt.
- Höchstens vier Nachbarn je Rechner, einer je Kante; für einen fünften erst einen entkoppeln.
- Ziehen über die Kante gibt es unter Wayland nicht – Dateien mit `seamwalk senden`.
- KDE und GNOME: Das Diktat tippt dort über `ydotool type`, das Zeichen als US-Tastencodes schickt – auf einer deutschen
  Belegung können y/z vertauscht sein. Zeichen außerhalb von ASCII (Umlaute) kann `ydotool` nicht tippen: Ein solcher
  Text wird nicht getippt, sondern in die Zwischenablage gelegt, und eine Meldung sagt, ihn mit Strg+V einzufügen. Unter Hyprland, Sway und X11 tippt `wtype` bzw. `xdotool`.
- GNOME: Die gemeinsame Zwischenablage braucht das Wayland-Protokoll data-control, das GNOME nicht anbietet;
  `seamwalk pruefen` probiert es aus und meldet es. KDE und GNOME sind nicht auf echten Rechnern erprobt.
- Oberfläche: Die Seite ist in kopflosem Chrome und Chromium mit Klickfolgen (Koppeln, Ziehen über den Ziehweg des Browsers, Dateien bis 1,5 GiB, Einstellungen, Diktat) gegen zwei echte Dienste geprüft; `seamwalk gui` öffnet ein App-Fenster. Firefox ist nicht geprüft. Das Symbol im Systemabschnitt meldet sich an der Omarchy-Leiste an und wird von ihr abgefragt; Bild und Menü-Klick an einer echten Leiste sind noch nicht gesehen. GNOME zeigt solche Symbole nur mit Erweiterung. Ohne Chromium-Browser öffnet der Standardbrowser die Seite als gewöhnlichen Tab.
- Ein Paket fürs AUR fehlt: `PKGBUILD` baut aus dem ausgecheckten Repo.
- Getestet ist alles mit Nachbildungen (Fake-Desktop, Fake-Eingabe, Fake-Diktat) und zwei echten Diensten auf einem
  Rechner; der Wayland-Zugriff hat einen Live-Test (`SEAMWALK_LIVE=1 go test ./internal/input/wayland/`, bewegt den
  echten Zeiger), und `tests/kopflos.sh` lässt den echten Eingabecode zwischen zwei unsichtbaren Sway-Desktops laufen
  (Belegungen, Wiederholung, Sperrbildschirm, Monitore). Ein Lauf des fertigen Dienstes auf zwei echten Hyprland-Rechnern ist von Hand bestätigt
  (`docs/berichte/2026-12-08-echtlauf-erster-test.md`); unbestätigt sind Tastenkürzel (SUPER+…) während des Besuchs
  (der Inhibitor ist eingebaut, ob Hyprland ihn für den Streifen beachtet, steht aus), mehrere Monitore, AltGr bei
  anderer Belegung, Neustart des Empfängers mitten im Besuch und der Sperrbildschirm. Die Firewall muss den Kanalport
  (4243/tcp) und den Kopplungsport (4244/tcp) zulassen.

## Entwickeln

```
./pruefen.sh        # gofmt, vet, Tests mit Race-Detector, Build, Vorführung, zwei echte Dienste, kopflos, PKGBUILD
tests/kopflos.sh    # nur der Wayland-Lauf: zwei unsichtbare Sways (braucht sway und xkbcli), etwa 1,5 Minuten
```

Ohne `sway` und `xkbcli` sagt `./pruefen.sh`, dass es den Wayland-Lauf überspringt. Der CI-Rechner hat beides nicht,
die CI prüft das Wayland-Backend also nicht; vor einem Release `tests/kopflos.sh` lokal laufen lassen.
Versionsnummern schreibt release-please in `cmd/seamwalk/main.go` und `PKGBUILD` (Marke `x-release-please-version`,
Einstellungen in `release-please-config.json`).

Eigenschaften, die nie brechen dürfen, stehen in `verify/ledger.tsv` (Kopplung, Kanal, Kante, Besuch, Rahmenformat,
Zwischenablage, Dateiablage, Zugangsschutz der Oberfläche, Tray-Menü, Gesamtsystem); die Prüfungen sind die `props_test.go`-Dateien, erschöpfend über kleine Modelle oder als
Stichprobe. `verify/red/` zeigt je Eigenschaft einen eingepflanzten Fehler, an dem die Prüfung scheitert.

Aufbau: `cmd/seamwalk` (Befehle), `internal/pairing` (Code), `internal/cpace` (CPace), `internal/channel` (mTLS-Kanal),
`internal/trust` (Vertrauensliste), `internal/input` (Eingabe-Schnittstelle, Fake) mit `internal/input/wayland`
(Wayland-Backend), `internal/wire` (Rahmenformat des Eingabestroms), `internal/visit` (Besuch: wer hat die Maus),
`internal/node` (Dienst),
`internal/desktop` (Adapter je Desktop), `internal/clip`, `internal/dictation`, `internal/edge`,
`internal/discovery`, `internal/ctl` (Steuer-Socket), `internal/demo` (Vorführung = Ende-zu-Ende-Test),
`internal/ui` (Terminal-Aussehen), `internal/gui` (Webserver und Seite der Oberfläche, im Binary), `internal/tray` (Symbol
im Systemabschnitt über D-Bus). Regeln für Agenten: `AGENTS.md`.

Mitwirken: `CONTRIBUTING.md` (Commit-Nachrichten nach Conventional Commits, `./pruefen.sh` muss grün sein).
Sicherheitslücken bitte privat melden, siehe `SECURITY.md`. CI (`.github/workflows/ci.yml`) führt `./pruefen.sh` aus,
`sicherheit.yml` prüft mit gitleaks, zizmor und OpenSSF Scorecard, `release.yml` erzeugt Releases mit release-please.

Lizenz: GPL-3.0-only.

## Stand

Stand: 2026-12-20 · Status: aktiv, öffentlich seit 2026-12-08, aktuelles Release v0.3.2 (v0.3.0: Übergang über Eck, Härtung, Oberfläche; v0.3.1/v0.3.2: Go 1.27.5 gegen Lücken in net/http und Korrekturen an der Oberfläche); eigener Eingabekern fertig, Handtests an echter Hardware stehen aus
- **Umbau (seit 2026-12-08):** seamwalk fängt Maus und Tastatur selbst ab und spielt sie selbst ein, ohne lan-mouse
  (Entscheidung `docs/entscheidungen/2026-12-08-eigener-eingabekern.md`, Plan `docs/plaene/2026-12-08-eigener-kern.md`).
  Fertig: Wayland-Backend, Rahmenformat, Strom über den gesicherten Kanal, Besuchs-Steuerung mit Notbremse und
  Wächterstreifen, lan-mouse entfernt, Schritt 4 (Tastaturbelegung reist mit, mehrere Monitore samt An- und Abstecken,
  Sperrbildschirm, Neuaufnahme der Zeigersperre; Bericht `docs/berichte/2026-12-09-spike-reste.md`). Offen: Schritt 4
  an echter Hardware bestätigen (siehe Grenzen).
- Neubau mit dem 100x-Ablauf (frischer Code); der frühere Stand mit lan-mouse ist abgelöst.
- Veröffentlicht am 2026-12-08 als v0.1.0: CI, Sicherheitsprüfungen, Community-Dateien, Historie neu begonnen. Die frühere Historie (mit Sitzungsprotokollen) liegt privat in `datlippi/seamwalk-historie`.
- Fertig: Kopplung, eigener Kanal, Maus und Tastatur über die Kante (eigener Kern), Anordnung, Zwischenablage, Dateien,
  Diktat mit Rückfall, Status und Waybar, Finden per mDNS/Tailscale, Paket und systemd-Unit, grafische Oberfläche
  (`seamwalk gui`, seit 2026-12-20 mit einer Karte des ganzen Netzes) und Symbol im Systemabschnitt (`seamwalk tray`; Entscheidung `docs/entscheidungen/2026-12-08-gui.md`).
- Offen: Handproben an echter Hardware (Tastenkürzel, mehrere Monitore, AltGr, Sperrbildschirm); Backends für KDE/GNOME und X11; Erprobung der Zwischenablage unter KDE/GNOME.
- Nicht gebaut (Zusatzwünsche): `seamwalk springen` (Zeiger per Taste auf einen Rechner) und ein eigenes
  Omarchy-Bar-Plugin; das Waybar-Modul deckt die Anzeige ab.
- Geprüft: zwölf Judge-Runden vor dem Umbau (mit lan-mouse) und die Judge-Runden danach (2026-12-09/10: Code, Verhalten, Oberfläche, Ship-Test, die siebte Runde sagte „ready to ship“), 41 Eigenschaften im Ledger, alle halten und sind am 2026-12-20 samt Mutationen neu geprüft; Bericht
  `docs/berichte/2026-12-07-pruefung.md`. Karte des Projekts: `floorplan/index.html`.
- Sicherheitsprüfung 2026-12-09 (Bericht `docs/berichte/2026-12-09-sicherheitspruefung.md`): Entkoppeln beendet gehaltene
  Verbindungen, Besuche und Aufnahmen sofort, die Vertrauensliste wird unter einer Dateisperre geschrieben, das Mikrofon
  verleiht standardmäßig nur der Platz-Rechner, der Schlüssel der Oberfläche steht nicht mehr in der Befehlszeile des Browsers. Seitdem nutzt die
  Oberfläche ein Einmal-Ticket und einen Sitzungskopf statt eines Cookies, fremde Texte werden vor Terminal und Meldung von
  Steuerzeichen befreit, die Fernanfrage `einfuegen` ist entfernt, und der Kanal begrenzt offene Verbindungen, Dateigröße und
  Plattenplatz (Bericht `docs/berichte/2026-12-09-offene-punkte.md`).
- Diktate enden nach zehn Minuten von selbst (Meldung); der nächste Druck transkribiert, was bis dahin aufgenommen ist.
- Offen: `offen liste --projekt seamwalk`; alle Handtests an echter Hardware stehen gesammelt in einem Punkt (O743).
