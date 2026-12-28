# Foreign keyboard layout: only vetted, and once per visit

As of: 2026-12-20 · Occasion: audit of 2026-12-20, findings S04, S05, S24, S25 (the sender's keymap during a visit).

## Starting point

At the start of a visit the sender sends its XKB keymap along, and the receiver gives it to its virtual keyboard. The
compositor compiles it with libxkbcommon synchronously in its main loop. Four faults followed from that:

- A keymap that does not compile ends the Wayland connection (wlroots reports "no memory"). The backend ends, the
  service ends, systemd restarts it.
- libxkbcommon follows `include` paths, absolute ones too. A keymap with an include to a FIFO without a writer stopped
  Sway until someone wrote into the FIFO.
- Keymaps arrived at any point in the visit and as often as the sender liked; each one went to the compositor.
- Every keymap change left a descriptor open in the service, together with the compositor's keymap file.

## Decision

- **One keymap per visit, only right after entry.** The sender sends it before everything else anyway. As soon as it is
  through (applied or discarded) or another frame came, further keymap frames have no effect (`visit`,
  `receiver.kmShut`).
- **No loading of files.** `wire.CheckKeymap` refuses a keymap in which include, augment, override, replace or alternate
  occurs as a whole word, anywhere (in strings and comments too) and regardless of case. That is stricter than "only with
  a path": a keymap as a compositor outputs it is fully compiled and contains none of these words (checked with de, us,
  fr, ru, jp, ara, il, dvorak, neo and with us,de with options). A search without splitting into tokens cannot miscount
  differently from libxkbcommon (escapes in strings, key names in `<…>`). Character names like `includes` stay allowed.
- **Trial compile before the compositor.** `Backend.UseKeymap` passes a foreign keymap on only after
  `xkbcli compile-keymap` has compiled it: as a separate process, the include path a folder that does not exist, an
  empty environment, a deadline of 2 s, outside the Wayland lock. If it fails, the previous keymap stays, the connection
  stays up, and the visit types with its own.
- **Without xkbcli no foreign keymap.** `seamwalk check` warns, the PKGBUILD names libxkbcommon as an optional
  dependency (Arch ships xkbcli with it, Debian in libxkbcommon-tools). On Arch libxkbcommon is there with every Wayland
  compositor.
- **Nothing twice.** If the foreign keymap equals the own one, the own one applies (no compile). The keymap the virtual
  keyboard already has is not sent again; the one vetted last is not vetted again.
- **One wl_keyboard per connection.** go-wayland hands over only the first descriptor per read. The second keyboard that
  `Open` created only for the initial keymap received every change, and its descriptor stayed open. Now `Open` reads the
  initial keymap through the same keyboard that captures later.

## Rejected

- **libxkbcommon in the process:** needs cgo, the package builds with `CGO_ENABLED=0`.
- **Trial through a second Wayland connection with its own virtual keyboard:** checks exactly like the compositor, but
  creates an input device for every trial and costs one compile in the compositor's main loop.
- **Own vetting without xkbcli, otherwise let it through:** a vetter that knows the whole XKB grammar would be a rebuild
  of libxkbcommon; every gap in it costs the connection again. Doing without the foreign keymap when there is no xkbcli
  costs only convenience (the visit types with the receiver's keymap).
- **Resuming the keymap only after asking the compositor through a throwaway connection** (the backend reconnects after a
  protocol error): a bigger rework, and the compositor would have had to compile the broken keymap anyway.

## Limits

- If xkbcli compiles a keymap but the compositor does not (a different libxkbcommon in the compositor than in the
  system), the connection still ends. On the usual systems both use the same library.
- The descriptor limit of go-wayland stays: the descriptor of a compositor message depends on its first byte. If the
  keymap message is not the first message of the delivery or not the only one with a descriptor, it gets -1 and the
  descriptor stays open. With one keyboard per connection this did not occur in the headless run (20 changes). A full
  fix would be an own read loop in `wl` with a queue for descriptors.

## Check

`TestKeymapWithFileReferenceIsRejected` (wire), `TestOnlyOneKeymapPerVisitRightAfterEnter` (visit),
`TestForeignKeymap*` (wayland, with a stand-in xkbcli), `TestHeadless*` (wayland against an invisible Sway,
`tests/headless.sh foreign_keymap`). Ledger rows `keymap-travels`, `keymap-once`, `keymap-checked`.
