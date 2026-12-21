# Decision: overview as a map of the whole network

Date: 2026-12-20 · Status: done (branch `100x/netz-karte`)

## What

The overview of the interface no longer shows only this machine and its own neighbors in fixed places, but the whole
network on a grid. Every machine can be dragged to any cell; the map is the setting:

- Paired machines that touch on the map have a transition on that side.
- Paired machines that do not touch stand "away": still paired, transition closed (`trust.Peer.Away`, `away` in
  `peers.json`).
- Between machines that are not paired there is never a transition; the map shows a chain button in the gap.

## Why

Lippi wanted "to see all devices from every device" and "to move all devices freely from A to B" to set the transitions.
Asked back (map of only the own neighbors, or the whole network), the answer was "the whole network": the machines
exchange their transitions in the ping, and a move on one map also changes transitions between two other paired
machines.

## How

- Network view (`internal/mesh/mesh.go`): every service reports its own entry and the ones it heard in the ping. Because
  the reports are not authenticated, only the machine's own entry counts for a directly paired machine, a `Stamp` more
  than 10 min ahead does not count, a neighbor brings in at most 8 foreign machines, and entries expire after 2 min
  without a newer `Stamp`.
- Map and plan (`internal/mesh/map.go`): `LayoutHinted` puts the network on the grid (open transitions touch, away ones
  with a gap, remembered position from `map.json` for loose parts); `Plan` turns a new layout into orders.
- Orders (`internal/node/meshmap.go`): if this machine is one end, it rearranges itself like `seamwalk arrange`.
  Otherwise `mesh-order` goes over paired machines (at most 6 hops) to one end. An order never pairs and changes only a
  transition between two machines that are paired with each other. Brake per sender and per origin (24 in 10 s). If two
  orders block each other (a swap), `ApplyLayout` briefly puts one of them away.
- A move sends the moved machines along (`moved`); `mesh.Focus` keeps only the orders for their transitions and for
  edges those orders need. What did not fit the grid before (a ring with a transition across a corner, a drift somewhere
  in the network) stays until "Apply as shown" runs the whole plan. Before, every move rearranged the whole network to the
  picture of this map, including transitions nobody had touched (judge round 1, F1).
- Away applies in both directions: the input channel refuses visits from a neighbor that stands away. A neighbor with
  seamwalk 0.4.0 or older does not know "away" and keeps its edge open (F2).
- A remote machine counts as reachable when a neighbor reached it last; if every neighbor reports it as off, it is off,
  even if its own entry is still alive (up to 2 min). If the other end of an order is off, the reachable end records it
  and the map says so in yellow instead of green (judge round 2, F1).
- Interface: dragging with mouse, finger or arrow keys, preview while dragging, instant glow of the new transition,
  "Undo", an anchor against jumping. Only the dark design (Lippi, 2026-12-20).

## Trust across several hops

Whoever is paired with a machine can use it to rearrange transitions between other machines that they are not paired
with themselves. That is the choice "the whole network". It is limited like this:

- Only transitions between two machines that are paired with each other; never pairing or unpairing.
- Every machine can switch it off for itself: setting "Arranging from other maps" (`arrange_locked`); the own map and
  `seamwalk arrange` stay. This applies to the side reconciliation too: a side that came from a map is marked
  (`side_by_map`, in the ping `side_by_map=yes`), and a locked machine that was off during the rearranging does not take it
  over (O831, 2026-12-21).
- The origin travels along (`origin`) and is in the protocol; it is a claim of the intermediate station, not an
  authentication. The brake per origin therefore counts per station and origin: one station never uses up another's share.
- One map after the other: `ApplyLayout` runs one machine after the other, a second move plans on the view after the
  first. Two machines that drag at the same time can still overwrite each other; the last move wins.
- A paired neighbor may send mouse and keyboard to this machine anyway; pairing stays the trust boundary.

What a lying neighbor can still do: show up to 10 min of falsehood about remote machines and so base plans on a wrong
view. The orders still land only at paired machines, which check for themselves.

## Rejected

- Showing only the own neighbors (earlier overview): does not meet "see all devices".
- One central map on the seat machine: a failure would take the map from everyone, and the seat machine would be a special
  case in the core.
- Signed network reports: sensible once machines are to trust each other across several hops without being paired; for
  display the limits above are enough.
- Orders only to directly paired machines: then on the map of one machine you could not rearrange anything between two
  remote ones, which is the core of the wish.

## Check

`go test ./internal/mesh ./internal/node` (properties `TestPropPlanMakesMapTheSetting` over 3000 random networks,
`TestPropLayoutFitsConsistentNets`, `TestMergeFromResistsLyingNeighbour`), ledger rows `mesh-plan`, `mesh-view`,
`mesh-order` and `edge-mode` with mutations, `tests/mesh-services.sh` with five real services.
