# Plan: seamwalk – Maus, Tastatur, Diktat und Zwischenablage über mehrere Linux-Rechner

Status: abgelöst – durch den Neubau mit eigenem Eingabekern (`docs/plaene/2026-12-08-eigener-kern.md`)

Projektname: **seamwalk** (auf GitHub ohne gleichnamiges Repo, geprüft 2026-11-30).

## Context

Lippi will etwas wie Mouse without Borders für Linux. Gebaut wird es von Anfang an für alle: jeder gängige
Linux-Desktop, im ganz normalen Heimnetz, so einfach einzurichten wie bei Microsoft (dort: auf Rechner A wird ein
Sicherheitscode angezeigt, auf Rechner B tippt man Code und Rechnernamen ein, fertig). Wer Tailscale nutzt, kann
seamwalk zusätzlich über das Tailnet laufen lassen. Erster Einsatz bei uns: die drei Omarchy-Rechner **rechner-a**
(Desktop, 2× 4K, große GPU), **rechner-b** und **rechner-c**, bei uns über das Tailnet.

Gewünscht:
1. Maus fährt über den Bildschirmrand auf den anderen Rechner, Tastatur geht mit.
2. Bildschirmanordnung einstellbar.
3. Diktat: Transkription auf einem festgelegten Rechner (bei uns rechner-a wegen der GPU), Text landet auf dem Rechner,
   der gerade die Maus hat. Mikro einstellbar, Standard: Mikro des gerade bedienten Rechners.
4. Gemeinsame Zwischenablage.
5. Dateien rüberschicken.
6. Anzeige: welcher Rechner ist aktiv, welches Mikro.

## Ansatz

**Kern = lan-mouse** (Open Source, GPL-3.0, in Arch `extra` 0.11.0), als Paket-Abhängigkeit: Wer
seamwalk installiert, bekommt lan-mouse von der Paketverwaltung mit. Läuft unter Hyprland/Sway/wlroots, KDE, GNOME
(über libei/Portale) und X11, verschlüsselt per DTLS, Kopplung per Fingerabdruck, Anordnung je Gegenrechner
(links/rechts/oben/unten). seamwalk baut darauf auf, statt es nachzubauen.

**seamwalk** = ein Go-Programm (ein Binary für alle Rechner, Dienste als systemd-User-Units), Lizenz GPL-3.0 wie lan-mouse.
Ablage: dieses Repo. Alles Desktop-Abhängige steckt hinter kleinen Adaptern, die beim Start
erkannt werden:

| Aufgabe | Wayland wlroots/Hyprland | KDE/GNOME Wayland | X11 |
|---|---|---|---|
| Text einfügen | `wtype` | `ydotool` bzw. RemoteDesktop-Portal | `xdotool` |
| Zwischenablage | `wl-clipboard` | `wl-clipboard` | `xclip` |
| Audio | PipeWire (`pw-record`), Fallback PulseAudio `parec` | ebenso | ebenso |

### Kantenmodus (einstellbar)
- **nahtlos**: Maus läuft immer über die Kante auf den Nachbarrechner.
- **gesperrt**: Die Maus bleibt auf dem eigenen Rechner, die Kante wirkt wie ein normaler Bildschirmrand. Erst mit
  einer Freigabe-Taste geht es hinüber. Zwei Arten, einstellbar:
  - *halten*: nur solange die Taste gedrückt ist, ist die Kante offen,
  - *umschalten*: ein Druck öffnet die Kanten, ein weiterer sperrt sie wieder.
  Die Taste ist frei wählbar (noch festzulegen; Vorschlag: Rollen-Taste oder eine Maus-Seitentaste). Zurück auf den
  Platz-Rechner kommt man immer, auch im Sperrmodus.
- Umgesetzt über lan-mouse: seamwalk schaltet dessen Kanten (Clients) ein und aus. Die Anzeige zeigt ein Schloss,
  solange gesperrt ist; ein Klick dort wechselt zwischen nahtlos und gesperrt.

### Verbindung und Kopplung (so einfach wie bei Microsoft)
- **Finden**: Rechner im Heimnetz finden sich selbst per mDNS (Avahi, `_seamwalk._tcp`). Ohne mDNS: IP oder Name von
  Hand eingeben.
