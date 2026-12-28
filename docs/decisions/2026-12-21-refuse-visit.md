# Refusing a neighbor at the receiver

As of: 2026-12-21 · Occasion: security review 2026-12-20, finding S16. The emergency brake acts on the sender. At the
receiver, the way back and unpairing ended a visit, but nothing kept the neighbor from entering again at once.

## Decision

- New command `seamwalk refuse [NAME] [--minutes N]` (control socket `refuse`, `node.RefuseVisits`,
  `visit.Controller.Refuse`). It ends the visit of NAME at once (connection closed, keys released) and does not let it
  back in for N minutes; without NAME it applies to the neighbor that is currently controlling this machine. Default
  5 minutes, at most 24 hours, `--minutes 0` lifts the refusal.
- `Accept` turns away a refused neighbor after the entry frame. That is the actual boundary; it does not depend on what
  the neighbor does.
- So that the neighbor does not lose the mouse briefly at every touch of the edge, the ping tells it `input=no`
  (`pingMeta(to)`); it closes its edge toward here. For that the service pings it at once and again when the time is up.
- The refusal lives only in the service. A restart lifts it; whoever wants to keep a neighbor away for good unpairs it
  (as already stated in `2026-12-20-seat-from-ping.md`).
- The command can be put on a key. The receiver's own keyboard does not go through seamwalk during a visit, so the key
  also works while the visitor is typing.

## Deviation from the proposal

The proposal suggested a short lockout per neighbor after the end through the way back. But the way back is the ordinary
way back: the visitor pushes its mouse over the entry edge, and at the receiver this injected motion cannot be told
apart from the own mouse. An automatic lock after every way back would have slowed every quick back and forth (also
`tests/headless.sh back_and_forth`) and only moved the abuse by the lockout time. So an explicit command: it applies only
when the person at the receiver triggers it, and for as long as they want.

## Rejected

- **Edge mode `locked` for incoming too:** The mode applies only outgoing (`2026-12-20-seat-from-ping.md`); reinterpreting
  it would have changed the way back and the chain A → B → C.
- **An entry in config.json or peers.json:** A permanent setting "refuse incoming" would be a second way to unpair. The
  refusal is an emergency brake and holds only for a time.
- **GUI and tray:** not for now; the command and a key binding cover the emergency brake.
