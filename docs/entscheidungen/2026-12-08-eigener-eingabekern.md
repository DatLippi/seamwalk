# Entscheidung: eigener Eingabekern statt lan-mouse

Datum 2026-12-08. Status: beschlossen von Lippi (Richtung), Umsetzung läuft.

## Was

seamwalk fängt Maus und Tastatur selbst ab und spielt sie selbst ein. Auf Hyprland/wlroots geschieht das über
Wayland-Protokolle (Layer-Shell, Pointer-Constraints, Relative-Pointer, Virtual-Pointer, Virtual-Keyboard) in
reinem Go. lan-mouse ist keine Abhängigkeit mehr und wird nicht installiert.

## Warum

- Die Kantensperre (`halten`, `umschalten`) war nur als Hack über das Aktiv-Flag des Nachbar-Clients in lan-mouse
  möglich. Zwölf Judge-Runden fanden immer neue Randfälle, weil „wer hat die Maus" an zwei Orten lebte.
- Mouse Without Borders ist ein Prozess, der Erfassen, Kantenlogik, Sperre und Zwischenablage besitzt. Das ist das Vorbild.
- Der Spike (`work/2026-12-08-seamwalk-spike/ERGEBNIS.md`) belegt: Maus, Tasten, Modifier, Scroll, Eintritt und
  Rückweg laufen zwischen zwei echten Rechnern in Go, ohne C.

## Folgen

- Schnittstelle `internal/input` mit `Capture` und `Emulate`; Adapter je Desktop (Hyprland/wlroots zuerst; GNOME/KDE
  über Portale, X11 über XInput2/XTest später).
- Die Kantenlogik gehört dem Kern: `halten` heißt, den Randstreifen nicht anzulegen.
- Das Zeilenprotokoll des Spikes wird ein Rahmenformat über den vorhandenen mTLS-Kanal.
- Der lan-mouse-Adapter bleibt als schlafender Code, nicht im Paket, nicht installiert; er kommt nur zurück, wenn
  Lippi ihn für einen Desktop ausdrücklich will (dann als Häkchen in den Einstellungen).

## Verworfene Alternativen

- lan-mouse behalten und `lock/unlock` upstream beitragen: Wartezeit, Fremdcode auf dem Rechner, gegen Lippis Wunsch.
- Deskflow/Input Leap: eigene Kopplung, kein Bezug zu unserem Kanal.
