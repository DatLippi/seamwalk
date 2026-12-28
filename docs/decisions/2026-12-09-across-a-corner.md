# Transition across a corner

As of: 2026-12-09 · Occasion: open item O418 ("left here, bottom over there", say a laptop below a monitor, whose left
edge leads to the laptop).

## Decision

- Besides its own side (`side`), each neighbor has an edge over there (`side_there` in `peers.json`). Empty means "the
  opposite side", that is, the former behavior; old entries stay valid.
- It is set with `seamwalk arrange NAME SIDE --there SIDE`, through ctl `arrange`, and in the interface through "Across a
  corner …" in the neighbor's menu. The map then shows the badge "Corner: SIDE".
- The neighbor gets both sides through `arrange` (`side`, `there`) and checks as before whether the side is free on its
  end. If it refuses, this machine takes its change back.
- Across a corner works only toward a neighbor that reports `corner=yes` in the ping. An older neighbor does not know the
  field and would turn the layout back to the opposite side at the next reconciliation.
- The entry edge of a visit is decided by the receiver from its own layout, not by the sender. The share along the edge
  (0–1) travels unchanged; across a corner, 30 % means "30 % from the top" on the left and "30 % from the left" at the
  bottom.

## Rejected

- **Arbitrary edge sections** (only the upper half of the left edge leads to the neighbor): needs a different map model
  and several neighbors per edge. The need was a whole edge.
- **Mirroring the share** across a corner: depending on the setup, sometimes the one and sometimes the other would be
  right; without measuring on a real setup it stays with the direct share.

## Check

`TestCornerCrossingAndBack` (three machines, there and back across a corner), `TestCornerNeedsPeerSupport`,
`TestArrangeFromPeerRefusesTakenSide`, `TestNewerCornerWinsAfterDrift`, `TestVisitorEntersAtOwnArrangedEdge`;
ledger row `layout-corner` (9 of 9 mutations caught). Checked with two real services through the interface, not yet on
real hardware.
