# lan-mouse 0.11 im Echtbetrieb: rechner-a ↔ rechner-b

- **Datum:** 2026-11-30
- **Aufbau:** Arch-Paket `lan-mouse` 0.11.0-1 auf rechner-a und rechner-b (Omarchy/Hyprland), je als
  systemd-User-Dienst `lan-mouse daemon` (vorübergehend, `lan-mouse-test`). Heimnetz 192.0.2.0/24, Port 4242/udp
  in ufw nur für dieses Netz geöffnet. rechner-b steht links vom Desktop.
- **Einrichtung ohne GUI:** Fingerabdruck = SHA-256 über das DER-Zertifikat aus `~/.config/lan-mouse/lan-mouse.pem`,
  hex mit Doppelpunkten (`openssl x509 -outform der | sha256sum`). Danach `lan-mouse cli authorize-key`,
  `add-client --hostname --ips --port`, `set-position`, `activate` – alles per Befehl, keine GUI nötig.
- **Backends (selbst gewählt):** Eingabe-Nachbildung `wlroots`, Einfangen `input-capture-portal` auf beiden Rechnern,
  ohne Freigabe-Dialog.

## Ergebnisse

| Prüfung | Ergebnis |
|---|---|
| Maus über die Kante, beide Richtungen | sauber |
| Tippen drüben inkl. Umlaute | geht |
| `@` (AltGr+Q) drüben | löst zugleich das Diktat auf rechner-b aus – liegt an der Bindung auf rechner-b `ISO_Level3_Shift` (non_consuming, beim Drücken), nicht an lan-mouse |
| F19 (Mikro-Seitentaste) | nicht prüfbar: die Tasten sind nur auf rechner-c eingerichtet, F19 geht auf rechner-b auch lokal nicht |
| Notausgang Strg+Shift+Super+Alt (links) | geht |
| Kante aus/an per `lan-mouse cli` | rund 49 ms je Schaltvorgang, Prozessstart der CLI eingerechnet; direkt über den Socket schneller |

## Befund: Zeiger springt beim Betreten

Kommt die Maus vom Nachbarn herüber, erscheint der Zeiger dort, wo er auf diesem Rechner zuletzt stand (oft mitten auf
dem Bildschirm), statt an der Kante, über die man kam. lan-mouse überträgt nur relative Bewegung und setzt den Zeiger
beim Betreten nicht. Das fühlt sich falsch an.

Folge für seamwalk: Baustein **Einstieg an der Kante** – beim Betreten setzt seamwalk auf dem Zielrechner den Zeiger an
die passende Kante, auf gleicher relativer Höhe (Hyprland `hyprctl dispatch movecursor`, sonst Adapter je Desktop).
Lösen ließe es sich auch in lan-mouse selbst; dann als Beitrag an das Projekt.

## Befund: AltGr kommt drüben als Alt an

Lokal liefert AltGr+Q auf beiden Rechnern Diktat-Start **und** `@` (die Bindung ist `non_consuming`). Vom Nachbarn
aus startet nur das Diktat, das `@` fehlt. Ursache in lan-mouse (`input-emulation/src/wlroots.rs`,
`update_by_key_event`): Die rechte Alt-Taste wird als `Mod1` (normales Alt) gemeldet statt als `Mod5` (AltGr/Level3).
Der Tastencode kommt richtig an (darum feuert die Bindung), nur die Modifier-Maske stimmt nicht – also landet Alt+Q
statt AltGr+Q. Upstream bekannt als Issue #408 („alt gr not applied“, offen), auch auf `main` (69958c6) noch so.

Folge: Korrektur als Beitrag an lan-mouse (Modifier-Maske aus dem xkb-Zustand des Empfängers statt fester Zuordnung).
Bis dahin funktionieren AltGr-Zeichen nur auf dem Rechner, an dem die Tastatur hängt.

## Urteil

Kernfrage im Wesentlichen ja: lan-mouse trägt Maus und Tastatur unter Hyprland zuverlässig und ist vollständig ohne
GUI einrichtbar. Offen bleiben F19 (nach Einrichtung der Tasten) und die Messung über das Tailnet.
