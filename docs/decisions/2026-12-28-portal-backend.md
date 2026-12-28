# KDE and GNOME through the desktop portals

As of: 2026-12-28 · Occasion: step 0 of `docs/plans/2026-12-28-kde-gnome-backend.md`; measurements in
`docs/reports/2026-12-28-portal-spike.md`.

## Decision

- KDE Plasma (from 6.7) and GNOME (from 51) get one shared backend through the portals `InputCapture` and
  `RemoteDesktop`, with our own EI client in Go without cgo. Both send **and** receive; the stop rule of the plan (sending
  only, or dropping a desktop) does not apply, because an injected mouse triggers the barrier on both.
- KDE is built first, GNOME after it on the same code.
- The way back uses a real capture that is released at once; the portals have no "only watch".
- On lock we let go ourselves on KDE. On GNOME the desktop closes the sessions; we restore them once, after the unlock.
- If the user closes remote control through GNOME's sharing sign, it stays off until they turn it on again.
- The brake we promise is our own (Pause, three times Esc), because GNOME's can stop working.
- The desktop asks only after the user agreed in seamwalk (added with step 5), in `seamwalk setup` or on the page, which
  say before what to click. A refusal in the dialog takes the agreement back. An update alone therefore shows no dialog.
- A drag never crosses (added with step 4): letting go of a button that was pressed before the edge ends the visit, and the
  drag ends at the edge. The portals do not tell whether a button is held, so the crossing itself cannot be refused.

## Why

The way back was the open question on which everything depended. It worked in about 240 tries in a row on each desktop,
with `Release` in under 1 ms. What differs between the two is small and sits in the session handling (order of the
barrier calls, lock, dialogs), not in the input itself. One backend is enough.

## Rejected

- **Asking at the first start and explaining at the same time:** the service starts at login without a window, so the
  dialogs would stand there before anybody has read anything.
- **Two backends, one per desktop:** the differences are a handful of conditions.
- **Sending only on GNOME:** not needed, the way back works.
- **Working around GNOME's brake by opening a new session after every visit:** each new session spends a token and comes
  close to the crash of mutter #5327.
- **cgo with libei, uinput, the compositors' private interfaces:** see the plan, "Rejected".

## Open

A stuck capture as in Deskflow #10248 did not show up in the VM. Only weeks on real hardware can say more (step 7).
