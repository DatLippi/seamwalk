# Open items after the security review

Status: 2026-12-09 · branch `100x/offene-punkte-haerten` · items O355, O356, O385, O418, O422, O423, O424

## O355 – interface cookie on a foreign port

- **Finding:** Proven. In a headless Chrome, a second server on 127.0.0.1 (different port) was sent the interface's
  cookie; cookies are not bound to ports.
- **Fix:** No cookie any more. `seamwalk gui` uses the permanent key to fetch a one-time ticket (POST `/api/ticket`,
  valid for two minutes), the browser opens `?t=TICKET`, the guard trades it once for a session and redirects to
  `/#s=SESSION`. The page keeps the session in `sessionStorage` and sends it as header `X-Seamwalk-Session`
  (for `EventSource` as `?s=`, only on `/api/events`).
- **Check:** `TestTicketOnceForSessionWithoutCookie`, `TestTicketNeedsProofAndServerProvesKey` (replaces the earlier `TestTicketOnlyForKey`), `TestSessionInQueryOnlyForEvents`,
  `TestPropGuardNeverLetsUnauthorisedThrough`; ledger `gui-access` 11 of 11 mutations caught; `tests/two-services.sh`.

## O356 – hardening list

| Item | Implementation | Test |
|---|---|---|
| Foreign texts unfiltered into the terminal and to `notify-send` | `ui.Clean` (C0, DEL, C1, bidi out) for discovery names, refusal reasons, remote errors, file names, remote transcript; `desktop.NotifyArgs` with `--` | `TestCleanStripsControls`, `TestNotifyArgsEndOptions`, `TestRemoteErrorIsCleaned`, `TestRemoteTranscriptTypesOneLine` |
| `listenHost` falls back to all interfaces | returns an error | `TestListenHostNeverFallsBackToAll` |
| `insert` types without the rules of a visit | remote request removed | the demo checks the stranger with `lock` |
| Limit on simultaneous requests | `channel.MaxPendingPerHost` = 8 per sender address, `MaxPending` = 512 in total, up to the header | `TestPendingConnectionsAreLimited`, `TestPendingTotalIsLimited` |
| Size limit for received files | `MaxFile` 16 GiB, `DiskReserve` 1 GiB | `TestFileSizeAndDiskLimits` |
| `active_seq` against overflow | `maxSeq` = 2^62 | `TestActiveCounterIgnoresHugeValues` |
| `arrange` from outside onto a taken side | `handleArrange` refuses, `Arrange` takes it back | `TestArrangeFromPeerRefusesTakenSide` |
| Control socket | folder 0700, socket 0600, otherwise an error; `SO_PEERCRED` | `TestOwnUserIsServedAndSocketIsPrivate`, `TestOtherUserIsRefused` |
| CI | gitleaks by digest, `govulncheck` v1.10.0 | local run: no vulnerabilities |
| Unit | `UMask=0077` | `contrib/systemd`, `Unit()` |

## O385 – checklist for real hardware

Headless (`tests/headless.sh`, all scenarios) green. Still to confirm on real machines:

1. hyprlock on the receiver during a visit: keys go into the lock field, after unlocking it goes back;
   hyprlock on the sender: the visit ends, the mouse is back home.
2. Hyprland ↔ Hyprland with different keymaps (de ↔ us): type AltGr, Z/Y, Shift+2 over there as here.
3. A real multi-monitor setup: edge at the outermost monitor, plugging and unplugging during operation.
4. Across a corner (O418) on a real setup: entry at the right edge, the share fits the arrangement.
5. Keyboard shortcuts during a visit (Super+Q etc.) go to the receiver.

## O418, O422, O423, O424

- O418: transition across a corner, decision `docs/decisions/2026-12-09-across-a-corner.md`.
- O422: "Show code" in the interface can replace a freshly installed machine (switch "Replace"); the hint on a name
  clash names the switch instead of a terminal command (`TestNameClashHintFitsTheSurface`).
