Status: done – audit 2026-12-20 finished, all 9 medium findings fixed (report docs/reports/2026-12-20-security-audit.md); the rest is on the open-items list (O817, O818, O819)

Status: open – plan is ready, waiting for Lippi's approval for the run with parallel agents

As of: 2026-12-20 · target state `5206eeb` (v0.3.2)

## Why now

The last review (`docs/reports/2026-12-09-security-review.md`) ran on 2026-12-09 at `2a96d64` in profile `quick`.
Since then 22 commits with about 7,500 new lines have come in, among them exactly the parts that read data from outside
or grant rights:

- Keymap over the wire (`wire/keymap.go`, gzip, frame kinds 9/10), which the receiver hands to its compositor
- GUI access with ticket and session instead of a cookie, uploading files through the interface
- Confirmation in the pairing (third HKDF key, receipt byte), side check while pairing
- Across-a-corner layout, edge mode per neighbor, reconciliation of the sides over the ping (`noteSideDrift`)
- Splitting `node.go` into nine files, identity under a file lock, trust list under `flock`

This time the audit runs **deep instead of quick**: every attack surface gets a reviewer of its own, every finding an
independent counter-reviewer and a runnable proof.

## Threat model

| Attacker | Can | Must never |
|---|---|---|
| **F – Foreign machine on the network** (unpaired, same LAN or tailnet) | open connections, forge mDNS, start pairing attempts | get any request through, send input, cripple the service (beyond `MaxPendingPerHost`), guess the pairing code |
| **N – Paired neighbor, malicious or taken over** | what the protocol allows it: visit, files, clipboard, ping meta | more than that: type without a visit, files outside the target folder, the microphone without `lend_mic`, move the layout of other neighbors, attack the compositor through a keymap, exhaust the machine with memory/disk/CPU |
| **E – Unpaired ex-neighbor** | keep old key and old connections | still cause anything after unpairing |
| **O – Other account on the same machine** | `/proc`, `/tmp`, abstract sockets, 127.0.0.1 ports | read or use GUI key, session, control socket, recordings, received files, `key.pem` |
| **W – Web page in the user's browser** | requests to 127.0.0.1, DNS rebinding, pop-ups | operate the interface, read status, upload files |
| **C – Supply chain** | Go modules, Actions, release-please PAT, Copilot translation PRs, PKGBUILD | get code into a release without check and review taking hold |

Assets in order: keyboard input (passwords), clipboard, controlling the machine through input, files, microphone,
identity (`key.pem`), GUI key, availability.

Out of scope: bugs in the compositor itself (only report them if seamwalk triggers them), Superwhisper, real hardware
(checklist O385 stays separate), physical access.

## Procedure

Run as a workflow (Lippi explicitly asked for parallel agents on 2026-12-20). About **20 agents**:
1 reconnaissance, 9 reviewers, up to 9 counter-reviewers, 1 report. That is above the usual size of 10; whoever wants it
smaller merges areas 7 and 9 with others (then 15).

### Phase 0 – Preparation (me, without agents)

1. `git fetch`, record state `5206eeb`; working folder `work/2026-12-20-audit/` (gitignored).
2. Sandbox as last time: `bwrap` without network, empty environment, repo read-only, own `GOCACHE`/`HOME`.
   Every proof runs in it.
3. Baseline of the tools, all open source, outputs to `work/2026-12-20-audit/tools/`:
   `govulncheck ./...`, `osv-scanner --lockfile go.mod`, `gosec ./...`, `staticcheck ./...`, `semgrep --config p/golang`,
   `go test -race ./...`, `zizmor .github/workflows`, `gitleaks git .`. The findings go to the reviewers as hints,
   not unchecked into the report.
4. Rules and finding schema from `pruefstand/security-audit-skill` (profile `deep`, `report-schema.json`,
   `validate-findings.cjs`, coverage list `validate-coverage-ledger.cjs`).

### Phase 1 – Reconnaissance (1 agent)

Map of all entry points with file and function: every network handler (`channel.serveConn`, all request kinds in `node/`),
every frame type in `wire`, every GUI route in `gui.Handler()`, every command on the control socket, every `exec.Command`,
every file that is written or read (with permissions), every place with foreign text. Result:
`work/2026-12-20-audit/map.md`, which all reviewers get as a starting point. Reviewers may add to the map.

### Phase 2 – Review (9 agents in parallel)

Every reviewer gets: threat model, map, tool hints for its area, the old report (so it does not report what was fixed,
but checks whether the fix still holds), the pitfalls from `AGENTS.md`. It delivers findings in the schema with location,
attacker (F/N/E/O/W/C), impact and a proof draft.

