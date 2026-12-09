Status: in Arbeit – Schritte 1, 2, 3 und 6 fertig (2026-12-08), Schritt 4 kopflos fertig (2026-12-09); Schritt 5 offen

# Plan: eigener Eingabekern

Entscheidung: `docs/entscheidungen/2026-12-08-eigener-eingabekern.md`. Vorlage: Spike unter
`work/2026-12-08-seamwalk-spike/` (nur lokal).

1. **(fertig)** **Schnittstelle und Hyprland-Adapter.** `internal/input` (Capture/Emulate, Fake für Tests), `internal/input/wayland`
   mit den erzeugten Protokollen, Randstreifen, Sperre, Tasten, Modifier, Scroll, Eintritt, Rückweg.
2. **(fertig)** **Kanal.** `internal/wire` (Rahmen), `channel.Client.Stream`/`Server.HandleStream`. Ereignisse als Rahmen über `internal/channel` (mTLS); Eintritt `E` und Rückweg `B` als Nachrichten.
3. **(fertig)** **Kantenlogik in den Kern.** `internal/visit.Controller`. Modi nahtlos/halten/umschalten über die Streifen; `edgeAllowed`,
   `ApplyEdge` und das Schalten des Nachbar-Clients entfallen (`activeSeq` bleibt für Rechner ohne direkte Kopplung). „Wer hat die Maus“ hat einen Besitzer.
4. **(fertig, kopflos)** **Spike-Reste.** Mehrere Monitore (Streifen je Ausgabe, Virtual-Pointer je Ausgabe), Esc-Verlust, Tastenwiederholung,
   AltGr bei verschiedenen Belegungen, Sperrbildschirm, Neuaufnahme der Sperre.
   Bericht `docs/berichte/2026-12-09-spike-reste.md`; an echter Hardware bestätigt Schritt 5.
5. **Echtlauf** auf zwei Rechnern (Ports in der ufw am eigenen Kanal freigeben), danach `/100x-grind`.
6. **(fertig)** **Aufräumen.** lan-mouse aus `PKGBUILD`, Unit, README, Doku und Code entfernt; `internal/lanmouse` gelöscht.

Später, außerhalb dieses Plans: GUI (lokale Weboberfläche), Portal-Adapter für GNOME/KDE, X11.
