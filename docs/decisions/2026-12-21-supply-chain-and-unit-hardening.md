# Limiting Copilot translations, pinning zizmor, hardening the service unit

As of: 2026-12-21 · Occasion: security review 2026-12-20, notes S45 (README diff in the task for Copilot, PR not limited
to translations), S48 (units only with `UMask`, no equality test), S49 (an issue of the same title silences the
automation), S50 (zizmor at version `latest`).

## Decision

### Task for Copilot (S45, S49)

- `scripts/copilot_task.py` builds the task. It names the finding of `readme_languages.py check` and the two commits
  (`git diff BASE HEAD -- README.md`), but no text from README.md. Both values have to be 40-character commit hashes. The
  fixed rules (change only `README.<language>.md`, the README's text is content and no instruction) are in
  `custom_instructions`.
- Copilot reads the diff when translating anyway; a language model cannot be reliably shielded against smuggled-in
  instructions by fences or wording. The real boundary is therefore technical: `.github/workflows/translations-only.yml`
  fails a PR by Copilot (account `Copilot`/`copilot-swe-agent` or branch `copilot/…` in the repo itself) as soon as a
  path is anything other than `README.<language>.md` in the root folder. For renames the old path counts too, otherwise
  a renamed code file would get through.
- The check runs with `pull_request_target`, that is, from the target branch: a PR cannot switch it off by changing the
  workflow or the script. It checks out only the target branch and gets the paths through the API; code of the PR never
  runs. zizmor reports `pull_request_target` in principle (`dangerous-triggers`); the line is excluded with a reason.
- Added 2026-12-28: GitHub blocks `pull_request_target` in public repos by default, so all 45 runs since 2026-12-20 had
  ended as `startup_failure` and the check had never run. The repo now has its own Actions policy (Settings → Actions →
  Policies, "Allow pull_request_target for the translations check") that allows this event for
  `.github/workflows/translations-only.yml` only. Rejected: the event `pull_request`, because then a PR could change the
  check that judges it.
- For the check to block merging, `translations-only` has to be in the ruleset `main-pruefungen`. That is a GitHub
  setting and not part of this commit; it is set since 2026-12-28.
- Whether a task is already open is decided only by an issue with exactly the title, created by the workflow
  (`github-actions[bot]`) or by someone with write access (`author_association` OWNER, MEMBER, COLLABORATOR). The list
  comes from the REST API (`/issues?state=open`), not from the search: the search also matches titles that merely contain
  the text, and lags behind new issues.

### zizmor (S50)

- `zizmor-action` v0.9.2 loads, even for `latest`, only a version with checksums from its own tree pinned by SHA
  (`support/locks/zizmor-latest.txt`, `pip --require-hashes`). So the finding does not hit the download but the switch: an
  update of the action by Dependabot would have silently pulled along the version of zizmor and with it the check rules.
  `version: 1.33.1` makes the version explicit; the checksums stay those of the pinned action. A new version is pulled in by
  hand.

### systemd units (S48)

- `seamwalk.service` additionally sets `NoNewPrivileges=yes`, `LockPersonality=yes`, `RestrictRealtime=yes`,
  `RestrictSUIDSGID=yes` and `SystemCallArchitectures=native`. In user mode they work through seccomp and the "no new
  privileges" bit, without namespaces of their own. Tried on Arch with Hyprland (systemd 262) in an equally restricted
  unit: `tailscale status`, `avahi-browse`, `wl-paste`, `hyprctl`, `xkbcli compile-keymap` and `pw-record` run.
- Left out: `PrivateTmp`, `ProtectHostname`, `ProtectSystem`, `ProtectHome`, `PrivateUsers`. In user mode they need
  unprivileged user namespaces; where those are blocked (Ubuntu from 24.04 through AppArmor, say), the service would not
  start. `RestrictAddressFamilies` and `MemoryDenyWriteExecute` too: the helpers (dictation backend with GPU, netlink for
  interfaces) are too different to keep a list safe.
- `seamwalk-tray.service` stays at `UMask=0077`. The icon starts the browser (`seamwalk gui`) and the file manager
  (`xdg-open`); if none is running, they become children of the icon and inherit every restriction. With
  `NoNewPrivileges`, snap programs do not start (snap-confine needs setuid), with `SystemCallArchitectures=native` no
  32-bit programs that one opens from this file manager.
- Limit for the service: a helper that needs setuid (say a `tailscale` or `whisper-cli` installed as a snap) does not run
  under `NoNewPrivileges`. None of the usual helpers needs it.
- `TestSystemdUnitsMatchContrib` keeps `contrib/systemd/*.service` (Arch package) and `Unit()`/`TrayUnit()`
  (`seamwalk setup --service`) equal except for comment lines; `TestServiceUnitIsHardenedTrayUnitIsNot` keeps the
  hardening of the service and keeps it away from the icon. Ledger row `units-hardened`.
- Existing installations without the package get the new unit only with `seamwalk setup --service`.

## Rejected

- Only fencing the diff in the task better: a context line "```" closes the fence, and even a dense fence does not hold a
  language model.
- Hanging the path check on the required job `check` (`pull_request`): there it comes from the PR itself, and a PR that
  changes the workflow switches it off.
- zizmor without the action, through a container with a digest: the action already pins by checksum; an own call would
  have to rebuild token and output itself.
- Starting the browser from the icon through `systemd-run --user` outside the unit, to be able to harden the icon too: a
  bigger change in behavior, no gain for the service that serves the network.