| # | Area | Files | Guiding questions |
|---|---|---|---|
| 1 | **Channel and identity** | `internal/channel`, `identity`, `trust` | TLS configuration (1.3 only, no resumption with a foreign ticket, checking the fingerprint in `VerifyPeerCertificate`/`VerifyConnection` instead of `InsecureSkipVerify` alone). Deadline up to the header, limits `MaxPending*` with IPv6 and Tailscale addresses. `trackIfTrusted`/`DropPeer` without a gap. Permissions and atomicity of `key.pem`, `peers.json`, lock files; symlinks in the settings folder |
| 2 | **Pairing** | `internal/pairing`, `cmd/seamwalk/pair.go` | CPace bound correctly (both fingerprints and roles in CI/AD, otherwise man in the middle despite the code). `filippo.io/cpace` of 2021 against today's draft. Guessing the 6-digit code: lock after three failed attempts per code or per run, new code afterwards, race of two attempts. Key separation in HKDF, one key per message, replay, abort after half a protocol (who stores what). What `pairCheck` tells a stranger about taken sides |
| 3 | **Input stream and visit** | `internal/wire`, `wire/keymap.go`, `internal/visit` | Frame parser at limit values. **gzip bomb** in the keymap: limit after unpacking, not only the packed length. What a foreign XKB keymap can do in the receiver's compositor (size, includes, actions like `Terminate`, `SwitchScreen`, `Private`) – is "is an XKB keymap" enough? Return to the own keymap on every path. Can a neighbor type without a visit, or a second neighbor enter a running visit? Emergency brake against a sender that filters it out |
| 4 | **Requests between neighbors** | `internal/node/*.go` | Every request kind against N and E: ping meta (endpoint, seat, active counter, capabilities), `arrange`/`noteSideDrift`/`side_there` (can N reorder other neighbors or open edges), `farewell`. Files: names, paths, symlinks in the target folder, overwriting, part files on abort, `fitsOnDisk` race. Clipboard: size, image types, `IsSecret`. Dictation: microphone only per setting, **remote transcript is typed** – line break, control characters, shell consequences in the focused terminal |
| 5 | **Interface and local interfaces** | `internal/gui` with `web/`, `internal/ctl`, `internal/tray`, `cmd/seamwalk/gui.go` | Guard against W and O: host check against DNS rebinding, origin, ticket lifetime and one-time use, session in `?s=` only on `/api/events`, constant-time comparison. Upload: size, multipart limits, path in `uploads/`, cleanup. `app.js`: every place with data in the DOM (`textContent` only), `ICONS`. `window.html` (0600, runtime folder), browser argv. Control socket (`SO_PEERCRED`, permissions, commands with parameters). D-Bus methods of the tray |
| 6 | **Desktop adapters and foreign processes** | `internal/desktop`, `dictation`, `clip` | Every `exec.Command`: argument injection (`--` everywhere), search in `PATH` (a foreign binary before the real one), inherited environment, time limits, output size. `wl-paste`/`xclip` query every 700 ms (size, memory). Recordings: folder, permissions, deletion, `MaxRecording`. `notify-send`, `wtype`/`ydotool`/`xdotool` with foreign text |
| 7 | **Discovery, configuration, edges** | `internal/discovery`, `config`, `edge`, `ui` | Parse mDNS and Tailscale answers (length, Unicode, bidi – is `ui.Clean` enough?). Configuration: listen address by default, check values, what happens with a broken `config.json`/`peers.json` (fallback to an insecure default?). Edge rules: can a state arise in which a `locked` edge is open |
| 8 | **Supply chain and release** | `go.mod`, `.github/workflows/`, `PKGBUILD`, `contrib/systemd`, `release-please-config.json` | Dependencies: maintenance state of `cpace` (2021) and `go-wayland` (2023), `govulncheck`/`osv-scanner`. Workflows: permissions per job, triggers, pinned Actions, scope and expiry of `RELEASE_PLEASE_TOKEN`, `readme-translate.yml` (prompt injection through README text to the Copilot agent, what may its PR change). PKGBUILD builds from `$startdir` without a checksum. Systemd unit: what hardening is possible (`NoNewPrivileges`, `ProtectSystem`, `PrivateTmp`, `RestrictAddressFamilies`) without breaking desktop access. Rulesets `main-schutz`/`main-pruefungen`, SECURITY.md, signing of releases |
| 9 | **Fuzzing and endurance** | cross-cutting | Write Go fuzz targets and let each run 10 min: `wire` parser, `KeymapAssembler`, pairing messages, `config`/`trust` loading, meta parser in the ping, GUI handler with `httptest`. Plus exhaustion: many connections, huge frames, ping flood, SSE connections without an end, parallel uploads. Every crash and every unbounded growth is a finding |

### Phase 3 – Counter-review (1 agent per area, as soon as its reviewer is done)

A fresh agent gets only code and the finding list, not the reviewer's reasoning, and tries to **refute** every finding.
What remains gets a proof that runs in the sandbox: a Go test that fails on `5206eeb` (the attack succeeds), or a script
with output. Verdict per finding: confirmed / plausible without proof / refuted. Without findings no counter-reviewer
starts.

### Phase 4 – Report (1 agent, then me)

Merge, resolve duplicates between areas, severity by exploitability and asset (critical, high, medium, low, note),
`validate-findings.cjs` and coverage list green. I read every confirmed finding and its proof myself before it goes
into the report.

### Phase 5 – Fixing (after Lippi's approval, per finding)

- Order by severity. Per finding: fix, the proof from phase 3 as a regression test, mutation and ledger row in
  `verify/` for new properties, `./check.sh` and `tests/headless.sh` green.
- **The repo is public.** Findings from "high" up stay in `work/` until the release and are fixed in a private GitHub
  Security Advisory (with a temporary private fork); commit messages give details there only after the release. Medium
  and below go as normal PRs.
- What is not fixed goes into the report with a reason and onto the list with `offen neu`.

### Phase 6 – Wrap-up

- Report `docs/reports/2026-12-2x-security-audit.md` (result, findings, fix, regression test, open items,
  coverage), pitfalls in `AGENTS.md`, `SECURITY.md` if needed, floorplan.
- This plan moves to `docs/plans/done/`.

## What I need from Lippi

1. Approval for the workflow with about 20 agents (or the smaller version with 15).
2. Approval to install `gosec`, `osv-scanner`, `staticcheck` and `semgrep` locally if they are missing (all open
   source; `govulncheck`, `zizmor`, `gitleaks` already run in CI).
3. Whether findings from "high" up should go through a private security advisory (suggestion: yes).