- O423: polish of the map (badge "locked", free spots top/bottom in two lines, "Automatic" centered, message when the
  interface has ended). Images locally in `.100x/shots/o423-*` (not in the repo).
- O424: `internal/node/node.go` and `cmd/seamwalk/gui.go` split into files by task; ledger rows updated.

## Addendum judge round 1

Mutation proof for O356 added: ledger rows `listen-tailnet` (3 of 3 caught) and `remote-typing` (remote transcript
cleaned, no `insert` request; 3 of 3 caught). The test requires the refusal as an unknown request, not just any error.

## Addendum judge round 2

From round 2 on, Claude Fable 5.2 judges: the Copilot quota was used up and Codex was switched off in T3 (Lippi's
choice). Fable comes from the same provider as the builder; the rounds from here on are not a view from a different
provider.

F1 (major): the shared limit of 32 open connections let a stranger with 32 silent connections lock out all paired
machines. The limit now applies per sender address (8), plus 512 in total; `TestPendingConnectionsAreLimited` keeps the
stranger's connections open and requires that the paired machine still gets through. Ledger `channel-trust`: 12 of 12
mutations caught.

## Addendum judge round 3 (interface)

Fixed: across a corner, the map shows the way in plain words ("out on the left here, in on the bottom of machine-b"),
a corner symbol at the seam, the same words in the message and the menu (F1). "Send to" offers "Automatic" only if it
yields a target, otherwise the first reachable neighbor is preselected (F2). Processes that start at the same time
create only one identity (file lock, ledger `identity-once`); the map names the reason why a neighbor is not
reachable, and a failed call sets it to "not reachable" at once (F3, F7). A missing network search is a muted hint
(F4). "Mouse" is in the flow of the map (F5). Smaller items: rearranging says "No longer across a corner", "Neighbor off" is a
yellow hint in two sentences, closed edges show the lock, texts name the edge key, the hold button appears only on
touch, "Show code" forgets the success on leaving, menu icons have names, accent in light mode darker (contrast over
4.5:1), settings ask before leaving, long names do not break in the middle of a word, messages start with a capital
and German quotation marks, messages top right.

Left open: the rows of the check still show terminal commands (they come from `seamwalk check`), and the right column
stays a stack of cards (F20). Not checked: that atomic writing of the identity prevents a half-written certificate;
it depends on timing and has no reliable test.

## Addendum judge round 4 (interface)

Fixed: after a successful pairing the listener stayed open, a second pairing from the interface reported "port in
use"; `ServeCheck` now closes it on every path, `TestRightCodePairs` listens on the port again afterwards, and a new
mutation in ledger `pairing-protocol` (7 of 8 caught, the survivor is the same as before) holds it (F1). The reason for
"not reachable" did not arrive on the page because `gui.Neighbour` lacked the field; it now carries `reason`, the map
shows it and, for "no longer paired", the button "Pair again" (F2). `seamwalk check` names the edge key (F3). Page:
focus stays when the overview is redrawn (F4), the code fits in 320 px (F5), unpairing without a neighbor leaves the
message until it is closed and writes it into the history (F6), machine names stay small and the dictation result
runs through `human()` (F7), long names on one line with an ellipsis (F8), address without port (F9), errors at the
code or address field (F10), if you came via a free spot, the new machine stands there afterwards (F11), lighter
contrasts for green, red, menu and muted text (F12), transition menu more compact in low windows with an explanation
under the selection (F13), touch targets 44 px (F14), messages at the bottom on the phone (F15), own corner symbol and
"across a corner" in the history (F16), "Show code" in one line (F17), emergency brake and clipboard counters stand
under the map, the right column has three cards (F18), Back after "Cancel" works (F19).

## Addendum judge round 5 (ship test, answer "no")

