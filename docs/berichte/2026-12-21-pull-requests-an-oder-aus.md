# Pull Requests in datlippi/seamwalk: an oder aus

Stand: 2026-12-21 · Anlass: O857 (Release-PR 0.5.0 mergen)

## Befund

- `gh api repos/DatLippi/seamwalk` meldet `has_pull_requests: false`. Pull Requests sind im Repo abgeschaltet.
- Abgeschaltet wurde nach 2026-12-21 01:45 UTC: Um 01:44 wurde #26 noch gemergt, um 01:45 hat release-please den
  Release-PR #25 (0.5.0) noch aktualisiert („Found existing pull request … Skipping creating a new pull request“).
- Wer es abgeschaltet hat, steht nirgends: weder in `docs/`, `plan/` noch in den Sitzungen. Bei einem Nutzer-Repo
  gibt es kein Audit-Log, das es zeigt.
- Jeder Zugriff auf PRs liefert jetzt 404 bzw. „Pull requests are disabled for this repository“, auch auf #25.

## Was sich unterscheidet

| | PRs an (Zustand bis 2026-12-21) | PRs aus (jetzt) |
|---|---|---|
| Änderungen nach `main` | über PR mit grünen Prüfungen `pruefen`, `secrets`, `workflows` (Ruleset `main-pruefungen`, nur Squash) | kein Weg: `main-pruefungen` verlangt einen PR und hat keine Ausnahme (`bypass_actors` ist leer), ein direkter Push wird damit abgewiesen |
| Release (release-please) | Release-PR #25 mergen → Tag v0.5.0, GitHub-Release, Binärdateien | release-please aktualisiert den Zweig `release-please--branches--main` weiter, der PR ist aber unsichtbar und nicht mergebar; Version bleibt 0.4.0 |
| README-Übersetzungen | `readme-uebersetzen.yml` öffnet ein Issue, Copilot antwortet mit einem PR, `nur-uebersetzungen.yml` prüft ihn | das Issue entsteht weiter, Copilot kann keinen PR öffnen; die Übersetzungen veralten |
| Dependabot | Update-PRs für Actions und Go-Module (wöchentlich, gebündelt) | keine Update-PRs; Sicherheitsupdates bleiben liegen |
| Beiträge von außen | jeder kann einen PR öffnen; CI läuft für Fremd-PRs erst nach Freigabe, mergen kann nur Lippi | niemand kann einen PR öffnen; Beiträge gehen nur noch als Issue |
| Angriffsfläche | `nur-uebersetzungen.yml` läuft mit `pull_request_target` (prüft nur den Zielzweig, Pfade über die API) | dieser Auslöser feuert nicht mehr |
| Doku | AGENTS.md, README beschreiben den PR-Weg | AGENTS.md und die Release-Beschreibung stimmen nicht mehr |

## Einschätzung

Mit abgeschalteten PRs ist `main` eingefroren: Weder Releases noch Fixes noch Dependabot kommen hinein, solange
der Ruleset `main-pruefungen` einen PR verlangt. Wer Fremd-PRs vermeiden will, erreicht das mit weniger Schaden über
eine Beschränkung, wer PRs öffnen darf (Settings → General → Pull Requests; ob GitHub sie für dieses Repo anbietet,
ist ungeprüft), oder lässt es beim heutigen Schutz (Fremd-CI braucht Freigabe, mergen kann nur Lippi).

Empfehlung: PRs wieder einschalten (`gh api -X PATCH repos/DatLippi/seamwalk -F has_pull_requests=true`), dann
#25 prüfen und mergen. Soll es aus bleiben, braucht `main-pruefungen` eine Ausnahme für Lippi, und release-please,
Dependabot und die Übersetzungen müssen anders laufen.

## Ergebnis

Lippi hatte PRs abgeschaltet, um Fremd-PRs zu verhindern. Seit 2026-12-21 gilt stattdessen
`has_pull_requests: true`, `pull_request_creation_policy: collaborators_only` (Settings → General → Features →
Pull requests → „Collaborators only“): Alle sehen PRs, öffnen dürfen nur Mitwirkende mit Schreibrecht. #25 ist
gemergt, v0.5.0 veröffentlicht. Offen: ob Dependabot und der Copilot-Übersetzer unter dieser Einstellung PRs öffnen
dürfen, zeigt ihr nächster Lauf.
