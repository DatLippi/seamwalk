# Dictation keys travel with the mouse

- **Date:** 2026-11-30
- **What:** Every machine keeps its own dictation key. When you control one machine from another, the dictation key of
  the machine you sit at applies there (the one whose mouse and keyboard you hold). Implemented like this: when pairing,
  seamwalk exchanges the dictation keys and binds all dictation keys of the paired machines to `seamwalk dictation toggle`
  on every machine. Mouse buttons (side buttons, say) and keyboard keys arrive through lan-mouse and trigger the same
  binding over there.
- **Why:** When Lippi works on the laptop from the desktop, the desktop mouse is in their hand; the dictation key has to
  be where the hand is, not on the device being operated.
- **Rejected:** One shared default key for all machines – does not fit devices with their own layout. Catching the key on
  the seat machine – while lan-mouse is capturing, the seat machine does not see the keys.
- **Known:** If a dictation key sits on AltGr, the target machine needs the AltGr fix in lan-mouse (report
  `docs/reports/2026-11-30-lan-mouse-field-test.md`), otherwise `@`, `€`, `{` are missing there.
