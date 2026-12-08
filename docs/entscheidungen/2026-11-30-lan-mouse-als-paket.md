# lan-mouse kommt als Paket-Abhängigkeit

> Abgelöst am 2026-12-08 durch `docs/entscheidungen/2026-12-08-eigener-eingabekern.md`: seamwalk trägt Maus und Tastatur selbst.

- **Datum:** 2026-11-30
- **Was:** seamwalk liefert lan-mouse nicht selbst mit, sondern nennt es als Abhängigkeit. Wer seamwalk installiert,
  bekommt lan-mouse von der Paketverwaltung dazu (Arch: `extra/lan-mouse`). Wo es kein Paket gibt, baut
  `seamwalk einrichten` es aus dem Quelltext.
- **Warum:** So ist es unter Linux üblich: Sicherheits-Updates von lan-mouse kommen über das normale System-Update,
  Distributionen nehmen Pakete ohne mitgeschleppten Fremdcode eher auf, und wir pflegen keine eigene Kopie. Wer seamwalk
  installiert, tippt trotzdem nur einen Befehl. lan-mouse wird nicht verändert; Verbesserungen gehen als Beitrag an das
  lan-mouse-Projekt (Lippi, 2026-11-30).
- **Verworfen:** lan-mouse als `third_party/lan-mouse` (git subtree) im Repo – am 2026-11-30 kurz so umgesetzt und
  zurückgenommen: eigene Kopie, die wir dauerhaft nachziehen müssten.
