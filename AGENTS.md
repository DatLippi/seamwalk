# AGENTS.md – seamwalk

## What it is about

seamwalk shares mouse, keyboard, clipboard, files and dictation between Linux machines. The mouse and keyboard are carried
by our own input core (`internal/input`, `internal/visit`, `internal/wire`); lan-mouse is superseded and is installed nowhere.
The code came out of a rebuild with the 100x process (working copy `seamwalk-100x`, private) and was moved here.
The repo is public (since 2026-12-08, v0.1.0): session logs (`sessions/`) stay local and are gitignored,
CI and security checks live in `.github/workflows/`, and the check before switching to public is
`vor-veroeffentlichung.sh` from the filing template `oeffentlich` (both names belong to the owner's filing tools). <!-- german-ok: names of external tools -->

## Rules

- Built for everyone: every common Linux desktop, home network as the default. Tailscale is a network mode; the code
  does not assume it anywhere.
- Everything desktop-dependent (pasting, clipboard, pointer, audio, notification) sits behind an adapter in
  `internal/desktop`, detected at start. New desktop = new adapter, no special case in the core.
- Connections only between paired machines: TLS 1.3 with mutual checking of the fingerprints
  (`internal/channel`; session tickets off on both sides, because a resumed session skips `VerifyPeerCertificate`); pairing by a 6-digit code with CPace (`internal/pairing`).
- CPace is our own `internal/cpace` (draft-irtf-cfrg-cpace-21, CPACE-RISTR255-SHA512, initiator/responder; group math
  only from `gtank/ristretto255`). Its tests reproduce the draft's appendix A.1 and B.3 byte for byte; ledger row
  `cpace-draft`. msgA = lv_cat(sid, Ya, ADa) with a random 16-byte sid from the joining machine, msgB = lv_cat(Yb, ADb),
  CI = lv_cat("seamwalk-pair-a", "seamwalk-pair-b", "seamwalk/3"); both sides put the protocol version "seamwalk/3"
  into their associated data (ADa of the joiner, ADb of the waiter) and check it in the other side's message before any
  key is derived (`checkVersion` in `internal/pairing/protocol.go`). A change to the draft or the wire format needs a
  new version in CI and AD. 0.6.0 used a CI with German role labels and "seamwalk/2" and empty associated data; up to
  0.5.0 seamwalk used `filippo.io/cpace` (draft-haase-cpace-01, 48-byte msgA, `oldMsgALen`). The waiting machine names
  such a peer (`errOldPeer`: "runs seamwalk 0.6 or older", no failure counted, `TestOldPeerIsNamedAndCostsNoFailure`),
  and the joining machine names an older waiter the same way. Decision `docs/decisions/2026-12-21-cpace-draft21.md`.
- Standard building blocks are open source; Superwhisper only as an optional add-on adapter.
- No data from the owner's machines (hostnames, IPs, tailnet names) in code, tests or docs. Examples are called
  `machine-a`, `machine-b`, addresses come from 192.0.2.0/24.
- Everything is English: code, comments, commands, output, the interface, config and peers files, the protocol
  (request kinds, meta keys, values), tests, scripts and docs. `docs/plans/`, `docs/decisions/` and `docs/reports/` are
  the main variants; the German originals in `docs/plaene/`, `docs/entscheidungen/` and `docs/berichte/` are kept as
  an archive and are not updated. New docs are written in English only. `scripts/check_english.py` (run by
  `./check.sh`) enforces it: it reports every line with an umlaut, a sharp s or an unambiguous German word, except in the
  places on its allowlist (`ALLOWED`: the German README translation, the German doc archive, released `CHANGELOG.md`
  entries, `internal/legacy/`, `cmd/seamwalk/renamed.go` …) and on lines that carry the marker `german-ok` (for a
  test that feeds an old peer's message, or an old name in the upgrade notes). The only other language files are the
  README translations (`README.de.md`, `README.es.md`, `README.pt-BR.md`). Decision
  `docs/decisions/2026-12-21-english-only.md`.
- One vocabulary for users (GUI, CLI output and help, tray, demo, README and its translations):
  "edge" is where the mouse crosses and "edge mode" its setting; "transition" and "strip" do not
  appear in user-facing text ("strip" only in code comments about the layer surface); "neighbor" = paired machine,
  "machine" = any computer; "visit" and "seat machine" are explained in the map legend (the fold "What do these mean?" under the map). Straight quotes, and every
  sentence ends with a period.
- Input: `internal/input` (interface `Backend`, `Fake` for tests) and `internal/input/wayland` (Hyprland/wlroots:
  layer-shell strip, pointer constraints, virtual pointer/keyboard). New desktops = new backend. The core stays
  free of Wayland. Decision `docs/decisions/2026-12-08-own-input-core.md`, plan
  `docs/plans/2026-12-08-own-core.md`.
- KDE and GNOME: `internal/input/ei` speaks the EI protocol (libei) in pure Go, as receiver (capture) and sender
  (injection); `ei/frame` is the message format, `ei/eistest` a fake compositor side for tests. `internal/input/portal`
  holds the two portal sessions (RemoteDesktop to inject, InputCapture to capture) with consent, one-use tokens
  (`portal.json`, 0600, in the settings folder) and the lock state; `portal/portaltest` is a fake KDE or GNOME on its own
  D-Bus. It receives a visit (`inject.go`) and sends one (`grab.go`), both over the barriers of `edges.go`. The service
  uses it on KDE and GNOME when the wlroots protocols are missing (`usePortal` in `cmd/seamwalk/daemon.go`). Next: step 7
  of `docs/plans/2026-12-28-kde-gnome-backend.md`. Decision
  `docs/decisions/2026-12-28-portal-backend.md`; ledger rows `ei-frames`, `ei-held`, `portal-ready`, `portal-token`,
  `portal-held`, `portal-way-back`, `portal-send`, `portal-consent`.
- The desktop asks only after the user agreed in seamwalk (`input.Asker`: `Consent`, `Ask`). The agreement is the key
  `agreed` in `portal.json`; a refusal in the dialog removes it, so no login brings an unexplained dialog. `Ask` also
  starts anew after a refusal, a switch-off or giving up, without a restart. Ways to it: `seamwalk setup --mouse`
  (`cmd/seamwalk/mouse.go`), ctl `mouse`, POST `/api/mouse` (banner on every page), the tray menu. What to click stands
  once, in `consentSteps`; its quoted words were compared with the real dialogs of Plasma 6.8 and GNOME 51. A stored
  permission that takes longer than `times.restore` (3 s) counts as a dialog on the screen. `portal.Probe` looks at the
  portals for `check` without opening a session.
- A backend whose access comes and goes implements `input.Readier`. While it is not ready, `node.watchReady` ends every
  visit, the ping says `input=no` with `input_reason` (cleaned, at most `maxReason` characters; shown by `status` and under
  the map) and the `input` handler refuses; each change, of the reason too, is pinged at once. An `Inject` error ends
  the visit. Ledger row `input-ready`.
- "Who has the mouse" has one owner per visit: `internal/visit.Controller` (sender and receiver, emergency-brake key,
  ping, edge strip on the receiver). The service (`node.onVisit`) only mirrors that as `active`.

- Interface: `internal/gui` (web server on 127.0.0.1, page from `internal/gui/web/` via `go:embed`, no build system,
  no framework, nothing from outside) talks through the interface `gui.Backend`; `cmd/seamwalk/gui.go` implements it with
  the existing functions of the commands (`arrangePeer`, `unpairPeer`, `storePeer`, `joinWithSides`), so the terminal and
  the interface share the same logic. The icon in the system tray is `internal/tray` (StatusNotifierItem
  and dbusmenu via `godbus`, no cgo); its menu ends with "Quit tray", which cancels the context of `cmdTray` and so stops
  the tray and its interface server (the unit restarts only on failure). Decision `docs/decisions/2026-12-08-gui.md`.
- Settings page: every control gets `aria-labelledby`/`aria-describedby` from its row title and text (`row()` in
  app.js); a new control type must be found by its `querySelector` there. A value outside the choices of a select
  (`fake`, set by hand) is kept as an extra choice, so saving does not lose it; `fake` is never a regular choice.
- `config.Load` fills an absent or empty `name` with the cleaned host name and saves it, like a missing file;
  any other invalid value is returned as "PATH: key …" (`TestLoadFillsMissingNameAndNamesFileOnError`).
- `seamwalk COMMAND --help` prints the usage line, the command's sentence from the command table (`describe`), any
  further usage lines and the flags (`TestCommandHelpSaysWhatItDoes`).

## Checks

- `./check.sh` (`gofmt`, `go vet ./...`, `go test -race ./...`, the workflow script tests `scripts/test_*.py`, the
  English scan `scripts/check_english.py`, build, `seamwalk demo` in its own settings folder, `tests/two-services.sh`,
  `tests/mesh-services.sh`, `tests/headless.sh` when sway and xkbcli are installed, `tests/headless-portal.sh` when podman
  and its image are there, `makepkg --printsrcinfo` when makepkg is).
- Unit tests run against simulations (fake desktop, `input.Fake`, fake dictation). The Wayland backend runs in
  `tests/headless.sh` on headless Sways and through the live test (`SEAMWALK_LIVE=1`), which grabs the real mouse and keyboard. A service with `desktop: fake` takes
  `input.Fake`.
- Every test service (`start` in `internal/node/node_test.go`) runs its own ping loop, and every changed net report
  kicks one more round 0.7 s later (`kickNet`). A test that depends on the exact order of pings starts its services
  with `startQuiet` (only the test's own `PingAll` calls ping), as `TestActiveCounterNeverRunsOut` does (O872: under
  load a background round carried a counter from the previous round, which half a counter space later looked newer).
- Run `go vet`/`go test -race` before every commit; `verify/ledger.tsv` lists among others `visit-owner`,
  `frame-valid` and `keymap-travels` (mutations in `verify/edits/`; after changes to `visit`/`wire`, renew them with
  `100x verify mutate <id> --edits verify/edits/<id>.json`).
- `tests/headless.sh [scenario …]` runs the real Wayland backend and `visit.Controller` between two headless Sways
  (needs `sway` and `xkbcli`; scenarios keymap, hold, esc, back_and_forth, lock, monitors, corner, foreign_keymap;
  `RAW=1` prints each log). `foreign_keymap` runs `SEAMWALK_HEADLESS=1 go test -run '^TestHeadless' ./internal/input/wayland/`,
  whose tests start their own headless Sway under `HEADLESS_RUN` (broken keymap, include on a FIFO, descriptor count).
  `./check.sh` runs it when both are installed and otherwise prints that it skipped it (CI has no sway, so CI does
  not cover the Wayland backend). Each run uses its own folder under `$XDG_RUNTIME_DIR` (`swk.XXXXXX`, passed to the
  helper as `HEADLESS_RUN`) and stops only the PIDs it started. It never touches the real desktop.
- `tests/headless-portal.sh [scenario …]` plays visits between a real KDE and a real GNOME over their real portals, headless
  in Podman containers, both directions at once, in about a minute (scenarios back_and_forth, parked, corner, hold, esc,
  lock, monitors, stress; `reconnect` on request, it provokes the crash mutter #5327; `RAW=1` prints the logs). The first
  run builds the image (about 5 minutes, 3 GB, packages of one day of the Arch archive); `NEWEST=1` takes today's
  packages, once before a release. `./check.sh` skips it while there is no image; CI does not run it. In
  `tests/headless/portal/`: `run.sh` and `desktop.sh` (in the container), `seed.go` (stored permissions instead of the
  dialogs), `desktops.go` (the person at the desktop: mouse, keys, lock, monitors, never over the portals), `main.go`
  (the scenarios). A new version of a portal may store permissions in another form; then the check "ready without a
  dialog" fails first, and `seed.go` has to follow.
- `verify/history.tsv` is the verifier's append-only log: its rows from before 0.7 keep their German ids and texts and are never rewritten (the scanner allows the file); the current ids are in `verify/ledger.tsv`.
- Fuzz targets (`fuzz_test.go` next to the code; `go test ./...` runs only their seed corpus and `testdata/fuzz/`):
  `wire` FuzzRead, FuzzKeymapStream, FuzzKeymapRoundtrip, FuzzCheckKeymap; `pairing` FuzzReadFrame, FuzzServeOne;
  `config` FuzzLoad; `trust` FuzzOpen; `mesh` FuzzMergeFrom; `ctl` FuzzServeConn; `identity` FuzzLoad,
  FuzzValidFingerprint; `input/ei` FuzzRead; `tray` FuzzMenuEvent; `ui` FuzzClean; `cpace` FuzzExchange (in `cpace_test.go`). Run one longer with
  `go test -run '^$' -fuzz '^FuzzRead$' -fuzztime 10m -parallel 4 ./internal/wire/` (one target per call, at most four
  at once). A crash writes its input to `testdata/fuzz/<Target>/`: find the cause, fix it, commit that file. Not part of
  `./check.sh`; last long run in `docs/reports/2026-12-21-fuzzing.md`.
- `scripts/check_english.py` checks the whole repo (`--count` for numbers per file, paths to check only those files);
  `scripts/test_check_english.py` holds its tests. A new place that must stay German goes into `ALLOWED` with a
  comment saying why; a single line gets the marker `german-ok`.
- Before every commit, bring the docs and `floorplan/` up to date (rule A10).
- `main` is protected: force-push and deletion are blocked for everyone (ruleset `main-schutz`). A PR with green checks <!-- german-ok: GitHub ruleset names -->
  `check`, `secrets`, `workflows`, `translations-only` (ruleset `main-pruefungen`; whoever renames a CI job renames it <!-- german-ok: GitHub ruleset names -->
  there too, otherwise every PR waits for a check that no longer runs) is the only way in, for admins too (no bypass). Versions and CHANGELOG
  come from the release PR of release-please, so commit messages follow Conventional Commits. release-please runs with the repo secret `RELEASE_PLEASE_TOKEN` (fine-grained PAT) so its release PR triggers the required checks; when the PAT expires, renew the secret. release-please also
  writes the version into `cmd/seamwalk/main.go` and `PKGBUILD` (marker `x-release-please-version`,
  `release-please-config.json`, `.release-please-manifest.json`); keep the markers on those lines. Before 1.0, `bump-minor-pre-major` makes a breaking change (`feat!`) raise only the minor version (0.6.x → 0.7.0).
- Public repo: after every floorplan build, replace `"root":"/home/…"` in `floorplan/graph.json` and `floorplan/index.html`
  with `"root":null` (the local path does not belong in the repo). The build also rewrites `floorplan/.gitignore` with a
  German comment (keep it English: `.cache/` stays out, the map is committed) and inlines minified vendor code in which
  `scripts/check_english.py` finds false hits (`und`, `zu`, `ins`): end each such line with `/* german-ok */` and
  translate the local dark-mode comment, so `scripts/check_english.py $(git ls-files floorplan)` reports 0. These edits change inline scripts after the build hashed them, so last recompute the `script-src` hashes of the `Content-Security-Policy` meta tag from the current `<script>` contents, otherwise the browser blocks the map's scripts. Before the push, run
  `vor-veroeffentlichung.sh .` from the filing template `oeffentlich`. <!-- german-ok: names of external tools -->

## Pitfalls

- Upgrade from 0.6.0 (`internal/legacy`): up to 0.6.0 every key and many values in `config.json` and `peers.json` had
  German names, the map hints lived in `karte.json`, the lock files were `identitaet.sperre` and `peers.json.sperre`, <!-- german-ok: old 0.6 file names -->
  and the control socket was `steuer.sock`. `main` runs `upgradeSettings` (`cmd/seamwalk/upgrade.go`) before every <!-- german-ok: old 0.6 file names -->
  command except help and version: `legacy.Pending` looks for anything old without writing, `legacy.OldServiceRunning`
  dials the old control socket, and while a 0.6 service answers there the command fails with
  `errOldServiceRunning` ("restart it once: systemctl --user restart seamwalk seamwalk-tray"), because that service would write the
  old keys again. Otherwise `legacy.Migrate` (under an flock on the settings folder, because service, tray and a command often start at once after the update; `TestMigrateConcurrently`) rewrites `config.json` and `peers.json` atomically with the original's
  permissions, keeps each original once as `*.v0.6` (`legacy.BackupSuffix`), renames `karte.json` to `map.json` (an <!-- german-ok: old 0.6 file names -->
  existing `map.json` wins), removes the empty old lock files; `upgradeNote` turns its list into two short lines ("settings upgraded from
  seamwalk 0.6." and "Rewrote …, renamed …, removed old lock files; originals kept as *.v0.6.", naming only what
  happened; the lock files are one entry, `legacy.LocksRemoved`); an error is wrapped as "cannot upgrade the settings from 0.6: …". A symlinked `config.json`
  or `peers.json` is resolved with `filepath.EvalSymlinks` and rewritten at its target with the backup next to the
  target, so the link stays a link (`TestMigrateFollowsSymlink`). The service removes the 0.6 cache folders
  (`node.oldCacheDirs`) where it clears old recordings (`privateTempDir`, `TestOldCacheFoldersRemovedAtStart`). A current key
  that is already set wins over the old one; values that are not in a table (a machine name in `mic`) stay; a file that
  is not valid JSON stays untouched and is named. The package depends on nothing else in seamwalk. Tests
  `TestMigrateKeepsEverySetting`, `TestMigrateLeavesNoOldName`, `TestMigrateCurrentFolderUntouched`,
  `TestMigrateKeepsUnreadableFile`, `TestMigrateKeepsPermissions`, `TestOldServiceRunning`,
  `TestUpgradeSettingsRunsOnceThenStaysSilent`, `TestUpgradeSettingsWaitsForOldService`.
- Old command names: `cmd/seamwalk/renamed.go` translates the commands, flags and argument values of 0.6.0
  (`renamedCommands`, `renamedFlags`, `renamedValues`; a value only for the commands that take it and only where they take
  it: `valueAt` for the plain argument, `valueFlags` for `arrange --there` and `pair --side`, so a machine named `links`
  keeps its name; never for `send`)
  and prints a note on stderr (`noteRenamed`); they never show in help. `seamwalk check` names an installed unit that
  still calls the old daemon name and names that old command (`oldUnits`, `TestOldUnitIsReported`). 0.8.0 removes `cmd/seamwalk/renamed.go`,
  `cmd/seamwalk/upgrade.go` and `internal/legacy` together (with their tests and the `ALLOWED` lines of
  `scripts/check_english.py`).
- Protocol marker: every 0.7 ping carries meta `proto=3` (`pingMeta`). A 0.6.0 peer names the header fields in German;
  the client recognizes its answer (no `kind`) and returns `*channel.OldPeerError` ("runs seamwalk 0.6 or older –
  update seamwalk on both machines") instead of an empty success, and `serveConn` answers a 0.6.0 request in its own
  header format (`header0_6`, `writeHeader0_6`: "the other machine runs seamwalk 0.7 or newer") so the old side shows
  why nothing works; such a request reaches no handler. After one ping round the node shows that neighbor offline with
  `node.OldPeerReason` ("runs seamwalk 0.6 or older – update it"), its edge stays closed. Ledger row `old-peer-named`;
  tests `TestOldPeerAnswerIsNamed`, `TestOldPeerRequestGetsReadableAnswer`, `TestOldPeerIsNamedAfterPing`.
- Interface: the guard (`Server.guard`) depends on three things at once: the session header (`X-Seamwalk-Session`; for
  `/api/events` also `?s=`), the Host header, and for changes `X-Seamwalk` and Origin. There is no cookie (cookies are not
  bound to a port, another server on 127.0.0.1 would get it): `seamwalk gui` fetches a one-time ticket (POST `/api/ticket`)
  without ever sending the permanent key from `gui.json`: it sends a fresh nonce (`X-Seamwalk-Nonce`) and
  `gui.TicketProof` = HMAC(key, nonce) (`X-Seamwalk-Proof`), and uses the ticket only if the answer carries
  `gui.ServerProof` over the same nonce (other label, so a mirrored proof never counts). A stale `gui.json` (crash, SIGKILL)
  can point at a port another account has bound since; that program gets nothing usable and `seamwalk gui` starts its own
  server instead. `main` cancels its context on SIGHUP too (`signalContext`), so closing the terminal cleans up `gui.json`;
  a server removes `gui.json` on exit only while it still holds its own content (`removeIfUnchanged`). The browser opens
  `?t=TICKET`, the guard trades it once for a session and redirects to `/#s=SESSION`; the page keeps that in
  `sessionStorage`. Tickets live 2 minutes, at most 16 tickets and 16 sessions; `TestPropGuardNeverLetsUnauthorizedThrough`,
  `TestTicketNeedsProofAndServerProvesKey` and the ledger rows `gui-access` (server) and `gui-key` (command)
  secure that.
  Every answer, refusals included, carries `Cross-Origin-Resource-Policy: same-origin` and `nosniff` (set before the Host
  check), so foreign pages cannot embed page, script or icon to detect seamwalk (`TestGuardHeadersOnEveryAnswer`). The
  HTTP server comes from `gui.Server.HTTPServer` (`readHeaderTimeout`, `idleTimeout` 60 s) and deliberately has no
  `ReadTimeout`/`WriteTimeout`: uploads and the event stream run for as long as they need (`TestHTTPServerClosesIdleConnections`).
  New routes belong in `Handler()` and in the list of routes of that test. The page sets displayed content only via
  `textContent` (helper `h`), never via `innerHTML` with data; the only exception is the fixed icons in `ICONS`.
- Pairing card: the server keeps the end of a pairing attempt for `pairShown` (2 min), but the page shows it only in the tab
  that showed the code (`ownWait`, `sessionStorage` key `seamwalk-waiting`); a reload, a second window or an attempt from the
  terminal clears it with DELETE and starts at "Show code". Leaving the page clears only a success that is still shown
  (`resultShown`), never a newer waiting code.
- The interface check runs `seamwalk check` as a subprocess and reads its lines (`parseCheck`); if the character in front
  of a line changes (✓ ✗ ! · and `→` for a fix, `ui.Fix`, which `parseCheck` attaches as `fix` to the line above), update
  `parseCheck` and its test along with it. The page folds everything after the head "Limits" into a closed
  `<details>`; renaming that head needs the same change in `renderCheck`. "No desktop detected" is
  `desktop.ErrNoSession` (one sentence) with its fix `desktop.NoSessionFix` on its own line.
- Map cards: every card but this machine's carries a "•••" button (`moreButton`, aria-label "Actions for NAME") that
  opens `nodeMenu`; it stops its own pointerdown and Enter/Space, so it never starts a drag or opens the menu twice.
  Texts that point to the actions name that button. Below 150 px card width (`tight`) the cards drop the device icon and
  the offline reason, and `offLines` under the map says "NAME offline: reason" instead (`.net-stage.map-compact`).
- The interface saves settings only into config.json; the service reads them at start. The machine name is locked
  (it is in the certificate). The edge mode takes effect at once via the control socket.
- Uploaded files briefly sit in `~/.cache/seamwalk/uploads/up-*/` (not in `XDG_RUNTIME_DIR`: that is in memory)
  and are deleted after sending.
- Receiving a file: `handleFile` writes to `.seamwalk-part-*` (`node.PartPrefix`, 0600 via `os.CreateTemp`, held with
  flock) in the target folder and only after the last byte gives it its free final name (`keepPart`: `freePath` claims
  the name with an empty file, the rename replaces exactly that one, so nothing foreign is overwritten on any
  filesystem). `Run` deletes unheld parts at start (`RemoveStaleParts`), names with the part prefix are refused, and the
  GUI list hides them. `node.EnsureDownloadDir` (service and "Open folder") creates the folder 0700 whatever the
  UMask and tightens the default `~/Downloads/seamwalk` to 0700; a folder set in `downloads` keeps its permissions.
  `SafeName` trims spaces and dashes alternately until nothing changes (`- --x` must not become `--x`).
- The page for a trial in the browser: `seamwalk gui --no-window --stay` with its own `SEAMWALK_HOME` and
  `desktop: fake`; the line `gui` in `tests/two-services.sh` checks key, arranging, uploading and the check without a browser.
  If Chrome or Chromium is installed, it also opens all five pages headless (`#s=SESSION&/route`, own profile folder per
  page) and fails on "null", "undefined", "NaN" in the text, on an empty `#page` and on a page error (app.js writes it to
  `data-page-error` on the root element). `replaceChildren` and `append` drop null children (patched at the top of
  app.js), so `cond ? el : null` is safe everywhere. `/api/find` answers a failed search with 200 and `{error}`.

- go-wayland (2023) is not thread-safe and writes strings with the wrong length. That is why all Wayland runs through
  `internal/input/wayland/wl` (`Session.Mu`, own `Loop`, `PutString` workaround). Handlers run while the lock is held and
  may fill the channel `Events()` only without waiting (buffer 4096; on overflow `Dropped()` counts).
- go-wayland hands over only the first file descriptor of each socket read and gives it to the message whose header was
  read; further ones that arrived with it stay open, and an fd event that is not first in the compositor's batch gets -1. So the backend keeps exactly one `wl_keyboard` per connection (`b.kb`, also
  used for the initial keymap in `Open`): a second one received every keymap change alongside and leaked one
  descriptor plus the compositor's keymap file each time (`TestHeadlessKeymapSwitchDoesNotLeakFds`).
- `internal/input/ei`: every capture ends with exactly one `Stop`, also when the device disappears or the connection
  breaks, and input outside a capture is dropped, so the core never waits for an end that does not come. The sender
  counts held keys and buttons per device; `ReleaseAll` and `Close` let them go. File descriptors travel beside the
  byte stream and are claimed in order; `frame.Reader.Close` closes those nobody claimed. The handler runs without a
  lock and may call the sender. `eistest/libei_test.go` checks the fake against the real client (`ei-debug-events` of
  libei) and is skipped where that is missing (CI), so run the tests once on a machine with libei after changing the fake.
- `internal/input/portal`: all state belongs to the goroutine of `worker.life`; everything else posts functions to it
  (`do` does not wait, so a result travels over a channel). A session that ends is judged only after `settle` (1 s),
  because GNOME closes the sessions 10 to 300 ms before it reports the lock: locked means come back after the unlock,
  otherwise the user switched it off, and it stays off until they agree again (`Ask`) or the service restarts. KDE closes the session before it
  answers a refusal, so a session closed while it is being opened counts as refused. A token is gone from the file before
  it is used (`tokens.take`); an unknown lock state counts as locked. KDE leaves the box "Allow … without asking next
  time" unticked in the capture dialog; without it there is no token and it asks at every start (log and `check` say so).
- Way back on KDE and GNOME (`internal/input/portal/edges.go`): a pointer barrier always captures, so `activated` releases
  at once and emits `Cross` with `Event.Watch` (nothing is captured; `visit.onCross` ignores it once the visit is over).
  Found on Plasma 6.8 and GNOME 51:
  - KDE's `Disable` does not disable. Only `SetPointerBarriers` does, also with an empty list, and it sends `Disabled`
    before its reply (`placed`). Every `GetZones` there adds one more `ZonesChanged`, so the zones are kept (`edges.zones`).
  - After our own `Release` neither desktop sends `Deactivated`; the end of the capture is the EI stop with the same number
    (`session.stopped`). Without it within `times.release` (1 s) the D-Bus connection is cut (`errHolds`).
  - GNOME ignores a pointer that already lies on a barrier when it is set, so `Warp` waits until the way back stands
    (`waitEdge`, at most 1 s, below `deadAfter`). GNOME can report the entry's own jump as a touch: one within
    `times.entry` (100 ms) after the entry is no way back.
  - GNOME's hot corner also holds a pointer that was pushed into it: the first jump out moves along one axis only. So
    `injector.land` jumps twice to the same point (`parked` in `tests/headless-portal.sh`, "jump" in `visit_test.go`).
    If a capture swallowed the jump (`edges.jumped`), it comes again once that capture is over: the place given with
    `Release` is a single jump too. Seen on a fresh login, where the pointer starts in that corner.
  - GNOME's hot corner has its own barrier on the topmost 32 px at the left and wins there. Entries keep 48 px from the
    ends of the edge (`corner`); a visitor who moves into that corner gets back only a bit further down.
  - GNOME sends motion with NaN when a visitor enters: `frame.Float` reads NaN and infinity as 0.
- Leaving KDE and GNOME (`internal/input/portal/grab.go`, `holds` in `edges.go`): the capture of an `EdgeGrab` side stays
  until `Ungrab`. Found on Plasma 6.8 and GNOME 51:
  - The input (EI) arrives before `Activated` (D-Bus) says which edge it was; `grab.early` keeps it until then.
  - Every capture that began ends with exactly one `Lost`, also after our own `Ungrab`, so the core never believes in a
    capture that is gone. `Lost` always finds a place in the channel (`spare`); any other event that finds none ends the visit.
  - GNOME reports no modifiers with the captured keys, but the RemoteDesktop connection of both desktops reports them all
    the time, also during a capture. KDE reports them with the keys too; then only those count (`grab.own`). On GNOME a
    letter waits up to `times.mods` (30 ms) for the modifiers of the key before it, or a fast Shift would get lost.
  - A drag does not cross. The desktop does not say that a button is held at the touch, and it never sees the button go up
    during the capture: a dragged window would stick to the mouse. So a button that goes up without having gone down ends
    the visit, and `injector.drop` presses and releases it over here (a release alone both desktops ignore).
  - A letter key held while crossing arrives over there as pressed, because its repeat looks like a press.
  - New barriers end a capture, so `watch` waits for its end. If the core takes nothing for `times.stall` (2 s), the
    screen locks or a session goes, the worker gives the mouse back by itself.
  - If one device goes away (EI stop without `Deactivated` within `times.rearm`), the desktop still holds the others:
    `holds` releases them. KDE ignores the number in `Release`, so never send one for a capture that is surely over.
  - Two programs with a barrier on the same edge: the first one gets the mouse. For a test, stop the other one.
- In both directions there, no barrier stands while the screen is locked, and the injector is shut (`injector.set`),
  because KDE captures and types on its lock screen too.
- `verify/edits/`: an edit that does not compile counts as caught although no test ran. Build every new edit once
  (`go build -overlay`) before trusting the score.
- `portaltest` starts its dbus-daemon with its own config without service folders. With the standard session config the
  test bus would start the real portal of the machine it runs on.
- The live test `SEAMWALK_LIVE=1 go test ./internal/input/wayland/` moves the real pointer; without the variable it
  does not run.
- Edge strip at least 8 px: the pointer reaches only width−3. Entry just behind the edge (1.5 %), otherwise the strip
  triggers again at once.

- Failure paths of a visit: an edge opens only toward a neighbor that answered the last ping and reports `input=yes` in
  the ping (`sideOpen`, `online`, `canInput`); a dial error sets it to offline. `visit.dialTimeout` 1.5 s,
  `pingEvery` 0.5 s, `deadAfter` 2 s; `forward` never blocks (a full queue on a key ends the visit). If `vis.Run`
  ends, the service ends with an error and systemd restarts it. On the receiver the Run loop never waits for the
  sender either: `sendReturn` writes the return frame in a goroutine, and every write to the sender goes through
  `writeReceiver` with a `writeWait` deadline (`TestReturnDoesNotWaitForSenderThatStopsReading`). `inject` holds
  `r.kmu` across `Backend.Inject` and drops events once `endReceive` set `r.ended`, so no injected key stays down
  (`TestNoKeyStuckWhenVisitEndsDuringInject`).
- Receiver's emergency brake: `seamwalk refuse [NAME] [--minutes N]` (ctl `refuse`, `node.RefuseVisits`,
  `visit.Controller.Refuse`) ends the visit of NAME at once and makes `Accept` refuse it until then; `pingMeta(to)`
  tells the refused neighbor `input=no`, so it closes its edge (pinged at once and again when the time is up).
  The return strip alone refuses nothing: the receiver cannot tell the visitor's motion from its own mouse. In memory
  only; a restart lifts it. Decision `docs/decisions/2026-12-21-refuse-visit.md`.
- Emergency brake: the configured key (`brake_key`, default Pause) and three Esc within 1 s (`brake_esc`, default on; `visit.forward`, text in `BrakeText`);
  `check` and `setup` name it. A seat machine without a visit holds the mouse against any foreign claim
  (`learnActive`).
- Chain A → B → C: `endReceive` also ends the forwarding by B ("predecessor gone"), otherwise B would stay hooked to C after
  an emergency brake or a line failure on A; test `TestChainEndsWhenFirstVisitEnds`.
- Monitors: `wayland/outputs.go` reads position and size via xdg-output; strips go to the outermost monitor of their
  side (`OuterOutput`), `WarpPoint` converts the entry there. Without xdg-output it keeps the behavior for one monitor.
  `trackOutputs` follows plugging and unplugging through `Session.OnGlobal`; with xdg-output v2 the update ends with
  `xdg_output.done`, so both done events count. Strips are rebuilt at once, during a visit only after it
  (`rebuild`). Checked headless (`tests/headless.sh monitors`), not on a real multi-monitor setup.
- Pointer lock: Sway grants the lock only once the strip has keyboard focus, and reports the leave of the previous
  visit late. Losing the lock therefore does not end a visit at once: `watch` waits `lockGrace` (400 ms), asks once
  more, and only then reports the loss; keyboard enter re-requests the lock (`relock`). `gen` discards stale timers.
- Keyboard layout: the sender sends its XKB keymap right after entry (kinds 9/10, `wire/keymap.go`), only to
  neighbors whose ping says `keymap=yes` (`canKeymap`). The receiver sets it on its virtual keyboard and returns to its
  own (`UseKeymap(nil)`) after the visit. The backend's own keymap is only updated while `foreign` is false, otherwise
  the keymap event of the foreign one overwrites it. In `visit` the controller owns the keymap state (`kmMu`,
  `foreign`; lock order `kmMu` before `mu`): every new visit starts on the own keymap (reset in `Accept`), a replaced
  visit can no longer apply its keymap, and the reset after the last visit happens under the same lock as the idle
  check (`TestReplacingVisitWithoutKeymapRestoresOwn`, three machines).
- Foreign keymaps: the compositor compiles a virtual keyboard's keymap synchronously in its main loop and drops the
  whole Wayland connection on a compile error (wlroots: "no memory"), and libxkbcommon follows `include` paths, also
  absolute ones (a FIFO there froze Sway). So the receiver takes one keymap per visit, only before the first other
  frame after entry (`receiver.kmShut`, `TestOnlyOneKeymapPerVisitRightAfterEnter`); `wire.CheckKeymap` refuses
  include, augment, override, replace and alternate as whole words anywhere in the text (case-insensitive; compiled
  keymaps never contain them, keysyms like `includes` stay allowed); and `Backend.UseKeymap` passes a foreign keymap
  to the compositor only after `xkbcli compile-keymap` compiled it (`keymapcheck.go`: no include path, empty
  environment, 2 s deadline, outside `Session.Mu`). Without `xkbcli` no foreign keymap is taken (cgo is off, so there
  is no libxkbcommon in the process); `check` warns. A keymap equal to the own one or the one already on the virtual
  keyboard is not sent again, the last vetted one is not checked again. A refused keymap only logs; the visit types
  with the own keymap.
- Per-transition edge mode: `trust.Peer.Edge` (`edge` in `peers.json`, empty = like all) overrides `config.edge`
  for the way from here to that neighbor; `locked` exists only there (`config.ValidPeerEdge`). An unknown `edge` or an
  invalid `side`/`side_there` in `peers.json` stops loading with file and peer named (`trust.checkLayout`, also
  before `Add`/`Update` write), and `edge.KindFor` treats an unknown mode as `locked`, never as open. `edge.Mode.Allowed`
  opens regardless of mode only the way back to the neighbor this machine is receiving a visit from
  (`receivingFrom`); `locked` applies to the seat machine too. `sideOpen` passes "" because `visit.Controller` keeps the
  return strip itself (EdgeWatch) and `visPrev` lags behind it (Notify comes after Refresh); only `Status` passes
  `visPrev.ReceivingFrom`. The mode applies only outgoing: an incoming visit is accepted whatever the mode
  (decision `docs/decisions/2026-12-20-seat-from-ping.md`). `edge switch` in
  seamless mode only switches the general mode to `toggle` when no transition has its own `toggle`; otherwise
  the key toggles just those. Set via `seamwalk edge MODE --neighbor NAME`, ctl `edge [MODE, NAME]`, GUI POST
  `edge {what, neighbor}`; property row `edge-mode`.
- go-wayland panics on events for objects already destroyed (e.g. keyboard leave for a destroyed strip);
  `wl.Session.dispatch` recovers and counts them in `Discarded`.
- Clipboard: `PreferMime` takes text before image (table cells offer both). Only `desktop.Transferable` types (text/…,
  image/…, not `text/uri-list`) are sent, and `handleClip` refuses every other type: a file list pasted in a file
  manager would move files there. `Clipboard.Read(ctx, max)` goes through `readTool`: at most `max` bytes
  (`clipboard_max_bytes`, then `ErrTooBig`, which the service shows as a notification) and `readTimeout` (10 s) per
  query, so a selection owner that never answers cannot stop sharing; ledger row `clipboard-read`.
- Keyboard shortcuts: when capturing, the backend requests `zwp_keyboard_shortcuts_inhibit_manager_v1` for the strip
  (`proto/inhibit`, generated with `go-wayland-scanner`); `check` reports if the compositor does not offer it.
- Frame format of the input stream (`internal/wire`): 2 bytes length, 1 byte kind, big-endian, at most 64 bytes; NaN,
  infinity and edges > Bottom are rejected, shares are clamped to 0–1. New kinds need a test in `wire_test.go` and a
  mutation in `verify/edits/frame-valid.json`. Kind 9 carries a piece of the gzipped keymap (1–63 bytes), kind 10
  ends it with the packed length; `KeymapAssembler` accepts it only if the length matches and the result is an XKB keymap.
- "Who is active": the sender sets `active` to the target; the receiver reports to the other neighbors (not to the
  sender, otherwise a late report overtakes the way back) and only as long as the visit runs; when the mouse comes back,
  the sender reports to everyone. `setActive` counts `activeSeq` up only on a real change.
- `pairing.ServeCheck` closes its listener on every path, also after success: the GUI pairs a
  second machine on the same port right after the first (`TestRightCodePairs` listens on the port again).
- The pairing protocol reads the first message first and only then checks the state – otherwise the waiting machine
  closes before the other one has written (broken pipe instead of a clear message).
- `ServeCheck` takes connections side by side until their first message (`MaxPendingPerHost` = 8 per sender, IPv6 per
  /64, `MaxPending` = 64), then one at a time (`turn`), so a silent stranger blocks nobody and nobody guesses twice at once.
  Only a real guess costs a failure: an invalid first message (`noGuess`) does not, and noise is reported once per
  sender (`maxNoiseReports`), so the attempt list stays short. A refusal after a proven code costs no failure but counts
  toward `MaxRejections` (6, `Session.Reject`). Canceling closes the running connection, `serveOne` checks `ctx` right
  before `Finish(true)`, and `ServeCheck` returns only after every handler ended (no `onAttempt` afterwards); the GUI
  waits for `pairRun.done`. Ledger rows `pairing-strangers`, `pairing-session`.
- Proof of key in the hello: each side sends its certificate (`certificate`) and an ECDSA signature (`proof`) over
  `proofBinding(cpaceKey, role)`; the other side checks port, that the fingerprint is the certificate's, that it is not its
  own, and the signature (`helloWire.verify`). A code knower therefore cannot register a neighbor's public fingerprint.
  The own `Hello` carries `Cert` (`json:"-"`); without it no proof is sent, which is what 0.3.3 and older do: they get a
  refusal naming an older version instead of hanging (`TestPeerWithoutProofGetsClearMessage`, ledger row `pairing-proof`).
  Reasons that come from the other side are cleaned with `ui.Clean` on receipt (`Rejected.Reason`).
- The code never goes on the command line (`/proc/<pid>/cmdline` is readable by every account): `pair --code` is
  refused with a hint; the prompt reads stdin, also without a terminal (`echo CODE | seamwalk pair ADDRESS`, as in
  `tests/two-services.sh`).
- Pairing saves only after both sides agree: after the hello of the waiting machine, the joining one sends a sealed
  confirmation (third key from HKDF; each key seals exactly one message), and the waiting machine answers with a receipt byte.
  New messages in the protocol need their own key.
- `seamwalk check` and `neighbors` ping without meta. `handlePing` learns endpoint, seat, active and the capabilities
  (`input`, `keymap`, `corner`) only from a ping that carries `input` (every service sends it); a bare ping
  only marks the sender online (`TestBarePingKeepsCapabilities`, ledger row `bare-ping`).
- A neighbor's address and port are learned by the service from its ping (sender IP, `port`); in tests this is always 127.0.0.1.
  After three missed pings `noteMiss` asks mDNS/Tailscale and probes every find under the name at once
  (`probeFound`, `Client.CallAt`, at most `maxProbes`); only an address that answers with the stored fingerprint is stored,
  so fake entries ahead of the real one do not keep it away (ledger row `address-recovery`).
- The waiting side also checks the side during pairing (`pairCheck`): if the opposite side of the proposal is already taken
  there, it refuses and names the matching `--side`. The hello of the joining machine carries `side` for this.
- One neighbor per edge, enforced in `trust.Store`: `Add`, `Update` (when the side changes) and `SetSide` check under
  the file lock and return `*trust.SideTakenError`; loading refuses a missing or unknown `side`. Code that
  moves a neighbor uses `SetSide`, never a check followed by a separate write. A peers.json of an older version may
  still hold two on one edge: `sidePeers` takes the first by name for both target (`neighborSides`) and release
  (`sideOpen`), and `SideConflict` names the other in `check` and the log.
- `seamwalk arrange` refuses an occupied side (as `pair` does); on a ping each neighbor reports with `side_of_you` and
  `side_time` where it sees the requester and since when. If that differs, the newer setting applies: the machine with the
  older one takes it over at the ping (`noteSideDrift`); if the time is missing, `neighbors`, `check` and the log warn.
  `noteSideDrift` and `handleArrange` never move a neighbor onto a side another one holds (`trust.Store.SetSide` refuses it under the file lock); if the neighbor
  refuses (`*channel.RemoteError`), `Arrange` takes the local change back. If the newer setting cannot be taken over
  (side taken here), `SideMismatch` names the command for the other machine, the ping answer carries
  `side_refused=yes`, and the machine that set it keeps a hint (`drift`, status field `drift`, shown on the map
  card) instead of assuming it will settle (`TestRefusedDriftIsReportedBack`).
- Across a corner: `trust.Peer.SideThere` (`side_there`, empty = opposite side) is the edge over there; `Peer.There()`
  gives it. Only toward a neighbor whose ping says `corner=yes` (`takesCorner`), otherwise it would turn the arrangement
  back. The visitor's entry edge comes from the receiver's own arrangement (`visit.Accept`, `sideOf`), not from the frame.
  Decision `docs/decisions/2026-12-09-across-a-corner.md`; ledger row `layout-corner`.
- Foreign text (mDNS and Tailscale names, refusal reasons, remote errors, file names, transcripts, notifications) goes through
  `ui.Clean` (control and C1 characters and Unicode format characters out, except ZWJ/ZWNJ; U+2028/2029 become spaces);
  `desktop.NotifyArgs` escapes `<`, `>`, `&` in the body (notification servers read body markup, the summary is plain
  text) and ends options with `--`; the tray's `notify` uses it too. There is no remote request that types text; only a
  visit types on another machine. Every transcript, remote or local (the own backend may transcribe the recording of a
  mic neighbor), goes through `typedText` in `finishDictation` before it is typed. `ydotool` (KDE/GNOME) gets only ASCII
  (`cmdTyper.asciiOnly`, `ErrNotTypable`; its key table reads bytes from 0x80 as signed); such a transcript goes into
  the clipboard with a note instead, and `DictationResult.Clipboard` makes the command, page and tray say so (ledger row
  `type-ascii`).
- Limits (O356): `channel.MaxPendingPerHost` (8 connections before the header per sender: IPv4 address, IPv6 /64, or the
  full address of a paired machine, so a stranger only locks out itself and its /64; a paired machine whose address
  changed counts as a stranger until a ping from the new address gets through, `handlePing` learns it) and `MaxPending` (512 for all strangers
  together; addresses of paired machines from `trust.Peer.Addr` do not count toward it, `pairedAddr`), after the
  header `MaxLivePerPeer` (16 connections per fingerprint: before the header, requests and streams together; the next
  one gets the error "too many open connections from this machine") and `BodyIdle` (30 s progress deadline for every read of the
  payload and every 64 KiB of the answer, `payload`, `writeWithin`), `node.MaxFile` (16 GiB) and `DiskReserve` (1 GiB)
  via `reserveDisk` (under `diskMu` it checks `fitsOnDisk` against free space minus what running transfers still write,
  counted by `countingWriter`, and allows at most `MaxFilesPerPeer` = 4 files per neighbor at once; ledger row
  `file-space`). Per-neighbor brakes in `internal/node/brakes.go` (ledger row `rate-brakes`): `lock` at most once per
  `LockEvery` (3 s, later ones get an error), endpoint and seat from incoming pings stored in one write at most once per
  `PingLearnEvery` (10 s, `learnFromPing`; the next ping brings a skipped change), file notifications combined per
  `FileNoteEvery` (`noteFile`/`flushFileNotes`), and "refused" log lines at most once a minute per sender (IPv6 per
  /64) with the count skipped, at most `rejectLogHosts` senders remembered. `Serve` treats EMFILE/ENFILE from Accept as passing (`acceptCanWait`, backoff
  up to 1 s) instead of ending the service. `listenHost` returns an error instead of falling back to all interfaces. The
  control socket is refused unless the folder is 0700 and the socket 0600, and answers only the own user (`SO_PEERCRED`).
  The units set `UMask=0077`; the service unit also sets `NoNewPrivileges`, `LockPersonality`, `RestrictRealtime`,
  `RestrictSUIDSGID` and `SystemCallArchitectures=native` (no namespace options: in user mode they need unprivileged
  user namespaces). The tray unit stays at `UMask` because the browser and file manager it starts inherit every
  restriction (snaps fail under `NoNewPrivileges`). Helpers the service runs must not need setuid. Decision
  `docs/decisions/2026-12-21-supply-chain-and-unit-hardening.md`, ledger row `units-hardened`.
- `seamwalk unpair` sends the neighbor "farewell" (`handleFarewell`), so that it forgets us too. If it cannot confirm
  that a running service reloaded (no `XDG_RUNTIME_DIR`, or `reload` gets no answer), it returns `*staleService` (exit
  code ≠ 0, the GUI shows it); the neighbor is forgotten anyway, and `pingLoop` rereads `peers.json` every `PingEvery`
  (15 s, `syncStore`, which also forgets peers from `TakeGone`). Ledger row `unpair-service`. The joining machine
  tries the remaining sides itself if the person chose none and the side is taken (`sideClashMark`).
- `send` without `--to`: active neighbor, otherwise the only one, otherwise the last one visited (`lastVisited`).
- The user units come from `Unit()`/`TrayUnit()` and live in `contrib/systemd/` too; `TestSystemdUnitsMatchContrib`
  keeps both equal except for comment lines, so change them together. The service unit runs `seamwalk daemon`. Sway and
  Hyprland without uwsm do not start `graphical-session.target` – `setup` and `check` say so.
- Clipboard entries of the type `x-kde-passwordManagerHint` (password managers) are never read by the adapter (`desktop.IsSecret`).
  Types and data come from separate `wl-paste`/`xclip` calls, so `readChecked` asks for the types again after the data and
  drops the copy if they are secret now or differ (`ErrSecret`, `ErrChanged`); the watcher reports the new content anyway.
- Transcription: `transcribeLocal` takes `transcribeRun` (one transcription at a time, own dictation included);
  `handleTranscribe` first takes a place via `takeTranscribeSlot` (1 running + `TranscribeQueue` = 2 waiting, at most one
  place per neighbor in `transcribeBy`, so one neighbor cannot fill the queue with silent requests) without waiting and
  refuses otherwise ("the transcription queue on … is full" or "a transcription for … is already waiting or running"), before it reads the WAV. It runs with
  `r.UntilHangup(ctx)`, so the backend process ends when the neighbor closes the connection. A request handler's own
  `ctx` is the service's and does not end with the connection; long work for a neighbor belongs under `UntilHangup`
  (call it after reading the body). `UntilHangup` clears the connection's read deadline after draining the body, before its
  watcher reads: a progress deadline on the body would otherwise cancel every transcription (and every waiting one)
  that takes longer than the deadline (`TestUntilHangupOutlastsReadDeadline`). Code that sets a read deadline after
  that point would end the watcher. If the body arrived incomplete (`bodyLeft`), `UntilHangup` returns an ended context
  and starts no watcher, because `serveConn` still drains the same `bufio.Reader` (`TestUntilHangupEndsAtOnceOnTruncatedBody`;
  the watcher and the drain on one reader are a data race). If the transcription machine refuses
  (`*channel.RemoteError`), the local fallback names the refusal (`fallbackNote`), not "not reachable". Every paired neighbor may
  transcribe, there is no setting for it (decision `docs/decisions/2026-12-20-dictation-and-file-limits.md`;
  ledger row `transcription-limit`).
- Recordings end by themselves after `dictation.MaxRecording` (`limitRecording`); `stop` may be called any number of times afterwards.
  The recorder gets SIGTERM when seamwalk dies (`Pdeathsig`, ledger row `recorder-ends`); outside systemd nothing else
  would close the microphone. Pdeathsig follows the thread that started the process, so never start it from a goroutine
  that holds `runtime.LockOSThread`.
- The channel certificate carries the neutral name "seamwalk"; for existing identities the old name stays in the
  certificate until `cert.pem` and `key.pem` are generated anew.
- "Who has the mouse" carries a counter (`activeSeq`, meta `active`, in the ping as `active_seq`): the newer one wins, so
  a machine that is not directly paired with the target also learns who has the mouse. "Newer" is serial-number
  arithmetic (`newerSeq`, RFC 1982: at most `seqAhead` = 2^63 ahead, wrapping): there is no ceiling a neighbor could push
  it to (audit S30, `TestActiveCounterNeverRunsOut`). Never compare counters with `<`/`>`. The active name is not limited
  to the trust list, because a machine learns about machines it is not paired with (b in b–a–c). The seat machine starts with counter 1.
- If the active neighbor fails (two missed pings) or is unpaired, "active" goes back to the seat machine
  (`resetActiveIfLost`, `dropActive`, also when unpairing and in `Reload`); a machine we are not paired with
  stays unjudged. `Target` (send without `--to`) skips machines that missed two pings (`looksOff`).
  The edges are set by `refreshEdges` from mode, edge key and neighbors; strips exist only toward neighbors that stand there.
  An edge key (`press`, `release`, `switch`) acts only on this machine; a visit ends a held key (`edge.Release` in `onVisit`).
  With equal counters the larger name wins (`learnActive`).
- At start, the existing clipboard is only noted (`clip.Sync.Baseline`), not sent.
- The X11 clipboard poller reads the whole content (up to `clipboard_max_bytes`; a copy above it counts as one change)
  every 700 ms; a comparison of the TARGETS alone would miss changed text
  of the same type (open, noticeable only with large images).
- `Run` pings at once (`pingLoop`) and closes `firstPing` after that first round; the node tests' `start()` waits for it,
  otherwise a late first round runs beside the test's own `PingAll` calls (race on `drift`, `TestNewerSideWinsAfterDrift`).
- Unix socket paths are limited to 108 bytes: tests with sockets put them under a short folder.
- Unpairing must end everything the peer still holds: `node.forget` closes its waiting connections and streams
  (`channel.Server.DropPeer`), its visit (`visit.Controller.Drop`), its recording and its "active" claim. `serveConn` checks
  the trust list again after reading the header, so a connection held open across the unpairing gets no answer.
  A request stays tracked until `serveConn` returns; `DropPeer` closes it while payload bytes are still missing
  (`live[fp][conn] == true`). Once the last byte is read (`settle`, also at once for length 0) it is left alone, so the
  answer to "farewell", whose handler unpairs, still arrives. Handlers with an effect therefore ask `n.stillPaired(r)`
  right before it (`handleClip` before writing the clipboard, `handleFile` before keeping the file); a new handler
  with an effect needs the same check (`TestEffectsNeedPeerStillPaired`). A payload that ends early is
  `io.ErrUnexpectedEOF`, never a short body.
  The check after the handshake and the tracking happen in one step under the server lock (`trackIfTrusted`), and
  unpairing removes the entry before it calls `DropPeer`: a connection is either refused or closed by `DropPeer`.
  `Reload` finds peers removed by another process via `trust.Store.TakeGone`.
- The identity (`cert.pem`, `key.pem` directly in the settings folder) is created under the file lock `identity.lock` and written via a
  temporary name, certificate last: service, GUI, tray and a command often start at the same time on a fresh folder,
  and two identities would leave a freshly paired neighbor "unreachable" (`TestConcurrentLoadOrCreateMakesOneIdentity`).
- Why a neighbor is unreachable comes from the last failed call (`node.setReachable`, `node.Reason`; status field
  `reason`); a refusal by the neighbor (`*channel.RemoteError`) means it is there, and an `*channel.OldPeerError` gives
  `node.OldPeerReason`. `Arrange` returns `*NotReached` when the
  change holds here but the neighbor was off; the GUI shows that as a yellow hint (`note` in the answer of POST
  `arrange`), a refusal (text ends with "nothing changed") as an error.
  The reason reaches the page as `reason` in `gui.Neighbor` (`stateFrom`, `TestStateCarriesUnreachableReason`); a new
  status field needs the same step there, or the page never sees it.
- The trust list is shared by the service and the commands: `Add`/`Update`/`Remove` reread `peers.json` under the file lock
  `peers.json.lock` before writing, so a stale copy never restores a removed peer.
- `seat` in a ping or in the pairing hello is the neighbor's own claim: `learnSeat` (answers to own pings) and `learnFromPing` (incoming pings) store it in `trust.Peer.Seat` for
  display only. It opens no edge and does not pick the microphone; `dictation.mic = seat` records on a neighbor only if it
  claims the seat and is visiting this machine right now (`micNode`, `visPrev.ReceivingFrom`), otherwise here. Several
  seat claims (this machine included) are reported by `node.SeatConflict` in `check` and in the log; property row
  `seat-claim`, tests in `internal/node/seat_test.go`.
- Neighbors record with this microphone only if `dictation.lend_mic` allows it (default `seat`: only the seat machine
  lends); recordings go to `~/.cache/seamwalk/recordings` (0700, cleared at start), one recorder per neighbor (`recMu`).
- `seamwalk gui` passes the browser only the path of a start page (`window.html`, 0600, in `config.RuntimeDir()`); the
  key must never appear in a browser's argv (`/proc/<pid>/cmdline` is readable by every account).

- Whole-network map (decision `docs/decisions/2026-12-20-network-map.md`, ledger rows `mesh-plan`, `mesh-view`,
  `mesh-order`): every service puts its own entry (`mesh.Entry`: its links with side, side over there, `away`,
  online) and the entries it heard into the ping (meta `mesh`, at most 16 KiB, 32 machines). `mesh.View.MergeFrom` takes
  them unsigned, so: about a directly paired machine only that machine's own entry counts (`SetDirect`, always, even
  against a higher `Stamp` someone brought earlier); a `Stamp` more than `MaxAhead` (10 min) ahead of the own clock is
  dropped; one neighbor brings at most `MaxPerVia` (8) other machines in; a full view drops a remote entry for a direct
  one; entries expire after 2 min without a newer `Stamp`, and tombstones keep a copy passed around in a loop from
  coming back. A change wakes the ping loop (`kickNet`, at most every 700 ms), so others hear it within seconds.
- The map is the setting: `mesh.Plan` turns a layout into orders (`mesh.Op`): paired machines that touch get the side
  of the map, paired ones that do not touch are `away` (`trust.Peer.Away`, `edge.Allowed` keeps them closed except
  the way back of a running visit, and the `input` handler refuses incoming visits from them, because a peer on
  0.4.0 or older ignores `away` and keeps its strip), unpaired ones never get an order. Closing orders run first.
  A drag sends the moved machines (`moved`); `mesh.Focus` then keeps only the orders for their links plus those whose
  current edge a kept order needs, so a drag never quietly rewrites links it did not touch (a ring with a corner link
  that does not fit the grid, a drift elsewhere); only "Apply as shown" (no `moved`) applies the whole plan.
  `Node.ApplyLayout` runs one map at a time (`layoutMu`) and runs the orders in rounds and, when two orders block each other (a swap), parks one on free sides `away` first. An
  order for two other machines goes as `mesh-order` (meta `target`, `with`, `side`, `there`, `away`, `ttl` ≤ 6,
  `origin` = origin) over paired online machines (`nextHop`, BFS over the view) to one end, which runs `arrangeLink` like
  `seamwalk arrange`; it never pairs. Brakes: 24 orders per 10 s per sender, and per
  (sender, origin) for executing (`origin` is only what the station claims, so it cannot use up another origin's share). A machine with
  `arrange_locked` (GUI: "Arranging from other maps" off) refuses orders and `map=yes` arranges; its own map and
  `seamwalk arrange` still work. `noteSideDrift` also adopts a newer `away` when the sides are equal. A side set by a
  map is marked (`trust.Peer.SideByMap`, `side_by_map`; ping answer `side_by_map=yes`), so a locked machine that was
  off while a third one moved it does not adopt it through `noteSideDrift` either: it keeps its side, notes the drift
  "not adopted" and answers `side_refused=yes` (`TestArrangeLockedIgnoresMapDriftFromNeighbor`). A local
  `seamwalk arrange` clears the mark; an older neighbor that sends no `side_by_map` is adopted as before.
- Map in the GUI: POST `/api/map {layout: {name: {x,y}}, moved: [name]}` → `{state, result{done, applied, notes,
  errors}}` (ctl `map`, 55 s). The page shows `applied` at once (`mapApplied`) and keeps the dragged layout
  (`mapHold`) until the state shows it, at most 10 s, because remote machines report only with the next ping; without
  that the card jumped back for about two seconds. Before each redraw it measures a card that did not move and shifts
  the new map so that card stays put (`noteAnchor`/`holdAnchor`); card size stays for the session (`mapSize`). If the
  kept grid would no longer fit the box, its empty old columns are dropped and a map that fits is centered, and the dropped
  card is scrolled into view: keeping the anchor at any price had left it cut off at the edge. A map that scrolls fades
  at the edge that has more and shows a "+N ›" button naming the machines outside (`cue` in drawMap); names split
  before the last hyphen (`nameParts`), so a narrow card shortens the start and keeps the end ("mach…-a"). A remote
  machine's dot follows what its neighbors report about it (`mesh.Layout`: any link online wins, otherwise off),
  not its own entry, which lives on for up to 2 min after it stops. An order whose far end is off is still entered
  at the reachable end, which answers `not_reached`/`reason`/`recorded`; the page shows it as a yellow hint
  (`NotReached.At`), not as success. `runOp` tries end A first and end B second; a `NotReached` from either end is the hint, never the
  error of the first try (`TestOrderWhoseFirstEndIsOffSaysSo`, found on real hardware). The card line "via X" names the machine's neighbor on the shortest path over
  pairings from here (`routeTo`), the full path is in its title. The
  dragged positions are saved relative to this machine in `map.json` (0600, at most 64), so loose and `away` parts
  stay where they were dropped (`mesh.LayoutHinted`). Only the dark design exists; there is no light theme.
- `tests/mesh-services.sh` starts five real services from a prepared `peers.json` (square a b / d c, e `away` at c):
  whole view seen from a, a drag via order, a swap of b and d (blocked orders resolved by the intermediate step), the
  change reaching e, and 400 for an unknown machine. `MESH_STAY=1` keeps them running for a browser.

## Where things go in the project

Plans `docs/plans/` (done ones in `docs/plans/done/`), decisions `docs/decisions/`, reports `docs/reports/`, raw data `work/`
(gitignored), Waybar and systemd examples `contrib/`. `docs/plaene/`, `docs/entscheidungen/` and `docs/berichte/` hold
the German originals as an archive: never edit, move or add to them.

## Languages

`README.md` and `AGENTS.md` are written in English, like everything else in the repo. `README.de.md` is the German
translation of the README, and `README.es.md` and `README.pt-BR.md` are the Spanish and Brazilian Portuguese
translations: whoever changes `README.md` updates all translations in the same commit and runs
`python3 scripts/readme_languages.py stamp .` (`check --public .` must then pass). Plans, decisions and reports in
`docs/` are written in English.

## README translations

`.github/workflows/readme-translate.yml` runs when `README.md` changes on the main branch: if a
translation (`README.de.md`, in public repos also `README.es.md`, `README.pt-BR.md`) is stale, it opens an issue for
the Copilot coding agent, which translates, stamps and opens a pull request; review it before merging.
`scripts/copilot_task.py` builds the issue (findings and commit range only, never README text; rules in
`custom_instructions`) and finds an open one only if the workflow or someone with write access opened it.
`translations-only.yml` (`pull_request_target`, runs the base branch's script, never PR code) fails a Copilot pull
request that touches anything but `README.<lang>.md`, including the old path of a rename; it is
a required check in the ruleset `main-pruefungen`, so every PR waits for it. zizmor runs pinned (`version:` in <!-- german-ok: GitHub ruleset name -->
`security.yml`); bump it by hand. GitHub blocks `pull_request_target` in public repos by default (every run ends as
`startup_failure`, no job, no log); an Actions policy of the repo (`gh api repos/OWNER/REPO/actions/policies`) allows it
for exactly this workflow path, so renaming the file means changing the policy too. The workflow assigns Copilot with the repo secret `COPILOT_ZUWEISEN_TOKEN` (its name <!-- german-ok: secret name in the repo settings -->
stays until the owner creates a renamed secret; then change the one line in `readme-translate.yml` along with it).
Ledger row `copilot-task`.
`scripts/readme_languages.py` is a translated copy of `readme_sprachen.py` from `dev/ablage` (stamp and language bar
unchanged, the original's command names `stempeln`/`pruefen` still accepted as aliases). Port changes of the original <!-- german-ok: command names of the original -->
by hand; the installer of `dev/readme-vorlage` would put the German original back.
