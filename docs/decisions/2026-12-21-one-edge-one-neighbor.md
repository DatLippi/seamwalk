# One neighbor stands at an edge

As of: 2026-12-21 · Occasion: security review 2026-12-20, finding S10. When two neighbors stood at one edge, the release
(`sideOpen`) checked the first by name, but the visit went to the last (`neighbourSides`), even if its transition was
locked. An edge could be occupied twice by two simultaneous `arrange` calls (check and write in two steps), by a pairing
that reported the occupancy only as a warning, and by an unknown `side` in peers.json, which counted as "bottom".

## Decision

- The trust list holds the rule itself: `trust.Store.Add`, `Update` (when the side changes) and the new `SetSide` check
  the occupancy under the same file lock under which they write, and otherwise return `*trust.SideTakenError`.
  `handleArrange`, `Arrange`, the ping reconciliation and `seamwalk arrange` without a service use `SetSide`. The same
  machine (same fingerprint, also under a new name) displaces only itself.
- An unknown `side` in peers.json makes loading fail, as an invalid fingerprint or an unknown `side_there` already did. An
  empty side stays allowed and means: no edge.
- Target and release come from the same entry (`sidePeers`, per edge the first by name). A peers.json from an older
  version with two neighbors at one edge still loads; `seamwalk check` and the log name the second one together with the
  command to rearrange it (`SideConflict`).
- Pairing refuses on saving if the side has been taken in the meantime, instead of only warning. If the joining machine
  names no side (older version), the waiting side takes the first free one instead of always "left".

## Consequences

A pairing that meets an occupied side in exactly this window is saved on one side only; the message names the command to
clean up on the other machine. The window is short: `pairCheck` already checks the side during the protocol.

## Rejected

- **Closing the edge completely when there are two neighbors:** safe, but it would have locked out users of an old
  peers.json without notice. The first by name gets the mouse, and `check` says so.
- **Switching a pairing onto a free side when the side is occupied:** The other machine would then have saved a different
  layout than this one, and the ping reconciliation would have turned it back.
