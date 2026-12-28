# Storing received files and checking peers.json

As of: 2026-12-21 · Occasion: security review 2026-12-20, findings S19 (leading dash can be bypassed with "- -"),
S36 (receiving folder 0755, files 0644 without `UMask=0077`), S37 (file lies under its final name during transfer) and
S38 (invalid `edge`/`side` in peers.json opens silently).

## Decision

### File names (S19)

`SafeName` trims whitespace and dashes at the start alternately until nothing changes. One pass was not enough: "- --x"
became "--x", a name that `tar cf a.tar *` in the download folder reads as an option.

### Permissions (S36)

- The target folder is created with **0700**, the file with **0600**, regardless of the UMask. Before, the service relied
  on `UMask=0077` of the unit; when started by hand, 0755 and 0644 applied.
- The **own default folder** `~/Downloads/seamwalk` is set to 0700 even if an older version created it open. It belongs
  to seamwalk.
- A **configured folder** (`downloads` in config.json, say `~/Downloads`) belongs to the user: seamwalk does not change
  its permissions, only the files in it are 0600. If it is missing, it is created with 0700.
- Missing parent folders (mostly `~/Downloads`) are created with the usual permissions (0755 minus UMask), as
  xdg-user-dirs would create them. The user's folder is no part of seamwalk.
- "Open folder" in the interface takes the same path (`node.EnsureDownloadDir`).

### Part name until the last byte (S37)

- An incoming file lies under `.seamwalk-part-*` in the target folder until the last byte (same file system, so a rename
  without a copy). Only when length and pairing are right does it get its free name.
- The rename must never overwrite a foreign file. `freePath` claims the free name exclusively with an empty file, and
  `rename` replaces exactly that one. Rejected: `link` + `unlink` (does not work on FAT/exFAT, a USB stick as target
  folder, say) and `renameat2(RENAME_NOREPLACE)` (not on every file system, some FUSE file systems for example).
- At start the service deletes part files of an aborted run (crash, power failure). A running receive holds its part file
  with `flock`; a held one stays, in case a second service uses the same folder. Rejected: an age limit (a slow transfer
  can become arbitrarily old) and the PID in the name (PIDs are reused).
- The service does not accept a file name with the part prefix from neighbors, otherwise the cleanup at the next start
  would take a finished file for a leftover. The "Received" list of the interface does not show part files.
- Rejected: a separate subfolder for part files. It would stay in the user's folder for good, and a file of the same name
  that a neighbor sent earlier would have blocked it.

### peers.json (S38)

- An invalid `side`, `side_there` or an unknown `edge` value aborts loading, with file and machine in the message, as with
  config.json. Before, an unknown mode counted as "like all" (open in seamless mode, then) and an invalid side as
  "bottom".
- `Add` and `Update` store nothing that would fail on reading; otherwise a single entry would lock the whole file for all
  processes. The store without a file (tests, demo) stays lenient.
- `edge.KindFor` also treats an unknown own mode as **locked**. With the check on reading it no longer gets there; if it
  does, the edge stays shut.
- Consequence: A hand-damaged entry stops the service at start (systemd shows the message), and a running service keeps
  the old state on `Reload`. `seamwalk unpair` then needs the correction by hand first, too. That is intended: the case is
  reachable only by hand editing, and a clear abort is better than a silently open edge.

## Check

`internal/node/files_test.go` (`TestSafeNameNeverStartsWithDash`, `TestReceivedFilesPrivateRegardlessOfUmask`,
`TestFileArrivesUnderPartNameUntilComplete`, `TestStalePartsRemovedAtStart`), `TestPeersFileRejectsInvalidSideAndEdge`
in `internal/trust/`, `TestUnknownPeerEdgeStaysClosed` in `internal/edge/`; ledger rows `file-storage`,
`trust-list-names` and `edge-mode` with mutations.
