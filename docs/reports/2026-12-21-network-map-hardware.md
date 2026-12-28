# Network map on real hardware (O830)

Status: 2026-12-21 · three machines (desktop as seat machine, two laptops), all Hyprland, home network, seamwalk 0.5.0
from `main` (with the fix for O831). The overview was operated on the desktop; after every step it was checked with
`seamwalk neighbors` on all three machines and in the service logs.

| Step | Result |
|---|---|
| Overview shows the whole network (row of three machines, all online) | ✓ |
| Dragging: laptop below the desktop | ✓ map stays, all three services see the new layout; mouse goes across at the bottom and back at the top |
| Swap of the two laptops | ✓ (06:32:08), then dragged back to the row by hand, also ✓ |
| Away: laptop put aside without touching | ✓ all transitions to it closed, no more mouse across |
| Switched-off machine (service stopped), dragged next to it | ✗ red error "… is not reachable from …" next to a yellow hint; the reachable neighbor had entered the order anyway. Fixed (below) |
| After switching back on | ✓ same layout on all three machines, mouse usable normally again |

## Findings

1. **Red error with a switched-off first end.** `runOp` sends an order first to end A, on an error to end B. If B
   entered it and reported "not reached" (A off), `runOp` did not take that as a hint but returned the first error.
   The existing test hit only the case in which A is reachable. Fix: `runOp` takes the hint from B; test
   `TestOrderWhoseFirstEndIsOffSaysSo`, ledger `mesh-order`.
2. **Intermediate step "away" on every move.** A move that puts two machines next to each other ran every time through
   "first away, then the side". Reason: even a neighbor standing away occupies its edge in `trust.sideFree`, and
   `ApplyLayout` resolves the supposed blockade with the intermediate step that is meant for a real swap
   (decision network map, line 33). The result is right; the detour costs a second order. Open item.
3. Not checked: the side reconciliation after switching back on without a new move (while the switched-off machine
   was coming back up, another drag was made). `TestAwayDriftIsAdoptedWhenNewer` covers that.
