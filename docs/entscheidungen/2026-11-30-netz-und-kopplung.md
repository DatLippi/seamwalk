# Heimnetz als Standard, Tailscale als Netz-Modus, Kopplung per Code

- **Datum:** 2026-11-30
- **Was:** Rechner finden sich per mDNS im Heimnetz und koppeln sich per kurzem Code (PAKE, z. B. SPAKE2); danach
  laufen alle seamwalk-Daten über TLS mit den gekoppelten Zertifikaten. Netz-Modus `tailscale` holt die Gegenstellen
  aus `tailscale status --json` und lauscht nur auf der Tailnet-Adresse; Kopplung und Verschlüsselung bleiben gleich.
- **Warum:** seamwalk soll für alle nutzbar sein, so einfach wie Mouse without Borders, und nicht an einem VPN hängen.
  Ein Transportweg für Zwischenablage, Dateien und Diktat hält den Code klein.
- **Verworfen:** Taildrop für Dateien und `tailscale whois` für die Zugangsprüfung – gingen nur im Tailnet.