F1 (major): `seamwalk check` and `neighbors` ping without details; `handlePing` set the neighbor's input, keymap and
corner to "no" from that, and the edge to that machine was closed until the service's next ping. Now only a ping with
`input` (every service sends it) takes over the capabilities; `TestBarePingKeepsCapabilities` is red without the fix,
ledger `bare-ping` 2 of 2. F2 (major): cleaning of foreign texts now has tests for mDNS and Tailscale names, refusal
reason and bidi characters, ledger `foreign-text` 6 of 6. F10: the surviving mutation "used code pairs again" was
equivalent (attempts run one after another, at the last `Finish` the state is only Waiting or Expired); replaced by a
mutation in `Session.Begin`, `pairing-protocol` 8 of 8. F4: scenario `corner` in `tests/headless.sh` (A out on the
left, in at the bottom of B, three round trips). F5: across a corner in help, terminal card ("↪ bottom"),
`status --json` (`side_there`) and as the eleventh step of the demo; `--there` without NAME is an error. Interface:
names wrap at the hyphen (at most three lines, F6), a refusal when rearranging opens "Across a corner" (F7), the end
of a pairing attempt expires after two minutes (F8), four full sides appear as a hint on "Pair" and in the limits of
the README (F9), the transition menu scrolls with a visible "Close" (F11), name clash from the own point of view
(F12), messages at the bottom right and only one per neighbor (F13). `send` cleans the own name, `SafeName` takes
leading hyphens (F14). Small stuff F15 a–f fixed.

F3 (PR and CI): the branch goes as one PR with a squash merge onto `main`; that way the subject lines of the rounds
do not land in the CHANGELOG. Splitting it into four PRs afterwards would have cut the same changes apart without a new
check.

## Addendum judge round 6 (ship test, answer "no")

F1 (major): the fix for round 5 F9 wrote the word "null" onto "Pair" (`replaceChildren(null)`). `replaceChildren` and
`append` now leave out null, like `h()`. F2: `tests/two-services.sh` opens all five pages in headless Chrome and fails
on "null", "undefined", "NaN", an empty page and on page errors; cross-checked by taking the fix back (the run fails
with "/pair: ['null'] in the text"). On the first try Chrome delivered an empty page from the second page on (shared
profile folder), and the test took that for a pass; now there is its own folder per page and the check that `#page` is
filled. Tests for `PairWaitView` (an old success expires) and `sentWhere`. F4: if a machine cannot take over the newer
layout because the side is taken there, the hint names the command for the other machine, and the other one learns
the refusal through the ping (`side_refused`); both maps show the hint (`drift`). F5: `status` and `check` show across
a corner, also with the neighbor switched off. F6: a ping from the neighbor clears an old reason. F7: smaller font for
names below 1100 px. F8: clear message, the taken edge is locked in the menu. F9: mutation builds. F10: status and
Waybar in `cmd/seamwalk/status.go`, measurement on switching to the overview, "Send to" full width, `/api/find`
without 500.

F3: the PR is now called `feat:` (across a corner is new); release-please turns that into 0.3.0. The version goes into
the README as soon as the release PR sets it.

## Addendum judge round 7 (ship test, answer "yes")

The judge (Claude Fable 5.2, fresh) gave "Ready to ship: yes" with no blocker and no major. The remaining findings are
done:

- `Arrange` reports the state only after the neighbor's answer and clears the drift hint after a successful
  rearrangement (`TestArrangeClearsDrift`). `TestRefusedDriftIsReportedBack` now sets the time of the side so that the
  mutation "refusal is overheard" stands out; ledger `layout-corner` catches 11 of 11 mutations.
- `/api/find` answers a failed search with 200 and `{error}` (`TestFindFailureIsNoServerError`); `ui.Map` shows
  "name ↪ side · off" (test in `ui_test.go`).
- Checklist item 1 and the help in `tools.go` now say correctly what happens on locking: on the machine you sit at, the
  visit ends; the receiver shows the lock field.
- Long machine names on the map break only between words.

Not done (small, on purpose): "Send to" equally wide at 844 px; arrows in `status` for "· off". The version in the
READMEs follows after release 0.3.0 (O477).
