# Diktat-Tasten wandern mit der Maus

- **Datum:** 2026-11-30
- **Was:** Jeder Rechner behält seine eigene Diktat-Taste. Steuert man einen Rechner von einem anderen aus, gilt dort
  die Diktat-Taste des Rechners, an dem man sitzt (dessen Maus und Tastatur man in der Hand hat). Umgesetzt so:
  seamwalk tauscht beim Koppeln die Diktat-Tasten aus und bindet auf jedem Rechner alle Diktat-Tasten der gekoppelten
  Rechner an `seamwalk diktat toggle`. Maustasten (z. B. Seitentasten) und Tastaturtasten kommen über lan-mouse an und
  lösen drüben dieselbe Bindung aus.
- **Warum:** Lippi hat beim Arbeiten am Laptop vom Desktop aus die Desktop-Maus in der Hand; die Diktat-Taste muss
  dort liegen, wo die Hand ist, nicht am Gerät, das gerade bedient wird.
- **Verworfen:** Eine gemeinsame Standard-Taste für alle Rechner – passt nicht zu Geräten mit eigener Belegung.
  Die Taste auf dem Platz-Rechner abfangen – während lan-mouse einfängt, sieht der Platz-Rechner die Tasten nicht.
- **Bekannt:** Liegt eine Diktat-Taste auf AltGr, braucht der Zielrechner die AltGr-Korrektur in lan-mouse (Bericht
  `docs/berichte/2026-11-30-lan-mouse-erprobung.md`), sonst fehlen dort `@`, `€`, `{`.
