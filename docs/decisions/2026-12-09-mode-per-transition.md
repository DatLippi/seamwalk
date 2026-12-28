# Own mode per transition

As of: 2026-12-09 · Occasion: wish of the owner during grind round 1 ("lock the transition between machine-a and
machine-b, machine-a and machine-c stay seamless").

## Decision

- Each neighbor can have its own mode for the way **from this machine** to it: seamless, hold, toggle or locked. Empty
  means "like all edges" (`edge` in `config.json`).
- Stored in `peers.json` at the neighbor (`edge`), not in `config.json`: the mode belongs to the transition and goes away
  when unpairing. Pairing again (`pair --replace`, new name of the same machine) keeps it.
- `locked` exists only per transition. For all edges there are still only seamless, hold, toggle.
- The seat rule takes precedence: the way back to the seat machine stays open even if it is locked. Otherwise the mouse
  could get stuck on a foreign machine.
- The release key is the same as for all edges. `edge switch` in seamless mode switches all edges to "toggle" only if no
  transition itself has "toggle"; otherwise it switches just those transitions.
- An unknown entry in `peers.json` counts as "like all" instead of open or shut.

## Rejected

- **Lock on both sides at once** (the neighbor takes it over through the channel): needs a new message and
  reconciliation like for the side. The need was only the direction away from the seat; the way back is open anyway
  through the seat rule. May come later.
- **Own key state per transition**: more keys, more bindings; one key for all locked transitions is enough for two to
  three neighbors.

## Check

`internal/edge/props_test.go` (exhaustive, with an own mode and a broken entry), `TestPeerEdgeOnlyThatTransition` in
`internal/node/node_test.go` (three machines), ledger row `edge-mode`.
