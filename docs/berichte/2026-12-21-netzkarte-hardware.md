# Netzkarte auf echter Hardware (O830)

Stand: 2026-12-21 · drei Rechner (Desktop als Platz-Rechner, zwei Laptops), alle Hyprland, Heimnetz, seamwalk 0.5.0
aus `main` (mit dem Fix für O831). Bedient wurde die Übersicht auf dem Desktop; geprüft wurde nach jedem Schritt mit
`seamwalk nachbarn` auf allen drei Rechnern und in den Dienstprotokollen.

| Schritt | Ergebnis |
|---|---|
| Übersicht zeigt das ganze Netz (Reihe aus drei Rechnern, alle online) | ✓ |
| Ziehen: Laptop unter den Desktop | ✓ Karte bleibt, alle drei Dienste sehen die neue Anordnung; Maus unten hinüber und oben zurück |
| Tausch der beiden Laptops | ✓ (06:32:08), danach von Hand wieder zur Reihe zurückgezogen, ebenfalls ✓ |
| Abseits: Laptop ohne Berührung abgelegt | ✓ alle Übergänge zu ihm zu, keine Maus mehr hinüber |
| Ausgeschalteter Rechner (Dienst gestoppt), daneben gezogen | ✗ roter Fehler „… ist von … aus nicht erreichbar“ neben einem gelben Hinweis; der erreichbare Nachbar hatte den Auftrag trotzdem eingetragen. Behoben (unten) |
| Nach dem Wiedereinschalten | ✓ gleiche Anordnung auf allen drei Rechnern, Maus wieder normal nutzbar |

## Befunde

1. **Roter Fehler bei ausgeschaltetem erstem Ende.** `runOp` schickt einen Auftrag zuerst an Ende A, bei einem Fehler
   an Ende B. Trug B ihn ein und meldete „nicht erreicht“ (A aus), wertete `runOp` das nicht als Hinweis, sondern gab
   den ersten Fehler zurück. Der bestehende Test traf nur den Fall, in dem A erreichbar ist. Fix: `runOp` nimmt den
   Hinweis von B; Test `TestOrderWhoseFirstEndIsOffSaysSo`, Ledger `netzauftrag`.
2. **Zwischenschritt „abseits“ bei jedem Zug.** Ein Zug, der zwei Rechner nebeneinander stellt, lief jedes Mal über
   „erst abseits, dann die Seite“. Grund: Auch ein abseits stehender Nachbar belegt in `trust.sideFree` seine Kante, und
   `ApplyLayout` löst die vermeintliche Blockade mit dem Zwischenschritt, der für einen echten Tausch gedacht ist
   (Entscheidung Netzkarte, Zeile 33). Das Ergebnis stimmt; der Umweg kostet einen zweiten Auftrag. Offener Punkt.
3. Nicht geprüft: der Seitenabgleich nach dem Wiedereinschalten ohne neuen Zug (während der ausgeschaltete Rechner
   wieder hochkam, wurde erneut gezogen). Das deckt `TestAwayDriftIsAdoptedWhenNewer` ab.
