# Security review 2026-12-09

Status: 2026-12-09 · review of the whole repo at state `2a96d64` with the skill `security-audit` (Cloudflare), profile
`quick`. The source was read; every finding was shown with a test in a sandbox without network (bwrap, empty
environment, repo read-only). The raw data of the run (finding list, coverage, tests of the reviewers) lie outside the
repo.

## Result

The boundary against strangers on the network holds: TLS 1.3 with mutual fingerprints, CPace pairing with a lock after
three failed attempts, file names without a path, GUI guard with host, cookie, `X-Seamwalk` and origin. The weak spots
were in **revocation** (unpairing did not affect what was already running), in the **microphone**, and in the **GUI key
against other accounts on the same machine**.

## Findings and fix

| Severity | Finding | Fix | Regression test |
|---|---|---|---|
| medium | A still-empty connection opened before unpairing could make requests afterwards (`insert`, `lock`) | `serveConn` holds the deadline up to the header and checks the fingerprint again after the header; open connections and streams per fingerprint, `Server.DropPeer` closes them | `TestHeldConnectionRejectedAfterUnpair`, `TestDropPeerEndsStream` |
| medium | A running input stream survived unpairing: movements and keys kept arriving | `visit.Controller.Drop` ends visit and stream; the receive loop checks on every frame whether the neighbor still stands at the edge | `TestDropEndsVisitOfUnpairedPeer` |
| medium | The GUI key was on the browser's command line (`/proc/<pid>/cmdline`, readable by every account) | `seamwalk gui` writes a start page (0600) into the runtime folder and gives the browser only its path | `TestLauncherKeepsTokenOutOfArgv` |
| low | A second process with an old state of the trust list wrote an unpaired machine back | `Add`/`Update`/`Remove` reread `peers.json` under `flock` (`peers.json.lock`), change and write; `TakeGone` tells the service who has disappeared | `TestStaleStoreDoesNotRestoreRemovedPeer` |
| low | Every paired neighbor could start the microphone, without a setting, message or log line | setting `dictation.lend_mic` (`seat` default, `all`, `off`); message and log line on every start | `TestMicLentOnlyBySeatByDefault` |
| low | A neighbor's recording kept running after unpairing, its file stayed; simultaneous starts left orphaned recorders | `node.forget` ends and deletes the recording; starting and registering under `recMu`, start only for still-paired machines | `TestFarewellEndsRecordingAndRemovesFile` |
| low | Recordings lay in the shared `/tmp` with 0644 | own folder `~/.cache/seamwalk/recordings` (0700), old recordings are deleted at start | `TestRecordingDirIsPrivate` |

Every test fails without the fix (shown for the channel test by removing the second check).

## Open

All items in this section were done on 2026-12-09 (O355, O356): report `docs/reports/2026-12-09-open-items.md`.
The ledger rows are renewed and hold.