- **Koppeln**: `seamwalk koppeln` zeigt auf Rechner A einen kurzen Code (z. B. 6 Ziffern), auf Rechner B wählt man A
  aus der Liste und tippt den Code ein. Daraus wird per PAKE (Passwort-gestützter Schlüsseltausch, z. B. SPAKE2) ein
  sicherer Schlüssel; danach kennen sich beide dauerhaft über ihre Zertifikats-Fingerabdrücke. Der Code taugt nur für
  diese eine Kopplung und läuft nach zwei Minuten ab.
- **lan-mouse einrichten**: seamwalk trägt nach der Kopplung den Gegenrechner und dessen Fingerabdruck selbst in
  lan-mouse ein. Man fasst lan-mouse nie von Hand an.
- **Eigener Kanal**: Zwischenablage, Dateien, Diktat, Sperre und Status laufen über eine eigene TLS-Verbindung mit
  den gekoppelten Zertifikaten (gegenseitige Prüfung). Ein Port für seamwalk, einer für lan-mouse.
- **Netz-Modus** in der Einstellung: `lan` (Standard) oder `tailscale`. Im Tailscale-Modus kommen die Gegenstellen aus
  `tailscale status --json` statt mDNS, die Dienste lauschen nur auf der Tailnet-Adresse; Kopplung und Verschlüsselung
  bleiben gleich. Damit hängt nichts an Tailscale, es ist nur eine andere Art, die Rechner zu finden.
- **Firewall**: `seamwalk einrichten` erkennt ufw/firewalld und schlägt die passende Freigabe vor (im LAN nur fürs
  lokale Netz, im Tailscale-Modus nur auf `tailscale0`).

### Diktat (Herzstück)
Die Diktat-Taste kommt per lan-mouse auf dem gerade aktiven Rechner an; der weiß damit von selbst, dass der Text zu ihm
gehört. Dort ruft die Tastenbindung `seamwalk diktat toggle`:

1. **Aufnehmen** auf dem gewählten Mikro: `ziel` (Standard, Mikro des aktiven Rechners), `platz` (Mikro dort, wo man
   sitzt) oder ein fester Rechner. Liegt das Mikro auf dem Transkriptions-Rechner, nimmt der selbst auf; dann geht kein
   Ton durchs Netz.
2. **Transkribieren** auf dem Transkriptions-Rechner: Dienst `seamwalk diktat-server`, nur für gekoppelte Rechner. Backends
   austauschbar, „WAV rein, Text raus“:
   - **whisper.cpp** (MIT, Open Source) als Standard für das öffentliche Projekt,
   - **Superwhisper** als Adapter (`superwhisper transcribe FILE`) – das nutzen wir bei uns, ist aber proprietär und
     gehört deshalb nicht in den Standard.
3. **Einfügen** auf dem aktiven Rechner über den Text-Adapter (Rückfall: Zwischenablage + Strg+V).
4. **Rückfall**: Transkriptions-Rechner nicht erreichbar → lokales Diktat, mit Benachrichtigung.

Offener Unterpunkt für die große Planung: Superwhisper steht heute im Cloud-Modus; GPU-Transkription heißt
Offline-Modus auf rechner-a. Das berührt „Lokales Modell nur mit Freigabe“ und „GPU frei für ComfyUI“ – vor dem
Umschalten mit Lippi klären.

**Diktat-Tasten wandern mit** (Entscheidung `docs/entscheidungen/2026-11-30-diktat-tasten-wandern-mit.md`): Jeder
Rechner behält seine Diktat-Taste; seamwalk bindet auf jedem Rechner die Diktat-Tasten aller gekoppelten Rechner, so
dass die Taste des Platz-Rechners auch drüben greift.

### Zwischenablage
Jeder Rechner beobachtet seine Zwischenablage und schickt neue Inhalte (Text, Bilder, alle MIME-Typen) an die anderen.
Schleifenschutz über Hash, Größengrenze (z. B. 20 MB), nur an gekoppelte Rechner.

### Dateien
- Taste schickt die markierten Dateien über den eigenen Kanal an den Rechner, auf dem die Maus gerade ist; Empfänger
  legt sie nach `~/Downloads/seamwalk/`, mit Benachrichtigung. Ein Weg für LAN und Tailnet.
- Stufe 2: Datei im Dateimanager kopieren (Strg+C), drüben einfügen – die Zwischenablage erkennt `text/uri-list`, holt
  die Datei und legt den neuen Pfad ab. Ziehen über den Bildschirmrand bietet Wayland zwischen Rechnern nicht;
  Strg+C/Strg+V ist der Ersatz.

