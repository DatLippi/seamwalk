# Security audit 2026-12-20

Status: 2026-12-20 · review of the whole repo at state `5206eeb` (v0.3.2) following the plan
`docs/plans/done/2026-12-20-security-audit.md`: map of all entry points, nine reviewers, one per attack surface, one
independent counter-reviewer per area, every confirmed finding with a test that ran in a sandbox without network and
showed the attack on `5206eeb`. Tools with no findings: govulncheck, osv-scanner, semgrep, zizmor, gitleaks;
`go test -race` green.

## Result

No finding "critical" or "high". The boundary against strangers holds except for one gap in availability (S09). The
medium findings were with paired neighbors who could do more than intended (seat claim, foreign keymap, limits after the
header), with unpairing, and with a local way to the GUI key. 50 findings in total: 9 medium, 23 low, 18 note; all
medium ones are fixed, and of the low ones and the notes all except S32 and S40.

## Fixed findings

| ID | Attacker | Finding | Fix | Regression test / ledger |
|---|---|---|---|---|
| S01 | neighbor | A neighbor that called itself the seat machine in the ping thereby opened a locked transition and got the microphone with `mic = seat` | The seat claim is only displayed; regardless of the mode, only the way back of the running visit is open; `micNode` records only on the seat machine that is currently controlling this machine; `SeatConflict` warns about several. Decision `docs/decisions/2026-12-20-seat-from-ping.md` | `internal/node/seat_test.go`, `TestReturnPathOpenOnlyForVisitingPeer`; ledger `edge-mode` (changed), `seat-claim` |
| S02 | unpaired neighbor | Requests whose header came before unpairing still set the clipboard or a file afterwards | Requests stay tracked until the handler ends, `DropPeer` closes them; `stillPaired` before every effect | `TestClipboardRequestCutOffByUnpair`, `TestFileRequestCutOffByUnpair`, `TestDropPeerClosesRequestWaitingForBody`; ledger `channel-trust` |
| S03 | other account | A leftover `gui.json` made `seamwalk gui` send the permanent key to a foreign server on the old port | The key never goes over the wire, only an HMAC proof over a fresh nonce; the ticket counts only with the server's proof over the same nonce; SIGHUP cleans up `gui.json` | ledger `gui-key`, `gui-access` |
| S04 | neighbor | A foreign keymap with `include` on a FIFO froze the compositor | Keymaps with file references are refused; before that they are checked with `xkbcli compile-keymap` without include paths, empty environment and deadline (if xkbcli is missing, it counts as refused) | `internal/input/wayland/keymapcheck_test.go`, `tests/headless.sh foreign-keymap`; ledger `keymap-checked` |
| S05 | neighbor | An invalid keymap cut the Wayland connection, the service restarted in a loop | as S04; in addition at most one keymap per visit, only right after entry | `TestOnlyOneKeymapPerVisitRightAfterEnter`; ledger `keymap-once` |
| S06 | neighbor | After the header neither deadline nor limit: memory and descriptors could be exhausted, EMFILE ended `Serve` | `MaxLivePerPeer` (16 per fingerprint), `BodyIdle` (30 s progress deadline), EMFILE/ENFILE as temporary. Decision `docs/decisions/2026-12-20-channel-limits.md` | `TestRequestsPerPeerAreLimited`, `TestServeKeepsAcceptingAfterTooManyFiles`; ledger `channel-trust` |
| S07 | neighbor | `transcribe` without a concurrency limit, one process per request | one transcription at a time, at most one waiting place per neighbor, otherwise refusal; hanging up ends the transcription. Decision `docs/decisions/2026-12-20-dictation-and-file-limits.md` | `TestTranscribeRunsOneAtATimeWithShortQueue`, `TestUntilHangupOutlastsReadDeadline`; ledger `transcription-limit` |
| S08 | neighbor | Simultaneous files filled the disk beyond the reserve | `reserveDisk` books running transfers under a lock; at most four files per neighbor | ledger `file-space` |
| S09 | stranger | A stranger with many addresses filled `MaxPending` and locked out paired machines | IPv6 counts per /64; addresses of paired machines do not count toward the total limit | `TestPairedAddressKeepsPlaceAgainstManyStrangers`, `TestIPv6StrangersCountPerPrefix`; ledger `channel-trust` |

Fixed along the way: the descriptor leak per keymap change, the keymap flood per visit, and the documentation that the
edge mode applies only outgoing. Every regression test failed on `5206eeb`; the audit's original proofs now come to
nothing against the new state.

## Remaining limit

A paired machine whose address has just changed counts as a stranger until its first ping from the new address; a
stranger in the same IPv6 /64 can keep it out until then (README, section Security).

## Low findings and notes

Fixed in seven groups (branches `fix/audit-n-*`, merged, one independent review per group; state 2026-12-20):

| Group | Findings | What changes |
|---|---|---|
| Pairing | S11 S12 S20 S21 S27 S28 S39 | Code only through a prompt or standard input; proof of key for the fingerprint in the hello (pairing with 0.3.3 and older is refused with a hint); silent connections, noise and abort before the answer cost nothing and do not fill the list; lock after six refusals; cancelling ends the running attempt |
| Visit | S10 S15 S16 S23 | One edge, one neighbor (in `trust.Store` under the file lock); no hanging keys after the end of a visit; `seamwalk refuse`; the way back does not wait for a sender that is not reading |
| Desktop | S13 S14 S17 S18 S26 S35 S44 | Clipboard with size and time limits, no file lists; markup in messages masked; ydotool types only ASCII, otherwise clipboard; the recorder ends with the service |
| Files and configuration | S19 S36 S37 S38 | Received files private (0700/0600), part name until the last byte; an invalid side or edge in `peers.json` does not load, an unknown mode counts as locked |
| Interface | S41 S42 | Protective headers on every answer, idle limit for connections |
| Supply chain | S45 S48 S49 S50 | Translation tasks limited, check tools pinned, service unit hardened |
| Network | S22 S29 S30 S31 S33 S43 | Unpairing reports a service that did not reload, and the service rereads the list on a beat; finds on the network count only with a matching fingerprint; active counter without an end; brakes per neighbor; no session tickets |

Already fixed with the medium ones: S24, S25, S34. Done in the repo settings: S46 (immutable releases, tag
protection), S47 (secret scanning with push protection).

## Open

S32 (scope and storage of the two PATs) lies with the operator of the repo, S40 (cpace against today's CFRG draft,
go-wayland archived) is a separate item on the open-items list. Addendum 2026-12-21: the cpace part of S40 is done,
seamwalk pairs with its own implementation of draft-irtf-cfrg-cpace-21, checked against its test vectors
(`docs/decisions/2026-12-21-cpace-draft21.md`). Not checked: Hyprland (S04/S05 shown on Sway only), fuzzing longer
than 5 minutes per target. Small leftovers from the review: `MaxPending` (64) is full with eight senders, and between
closing a part file and renaming it, a second service on the same folder could delete it as a leftover.
