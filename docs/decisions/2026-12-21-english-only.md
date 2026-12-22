# English everywhere (0.7.0)

As of: 2026-12-21 · Occasion: seamwalk has been public since 2026-12-08 (v0.1.0), but up to 0.6.0 the program spoke
German: commands, messages, the interface, the keys and values in `config.json` and `peers.json`, the protocol between
machines, the tests, scripts and docs. The README was already English and said so ("The program itself speaks
German"). The owner decided to make seamwalk English throughout and release it as 0.7.0.

## Decision

- **Everything is English:** code, comments, commands and flags (`seamwalk pair`, `--side`, `daemon`, `setup`,
  `check`, `demo` …), output, the interface and tray, the config and peers files, the protocol (request kinds, meta
  keys, values `yes`/`no`), the control socket, tests, scripts, workflows, the ledger and the docs. The words are fixed
  in one glossary for the rework (machine, neighbor, seat, edge, away, map …), so the same thing has the same name
  everywhere.
- **0.7.0 is a breaking release:** 0.6 and 0.7 machines cannot work together. The protocol carries a new version
  ("seamwalk/3" in CPace's CI and associated data, meta `proto=3` in every ping), so a mixed pair fails with a clear
  message instead of half working.
- **Settings are migrated, not lost:** `internal/legacy` rewrites the 0.6 `config.json` and `peers.json` once, before
  any command reads them, keeps each original as `*.v0.6`, renames `karte.json` to `map.json` and removes the old <!-- german-ok: old 0.6 file name -->
  lock files (a symlinked `config.json` or `peers.json` is rewritten at its target, the backup lies next to the
  target, and the link stays). Pairings stay valid. The service removes the 0.6 cache folders of recordings and uploads
  at start. While a 0.6 service still runs (its old control socket answers), commands refuse to
  migrate and ask for one restart of the service, because that service would write the old format again.
- **Old command names keep working for one minor version:** `cmd/seamwalk/renamed.go` translates the 0.6 commands,
  flags and argument values (a value only where the command expects one, so a machine named `links` keeps its name)
  and prints a note on stderr, so installed units, hypridle's `lock_cmd`, Waybar modules and
  key bindings do not break on the day of the update. `seamwalk check` names a unit that still calls the old daemon
  name. 0.8.0 removes `renamed.go`, `upgrade.go` and `internal/legacy` together.
- **Old peers are named:** a 0.7 machine recognizes a 0.6 answer (German header fields) and shows that neighbor as
  "runs seamwalk 0.6 or older – update it"; a 0.6 request gets an answer in its own header format that names the newer
  version; pairing with a 0.6 machine fails with the same hint and counts no failed guess. Ledger row `old-peer-named`.
- **German docs stay as an archive:** `docs/plans/`, `docs/decisions/` and `docs/reports/` are the English main
  variants (full translations with today's names); the German originals in `docs/plaene/`, `docs/entscheidungen/` and
  `docs/berichte/` stay untouched and are no longer updated. New docs are English only. `README.de.md` stays the
  German translation of the README, next to Spanish and Brazilian Portuguese.
- **A check keeps it that way:** `scripts/check_english.py`, run by `./check.sh` and therefore by CI, reports German
  left in tracked files; places that are German on purpose are on its allowlist, a single line can carry the marker
  `german-ok`.
- The required CI check is now called `check` (was `pruefen`); the ruleset `main-pruefungen` must be changed with the <!-- german-ok: GitHub ruleset name and old job name -->
  merge (`.100x/ruleset-change.txt`).

## Why

- seamwalk is a public project for everyone who runs Linux on several machines. A German program in a public repo
  shuts out most of the people who could use it, report bugs or contribute, and the README had to apologize for it.
- One language in code, interface and docs means one name per thing: a German command next to an English
  identifier and an English README made every change a translation exercise and let names drift apart.
- The break is cheapest now: before 1.0, with few installations, and with release-please's `bump-minor-pre-major` a
  breaking change becomes 0.7.0, not 1.0.0. Migration, aliases and the old-peer message keep the cost for existing
  users at one update on every machine and one service restart.

## Rejected

- **Keep German:** the program would stay unusable for most of its possible audience, and the public README would keep
  saying so.
- **Bilingual now (i18n with German and English message catalogs):** doubles every message, every test of output and
  every doc, for a small project with one maintainer. The program is English now; translations of the interface can
  come later if people ask for them, on top of English as the source.
- **Keep the German config keys forever (English program, German files):** every reader of `config.json` and
  `peers.json` would meet two languages, and the docs would have to explain German keys to everyone. A one-time
  migration with a kept backup costs less than carrying the old names for good.
