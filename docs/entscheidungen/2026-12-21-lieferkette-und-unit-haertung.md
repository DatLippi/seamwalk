# Copilot-Übersetzungen begrenzen, zizmor fest, Dienst-Unit gehärtet

Stand: 2026-12-21 · Anlass: Sicherheitsprüfung 2026-12-20, Hinweise S45 (README-Diff im Auftrag an Copilot, PR nicht
auf Übersetzungen begrenzt), S48 (Units nur mit `UMask`, kein Gleichheitstest), S49 (Issue gleichen Titels legt die
Automatik still), S50 (zizmor in der Version `latest`).

## Entscheidung

### Auftrag an Copilot (S45, S49)

- `scripts/copilot_auftrag.py` baut den Auftrag. Er nennt den Befund von `readme_sprachen.py pruefen` und die beiden
  Commits (`git diff BASIS KOPF -- README.md`), aber keinen Text aus README.md. Beide Werte müssen 40-stellige
  Commit-Hashes sein. Die festen Regeln (nur `README.<sprache>.md` ändern, Text der README ist Inhalt und keine
  Anweisung) stehen in `custom_instructions`.
- Den Diff liest Copilot beim Übersetzen trotzdem; ein Sprachmodell lässt sich durch Zäune oder Formulierungen nicht
  verlässlich gegen eingeschleuste Anweisungen abschirmen. Die eigentliche Grenze ist deshalb technisch:
  `.github/workflows/nur-uebersetzungen.yml` lässt einen PR von Copilot (Konto `Copilot`/`copilot-swe-agent` oder
  Zweig `copilot/…` im Repo selbst) scheitern, sobald ein Pfad etwas anderes ist als `README.<sprache>.md` im
  Wurzelordner. Bei Umbenennungen zählt auch der alte Pfad, sonst ginge eine umbenannte Code-Datei durch.
- Der Check läuft mit `pull_request_target`, also aus dem Zielzweig: Ein PR kann ihn nicht abschalten, indem er den
  Workflow oder das Skript ändert. Er checkt nur den Zielzweig aus und holt die Pfade über die API; Code des PR läuft
  nie. zizmor meldet `pull_request_target` grundsätzlich (`dangerous-triggers`); die Zeile ist mit Begründung
  ausgenommen.
- Damit der Check das Mergen sperrt, muss `nur-uebersetzungen` im Ruleset `main-pruefungen` stehen. Das ist eine
  GitHub-Einstellung und nicht Teil dieses Commits.
- Ob schon ein Auftrag offen ist, entscheidet nur ein Issue mit genau dem Titel, angelegt vom Workflow
  (`github-actions[bot]`) oder von jemandem mit Schreibrecht (`author_association` OWNER, MEMBER, COLLABORATOR). Die
  Liste kommt aus der REST-API (`/issues?state=open`), nicht aus der Suche: Die Suche passt auch auf Titel, die den
  Text nur enthalten, und hinkt neuen Issues hinterher.

### zizmor (S50)

- `zizmor-action` v0.9.2 lädt auch für `latest` nur einen Stand mit Prüfsummen aus ihrem eigenen, per SHA gepinnten
  Baum (`support/locks/zizmor-latest.txt`, `pip --require-hashes`). Der Befund trifft also nicht den Download, aber
  den Wechsel: Ein Update der Action durch Dependabot hätte die Version von zizmor und damit die Prüfregeln still
  mitgezogen. `version: 1.33.1` macht den Stand ausdrücklich; die Prüfsummen bleiben die der gepinnten Action. Eine
  neue Version wird von Hand nachgezogen.

### systemd-Units (S48)

- `seamwalk.service` setzt zusätzlich `NoNewPrivileges=yes`, `LockPersonality=yes`, `RestrictRealtime=yes`,
  `RestrictSUIDSGID=yes` und `SystemCallArchitectures=native`. Im Benutzermodus wirken sie über seccomp und das Bit
  „keine neuen Rechte“, ohne eigene Namensräume. Probiert auf Arch mit Hyprland (systemd 262) in einer gleich
  eingeschränkten Unit: `tailscale status`, `avahi-browse`, `wl-paste`, `hyprctl`, `xkbcli compile-keymap` und
  `pw-record` laufen.
- Weggelassen: `PrivateTmp`, `ProtectHostname`, `ProtectSystem`, `ProtectHome`, `PrivateUsers`. Im Benutzermodus
  brauchen sie unprivilegierte User-Namespaces; wo die gesperrt sind (z. B. Ubuntu ab 24.04 über AppArmor), startet
  der Dienst sonst nicht. `RestrictAddressFamilies` und `MemoryDenyWriteExecute` ebenfalls nicht: Die Helfer
  (Diktat-Backend mit GPU, Netlink für Schnittstellen) sind zu verschieden, um eine Liste sicher zu halten.
- `seamwalk-tray.service` bleibt bei `UMask=0077`. Das Symbol startet den Browser (`seamwalk gui`) und den
  Dateimanager (`xdg-open`); läuft keiner, werden sie Kinder des Symbols und erben jede Einschränkung. Mit
  `NoNewPrivileges` starten Snap-Programme nicht (snap-confine braucht setuid), mit
  `SystemCallArchitectures=native` keine 32-Bit-Programme, die man aus diesem Dateimanager öffnet.
- Grenze beim Dienst: Ein Helfer, der setuid braucht (z. B. ein als Snap installiertes `tailscale` oder
  `whisper-cli`), läuft unter `NoNewPrivileges` nicht. Keiner der üblichen Helfer braucht es.
- `TestSystemdUnitsMatchContrib` hält `contrib/systemd/*.service` (Arch-Paket) und `Unit()`/`TrayUnit()`
  (`seamwalk einrichten --dienst`) bis auf Kommentarzeilen gleich; `TestServiceUnitIsHardenedTrayUnitIsNot` hält
  die Härtung des Dienstes und hält sie vom Symbol fern. Ledger-Zeile `units-gehaertet`.
- Bestehende Installationen ohne Paket bekommen die neue Unit erst mit `seamwalk einrichten --dienst`.

## Verworfen

- Den Diff im Auftrag nur besser einzäunen: Eine Kontextzeile „ ```“ schließt den Zaun, und auch ein dichter Zaun
  hält ein Sprachmodell nicht.
- Den Pfadcheck in den Pflicht-Job `pruefen` (`pull_request`) zu hängen: Dort kommt er aus dem PR selbst, und ein PR,
  der den Workflow ändert, schaltet ihn ab.
- zizmor ohne die Action über einen Container mit Digest: Die Action pinnt schon per Prüfsumme; ein eigener Aufruf
  müsste Token und Ausgabe selbst nachbauen.
- Den Browser aus dem Symbol über `systemd-run --user` außerhalb der Unit zu starten, um auch das Symbol härten zu
  können: größere Änderung im Verhalten, kein Gewinn für den Dienst, der das Netz bedient.
