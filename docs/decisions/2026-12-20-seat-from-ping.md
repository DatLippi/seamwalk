# A neighbor's seat claim opens nothing

As of: 2026-12-20 · Occasion: security review 2026-12-20, finding S01 (plus the note S34). A paired neighbor could
declare itself the seat machine through a ping (`seat=true`). That opened a transition that was set to `locked` here,
and with `dictation.mic = seat` brought the recording to it.

## Decision

- `seat` in the ping (and in pairing) stays the neighbor's claim. It is still stored in `peers.json` and displayed
  ("(Seat)", badge "Seat"), but grants nothing.
- **Edges:** Open regardless of the mode is only the way back to the neighbor from which this machine is currently
  receiving a visit (`edge.Mode.Allowed(peer, receivingFrom)`). The strip for that is kept by `visit.Controller` anyway
  (EdgeWatch at the entry edge). That way nobody gets stuck on a foreign machine, and `locked` also applies toward the
  seat machine. The ledger row `edge-mode` now says so.
- **Microphone:** `dictation.mic = seat` records only at a neighbor that calls itself the seat machine **and** is
  currently controlling this machine (a running visit from it). Otherwise it records here. A visitor types here anyway,
  so the microphone gives it nothing more.
- **Two seat machines:** If several machines call themselves the seat machine (this one included), `seamwalk check`
  warns (`node.SeatConflict`), and the service writes it to the log as soon as a ping triggers it.
- **S34:** The edge mode applies only to the way out from here; an incoming visit is accepted regardless of it. That now
  stands in the README, AGENTS.md and in the header of `internal/edge/edge.go`. A setting "refuse incoming" per neighbor
  does not exist; a neighbor you do not trust with control is unpaired.

## Deviation from the proposal

The proposal named as a second way to the open return path "the seat is set locally". A local setting of which neighbor is
the seat machine does not exist, and it would be a new field with its own handling. It is not needed: whoever wants the way
to a neighbor always open leaves the transition there at "seamless" (or "like all"). That is the local setting, and it now
works the way it reads. For the microphone, a machine name in `dictation.mic` is the local setting; "seat" follows the
running visit.

## Rejected

- **Taking the seat only from pairing, not from the ping:** Older `peers.json` files do not distinguish that, and a
  changed setting would arrive only through pairing again. Pairing is also a claim of the neighbor.
- **Tying `dropActive` to the seat claim:** A neighbor can already set "active" through the counter in the ping
  (`learnActive`); the seat claim adds nothing there. That stays reserved for a finding of its own.
- **Return path in `sideOpen` from `visPrev`:** `visPrev` lags behind the controller (Notify comes after Refresh); after
  the end of a visit the strip would stay open. So `sideOpen` asks without a visit, and only the status uses `visPrev`.

## Restriction

Chain A → B → C with `dictation.mic = seat` on C: C is controlled by B, not by A, and therefore records itself, even if C
is paired with A. Before, A recorded.

## Check

`TestSeatClaimByPingKeepsLockedTransitionShut`, `TestSeatClaimByPingDoesNotTakeMicrophone`,
`TestMicOnSeatOnlyWhileSeatControlsThisMachine`, `TestLockedReturnPathOpenOnlyDuringVisitFromThatPeer`,
`TestSeatConflictNamesEveryClaimant` (`internal/node/seat_test.go`), `TestReturnPathOpenOnlyForVisitingPeer` and
`TestPropEdgeMode` (`internal/edge/`). Ledger rows `edge-mode` (changed) and `seat-claim` (new). The four node tests fail
on the state before the change.
