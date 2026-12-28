# Pull requests in datlippi/seamwalk: on or off

Status: 2026-12-21 · occasion: O857 (merge release PR 0.5.0)

## Finding

- `gh api repos/DatLippi/seamwalk` reports `has_pull_requests: false`. Pull requests are switched off in the repo.
- It was switched off after 2026-12-21 01:45 UTC: at 01:44 #26 was still merged, at 01:45 release-please still updated
  the release PR #25 (0.5.0) ("Found existing pull request … Skipping creating a new pull request").
- Who switched it off is written nowhere: not in `docs/`, `plan/`, nor in the sessions. A user repo has no audit log
  that would show it.
- Every access to PRs now returns 404 or "Pull requests are disabled for this repository", #25 included.

## What differs

| | PRs on (state until 2026-12-21) | PRs off (now) |
|---|---|---|
| Changes to `main` | through a PR with green checks `check`, `secrets`, `workflows` (ruleset `main-pruefungen`, squash only) | no way: `main-pruefungen` requires a PR and has no exception (`bypass_actors` is empty), so a direct push is refused |
| Release (release-please) | merge release PR #25 → tag v0.5.0, GitHub release, binaries | release-please keeps updating the branch `release-please--branches--main`, but the PR is invisible and cannot be merged; version stays 0.4.0 |
| README translations | `readme-translate.yml` opens an issue, Copilot answers with a PR, `translations-only.yml` checks it | the issue is still created, Copilot cannot open a PR; the translations go stale |
| Dependabot | update PRs for Actions and Go modules (weekly, bundled) | no update PRs; security updates stay put |
| Contributions from outside | anyone can open a PR; CI for foreign PRs runs only after approval, only Lippi can merge | nobody can open a PR; contributions go only as an issue |
| Attack surface | `translations-only.yml` runs with `pull_request_target` (checks only the target branch, paths through the API) | this trigger no longer fires |
| Docs | AGENTS.md and README describe the PR way | AGENTS.md and the release description are no longer right |

## Assessment

With PRs switched off, `main` is frozen: neither releases nor fixes nor Dependabot get in, as long as the ruleset
`main-pruefungen` requires a PR. Whoever wants to avoid foreign PRs can do it with less damage by a restriction on who
may open PRs (Settings → General → Pull Requests; whether GitHub offers it for this repo is unchecked), or leave it at
today's protection (foreign CI needs approval, only Lippi can merge).

Recommendation: switch PRs back on (`gh api -X PATCH repos/DatLippi/seamwalk -F has_pull_requests=true`), then
#25 is checked and merged. If it should stay off, `main-pruefungen` needs an exception for Lippi, and release-please, Dependabot
and the translations have to run differently.

## Result

Lippi had switched PRs off to prevent foreign PRs. Since 2026-12-21, `has_pull_requests: true` and
`pull_request_creation_policy: collaborators_only` apply instead (Settings → General → Features → Pull requests →
"Collaborators only"): everyone sees PRs, only contributors with write access may open them. #25 is merged, v0.5.0
published. Open: whether Dependabot and the Copilot translator may open PRs under this setting will show in their next
run.
