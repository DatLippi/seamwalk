# Echtlauf, erster Test (2026-12-08)

Zwei echte Rechner im Heimnetz (Rechner A und Rechner B, beide Hyprland), Dienste aus `a9e5685` per systemd-User-Unit.

**Eingerichtet:** ufw auf beiden Rechnern: `4243,4244/tcp` nur aus dem Heimnetz; alter `~/.config/seamwalk` auf dem Rechner B beiseite gelegt; Kopplung per Code (zuerst `--seite links`: Rechner B links vom Rechner A; auf Wunsch des Nutzers danach getauscht: Rechner A links von Rechner B, so liefen alle Proben unten); `seamwalk pruefen` grün bis auf whisper.cpp (nicht installiert).

**Gemessen (Hyprland, 2 echte Rechner):**
- (Erste Anordnung, B links von A:) Zeiger an die linke Kante des Rechner As gesetzt → auf dem Rechner B erscheint er nach rund 0,1 s an der rechten Kante bei gleicher Höhe (50 %) und bleibt dort; auf dem Rechner A bleibt er am Rand festgehalten.
- Eine echte Mausbewegung des Nutzers während des Besuchs führte zum sofortigen Rücksprung (Wächterstreifen auf dem Empfänger): erwartetes Verhalten.
- Neustart des Dienstes während eines Besuchs gab den Zeiger sofort zurück.

**Von Hand bestätigt (Nutzer, 2026-12-08, Anordnung rechner-a links von rechner-b):** Hinüberfahren, Zurückfahren, Notbremse (Pause), Tippen (mit Umlauten und Shift), Scrollen, Klicken und Ziehen, Zwischenablage in beide Richtungen.

**Vom Agenten geprüft:** Dateien in beide Richtungen (`senden`, 25 und 8 Byte, 24 und 32 ms); Kantenmodi halten (gedrückt offen, losgelassen zu) und umschalten (wechseln öffnet und schließt), zurück auf nahtlos. Ein Besuch beendet eine gehaltene Taste absichtlich; ein Test, der genau dabei lief, zeigte „zu“.

**Nicht geprüft:** Tippen und Scrollen mit anderen Tastaturbelegungen (AltGr), Neustart des Empfängers bei Besuch, mehrere Monitore, Sperrbildschirm, Diktat.

## Nachlauf mit dem Stand nach Judge-Runde 2 (2026-12-08, Agent, beide Rechner, ein Monitor je Rechner)

Neue Binary (HEAD nach `2a63213`, mit Notbremse-Schalter) auf beiden Rechnern, Dienste neu gestartet.
- Zeiger in den Randstreifen von A gesetzt → `Zeiger zu rechner-b (rechts, 50 %)`; auf B erscheint er am linken Rand
  des einzigen Monitors (logische Größe 2400 × 1350 bei Skalierung 1,6, Layout-Ursprung negativ): Streifen und Eintritt
  mit der xdg-output-Lage stimmen.
- **Dreimal Esc** (über `wtype` auf A eingespielt, kommt als Tastendruck am Streifen an): `Besuch bei rechner-b beendet:
  Notbremse (dreimal Esc)`; `status` zeigt wieder „hier“. Die ersten beiden Esc gehen noch hinüber.
- SUPER+Return während des Besuchs: weder auf A noch auf B öffnete sich ein Terminal. Die Probe ist **nicht
  aussagekräftig**: Die echte Maus des Nutzers beendete zwischendurch den Besuch (Wächterstreifen). Ob der
  Inhibitor die Kürzel für den Streifen sicher unterdrückt, bleibt eine Handprobe (O291).
- Nicht geprüft: WLAN-Aussetzer, Mehrmonitor-Aufbau (O294).