- **Einstieg an der Kante** (Befund der Erprobung 2026-11-30): Beim Betreten eines Rechners setzt seamwalk den
  Zeiger an die Kante, über die die Maus kam, auf gleicher relativer Höhe. lan-mouse lässt ihn sonst dort, wo er
  zuletzt stand. Hyprland: `hyprctl dispatch movecursor`; andere Desktops über Adapter.

### Anzeige
`seamwalk status --follow` liefert JSON (aktiver Rechner, Mikro-Modus). Daran hängen: ein Waybar-Modul (verbreitet),
ein Omarchy-Bar-Plugin (Skill `omarchy-plugins`) und Benachrichtigungen beim Wechsel. Klick schaltet den Mikro-Modus.

### Erweiterungen (nur was echten Nutzen hat)
- **Direkt springen**: Tastenkürzel je Rechner (z. B. Strg+Super+1/2/3) statt die Maus quer über 2× 4K zu ziehen.
- **Sperre gemeinsam**: Sperrt man den Platz-Rechner, sperren die anderen mit. Schließt sonst eine offene Lücke:
  der Laptop bliebe entsperrt, während man weg ist.

### Bei uns
Netz-Modus `tailscale` auf allen drei Rechnern (ufw auf rechner-a ist aktiv, Freigabe nur auf `tailscale0`); in der
Tailnet-ACL dürfen sich nur die drei Rechner auf den seamwalk-/lan-mouse-Ports erreichen.

## Schritte

1. **lan-mouse erproben**: Befunde `docs/berichte/2026-11-30-lan-mouse-quelltext.md`;
   nach Freigabe Paket installieren und auf rechner-a + rechner-b laufen lassen. Prüfen: Hyprland-Einfangen, AltGr/F19 lösen drüben die Bindung aus, Verzögerung
   im LAN und übers Tailnet, „wer ist aktiv“ abfragbar (Log/IPC/Socket), lan-mouse von außen einrichtbar (Konfig-Datei
   bzw. Fingerabdruck freigeben ohne GUI), Kanten per Befehl schnell genug ein-/ausschaltbar für den Halten-Modus
   (Ziel: unter 50 ms), Stand der Zwischenablage in 0.11.
2. **Projekt anlegen** nach A4 (README mit Stand, AGENTS.md, floorplan, privates Repo `lippistudio/seamwalk`, Lizenz
   GPL-3.0), Entscheidungen (lan-mouse als Kern, Go, Backends) in `docs/entscheidungen/`. Öffentlich erst später nach
   Secret-Prüfung und Lippis Ja.
3. **Grundgerüst**: Finden (mDNS + Tailscale), Kopplung per Code, eigener TLS-Kanal, lan-mouse automatisch
   einrichten, Kantenmodus (nahtlos / gesperrt mit halten oder umschalten), `seamwalk einrichten` (Firewall, Dienste).
4. **Diktat-Weg** (Server + Client, whisper.cpp- und Superwhisper-Backend), Tastenbindungen umhängen.
5. **Zwischenablage** → **Dateien** → **Anzeige** → **Springen** und **Sperre gemeinsam**.
6. **rechner-c** dazunehmen (nur User-Units, nichts am Brain).
7. Gerätespezifisches (Anordnung, Bindungen, ufw) in `inf/geraete/<host>/konfig/`; `pruefen.sh` der Geräte erweitern.
8. Vor einer Veröffentlichung: Test im reinen LAN ohne Tailscale und auf einem KDE- oder GNOME-Rechner (zwei VMs
   reichen).

## Prüfung

- `seamwalk pruefen` je Rechner: lan-mouse läuft, Gegenstellen gekoppelt und erreichbar, Ports nur dort offen, wo der
  Netz-Modus es verlangt, Diktat-Server antwortet (Test-WAV → erwarteter Text), Zwischenablage-Runde, Testdatei.
- Kantenmodus: gesperrt → Maus bleibt am Rand stehen; mit gehaltener Taste geht sie hinüber; Umschalten öffnet und
  sperrt; Rückweg zum Platz-Rechner klappt in jedem Modus.
- Kopplung: falscher Code wird abgelehnt, abgelaufener Code auch; ungekoppelter Rechner bekommt keine Verbindung.
- Von Hand: Maus über jeden Rand, Tastatur tippt drüben; AltGr auf rechner-b → Text erscheint auf rechner-b, transkribiert
  auf rechner-a (Log); Mikro-Modus umschalten; Transkriptions-Rechner aus → Rückfall greift; Sperre auf rechner-a sperrt
  rechner-b mit.
- Go-Tests für Adapter-Erkennung, Kopplung, Schleifenschutz, Protokoll.
