# AGENTS.md – seamwalk

## What it is about

seamwalk shares mouse, keyboard, clipboard, files and dictation between Linux machines. The mouse and keyboard are carried
by our own input core (`internal/input`, `internal/visit`, `internal/wire`); lan-mouse is superseded and is installed nowhere.
The code came out of a rebuild with the 100x process (working copy `seamwalk-100x`, private) and was moved here.
The repo is public (since 2026-12-08, v0.1.0): session logs (`sessions/`) stay local and are gitignored,
CI and security checks live in `.github/workflows/`, and the check before switching to public is
`vor-veroeffentlichung.sh` from the filing template `oeffentlich`.

## Rules

- Built for everyone: every common Linux desktop, home network as the default. Tailscale is a network mode; the code
  does not assume it anywhere.
- Everything desktop-dependent (pasting, clipboard, pointer, audio, notification) sits behind an adapter in
  `internal/desktop`, detected at start. New desktop = new adapter, no special case in the core.
- Connections only between paired machines: TLS 1.3 with mutual checking of the fingerprints
  (`internal/channel`; session tickets off on both sides, because a resumed session skips `VerifyPeerCertificate`); pairing by a 6-digit code with CPace (`internal/pairing`).
- CPace is our own `internal/cpace` (draft-irtf-cfrg-cpace-21, CPACE-RISTR255-SHA512, initiator/responder; group math
  only from `gtank/ristretto255`). Its tests reproduce the draft's appendix A.1 and B.3 byte for byte; ledger row
  `cpace-entwurf`. msgA = lv_cat(sid, Ya, ADa) with a random 16-byte sid from the joining machine, msgB = lv_cat(Yb, ADb),
  CI = lv_cat(roles, „seamwalk/2“). A change to the draft or the wire format needs a new CI version. Up to 0.5.0
  seamwalk used `filippo.io/cpace` (draft-haase-cpace-01, 48-byte msgA); the waiting machine names such a peer
  (`errOldPeer`, no failure counted). Decision `docs/entscheidungen/2026-12-21-cpace-draft21.md`.
- Standard building blocks are open source; Superwhisper only as an optional add-on adapter.
- No data from Lippi's machines (hostnames, IPs, tailnet names) in code, tests or docs. Examples are called
  `rechner-a`, `rechner-b`, addresses come from 192.0.2.0/24.
- Commands, output and docs in German (README and AGENTS.md are in English, rule A4); identifiers in code in English.
- Input: `internal/input` (interface `Backend`, `Fake` for tests) and `internal/input/wayland` (Hyprland/wlroots:
  layer-shell strip, pointer constraints, virtual pointer/keyboard). New desktops = new backend. The core stays
  free of Wayland. Decision `docs/entscheidungen/2026-12-08-eigener-eingabekern.md`, plan
  `docs/plaene/2026-12-08-eigener-kern.md`.
- „Who has the mouse“ has one owner per visit: `internal/visit.Controller` (sender and receiver, emergency-brake key,
  ping, edge strip on the receiver). The service (`node.onVisit`) only mirrors that as `active`.

- Interface: `internal/gui` (web server on 127.0.0.1, page from `internal/gui/web/` via `go:embed`, no build system,
  no framework, nothing from outside) talks through the interface `gui.Backend`; `cmd/seamwalk/gui.go` implements it with
  the existing functions of the commands (`arrangePeer`, `unpairPeer`, `storePeer`, `joinWithSides`), so the terminal and
  the interface share the same logic. The icon in the system area is `internal/tray` (StatusNotifierItem
  and dbusmenu via `godbus`, no cgo). Decision `docs/entscheidungen/2026-12-08-gui.md`.

## Checks

- `./pruefen.sh` (`gofmt`, `go vet ./...`, `go test ./...`, the workflow script tests `scripts/test_*.py`, build,
  `seamwalk vorfuehren`, `tests/zwei-dienste.sh`, `tests/netz-dienste.sh`).
- Unit tests run against simulations (fake desktop, `input.Fake`, fake dictation). The Wayland backend runs in
  `tests/kopflos.sh` on headless Sways and through the live test (`SEAMWALK_LIVE=1`), which grabs the real mouse and keyboard. A service with `desktop: fake` takes
  `input.Fake`.
- Every test service (`start` in `internal/node/node_test.go`) runs its own ping loop, and every changed net report
  kicks one more round 0.7 s later (`kickNet`). A test that depends on the exact order of pings starts its services
  with `startQuiet` (only the test's own `PingAll` calls ping), as `TestActiveCounterNeverRunsOut` does (O872: under
  load a background round carried a counter from the previous round, which half a counter space later looked newer).
- Run `go vet`/`go test -race` before every commit; `verify/ledger.tsv` lists among others `besuch-besitzer`,
  `rahmen-gueltig` and `belegung-reist` (mutations in `verify/edits/`; after changes to `visit`/`wire`, renew them with
  `100x verify mutate <id> --edits verify/edits/<id>.json`).
- `tests/kopflos.sh [szenario …]` runs the real Wayland backend and `visit.Controller` between two headless Sways
  (needs `sway` and `xkbcli`; scenarios belegung, halten, esc, hin_und_her, sperre, monitore, eck, fremde_belegung;
  `ROH=1` prints each log). `fremde_belegung` runs `SEAMWALK_KOPFLOS=1 go test -run '^TestKopflos' ./internal/input/wayland/`,
  whose tests start their own headless Sway under `KOPFLOS_RUN` (broken keymap, include on a FIFO, descriptor count).
  `./pruefen.sh` runs it when both are installed and otherwise prints that it skipped it (CI has no sway, so CI does
  not cover the Wayland backend). Each run uses its own folder under `$XDG_RUNTIME_DIR` (`swk.XXXXXX`, passed to the
  helper as `KOPFLOS_RUN`) and stops only the PIDs it started. It never touches the real desktop.
- Fuzz targets (`fuzz_test.go` next to the code; `go test ./...` runs only their seed corpus and `testdata/fuzz/`):
  `wire` FuzzRead, FuzzKeymapStream, FuzzKeymapRoundtrip, FuzzCheckKeymap; `pairing` FuzzReadFrame, FuzzServeOne;
  `config` FuzzLoad; `trust` FuzzOpen; `netz` FuzzMergeFrom; `ctl` FuzzServeConn; `identity` FuzzLoad,
  FuzzValidFingerprint; `tray` FuzzMenuEvent; `ui` FuzzClean. Run one longer with
  `go test -run '^$' -fuzz '^FuzzRead$' -fuzztime 10m -parallel 4 ./internal/wire/` (one target per call, at most four
  at once). A crash writes its input to `testdata/fuzz/<Target>/`: find the cause, fix it, commit that file. Not part of
  `./pruefen.sh`; last long run in `docs/berichte/2026-12-21-fuzzing.md`.
- Before every commit, bring the docs and `floorplan/` up to date (rule A10).
- `main` is protected: force-push and deletion are blocked for everyone (ruleset `main-schutz`). A PR with green checks
  `pruefen`, `secrets`, `workflows` (ruleset `main-pruefungen`); admins may push directly. Versions and CHANGELOG
  come from the release PR of release-please, so commit messages follow Conventional Commits. release-please runs with the repo secret `RELEASE_PLEASE_TOKEN` (fine-grained PAT) so its release PR triggers the required checks; when the PAT expires, renew the secret. release-please also
  writes the version into `cmd/seamwalk/main.go` and `PKGBUILD` (marker `x-release-please-version`,
  `release-please-config.json`, `.release-please-manifest.json`); keep the markers on those lines. Before 1.0, `bump-minor-pre-major` makes a breaking change (`feat!`) raise only the minor version (0.5.x → 0.6.0).
- Public repo: after every floorplan build, replace `"root":"/home/…"` in `floorplan/graph.json` and `floorplan/index.html`
  with `"root":null` (the local path does not belong in the repo); before the push, run
  `vor-veroeffentlichung.sh .` from the filing template `oeffentlich`.

## Pitfalls

- Interface: the guard (`Server.guard`) depends on three things at once: the session header (`X-Seamwalk-Sitzung`; for
  `/api/ereignisse` also `?s=`), the Host header, and for changes `X-Seamwalk` and Origin. There is no cookie (cookies are not
  bound to a port, another server on 127.0.0.1 would get it): `seamwalk gui` fetches a one-time ticket (POST `/api/ticket`)
  without ever sending the permanent key from `gui.json`: it sends a fresh nonce (`X-Seamwalk-Nonce`) and
  `gui.TicketProof` = HMAC(key, nonce) (`X-Seamwalk-Beleg`), and uses the ticket only if the answer carries
  `gui.ServerProof` over the same nonce (other label, so a mirrored proof never counts). A stale `gui.json` (crash, SIGKILL)
  can point at a port another account has bound since; that program gets nothing usable and `seamwalk gui` starts its own
  server instead. `main` cancels its context on SIGHUP too (`signalContext`), so closing the terminal cleans up `gui.json`;
  a server removes `gui.json` on exit only while it still holds its own content (`removeIfUnchanged`). The browser opens
  `?t=TICKET`, the guard trades it once for a session and redirects to `/#s=SESSION`; the page keeps that in
  `sessionStorage`. Tickets live 2 minutes, at most 16 tickets and 16 sessions; `TestPropGuardNeverLetsUnauthorisedThrough`,
  `TestTicketNeedsProofAndServerProvesKey` and the ledger lines `gui-zugang` (server) and `gui-schluessel` (command)
  secure that.
  Every answer, refusals included, carries `Cross-Origin-Resource-Policy: same-origin` and `nosniff` (set before the Host
  check), so foreign pages cannot embed page, script or icon to detect seamwalk (`TestGuardHeadersOnEveryAnswer`). The
  HTTP server comes from `gui.Server.HTTPServer` (`readHeaderTimeout`, `idleTimeout` 60 s) and deliberately has no
  `ReadTimeout`/`WriteTimeout`: uploads and the event stream run for as long as they need (`TestHTTPServerClosesIdleConnections`).
  New routes belong in `Handler()` and in the list of routes of that test. The page sets displayed content only via
  `textContent` (helper `h`), never via `innerHTML` with data; the only exception is the fixed icons in `ICONS`.
- Pairing card: the server keeps the end of a pairing attempt for `pairShown` (2 min), but the page shows it only in the tab
  that showed the code (`ownWait`, `sessionStorage` key `seamwalk-wartet`); a reload, a second window or an attempt from the
  terminal clears it with DELETE and starts at „Code zeigen“. Leaving the page clears only a success that is still shown
  (`resultShown`), never a newer waiting code.
- The interface check runs `seamwalk pruefen` as a subprocess and reads its lines (`parseCheck`); if the character in front
  of a line changes (✓ ✗ ! ·), update `parseCheck` and its test along with it.
- The interface saves settings only into config.json; the service reads them at start. The machine name is locked
  (it is in the certificate). The edge mode takes effect at once via the control socket.
- Uploaded files briefly sit in `~/.cache/seamwalk/hochgeladen/hoch-*/` (not in `XDG_RUNTIME_DIR`: that is in memory)
  and are deleted after sending.
- Receiving a file: `handleFile` writes to `.seamwalk-teil-*` (`node.PartPrefix`, 0600 via `os.CreateTemp`, held with
  flock) in the target folder and only after the last byte gives it its free final name (`keepPart`: `freePath` claims
  the name with an empty file, the rename replaces exactly that one, so nothing foreign is overwritten on any
  filesystem). `Run` deletes unheld parts at start (`RemoveStaleParts`), names with the part prefix are refused, and the
  GUI list hides them. `node.EnsureDownloadDir` (service and „Ordner öffnen“) creates the folder 0700 whatever the
  UMask and tightens the default `~/Downloads/seamwalk` to 0700; a folder set in `downloads` keeps its permissions.
  `SafeName` trims spaces and dashes alternately until nothing changes (`- --x` must not become `--x`).
- The page for a trial in the browser: `seamwalk gui --kein-fenster --bleiben` with its own `SEAMWALK_HOME` and
  `desktop: fake`; the line `gui` in `tests/zwei-dienste.sh` checks key, arranging, uploading and the check without a browser.
  If Chrome or Chromium is installed, it also opens all five pages headless (`#s=SESSION&/route`, own profile folder per
  page) and fails on „null“, „undefined“, „NaN“ in the text, on an empty `#page` and on a page error (app.js writes it to
  `data-seitenfehler` on the root element). `replaceChildren` and `append` drop null children (patched at the top of
  app.js), so `cond ? el : null` is safe everywhere. `/api/finden` answers a failed search with 200 and `{fehler}`.

- go-wayland (2023) is not thread-safe and writes strings with the wrong length. That is why all Wayland runs through
  `internal/input/wayland/wl` (`Session.Mu`, own `Loop`, `PutString` workaround). Handlers run while the lock is held and
  may fill the channel `Events()` only without waiting (buffer 4096; on overflow `Dropped()` counts).
- go-wayland hands over only the first file descriptor of each socket read and gives it to the message whose header was
  read; further ones that arrived with it stay open, and an fd event that is not first in the compositor's batch gets -1. So the backend keeps exactly one `wl_keyboard` per connection (`b.kb`, also
  used for the initial keymap in `Open`): a second one received every keymap change alongside and leaked one
  descriptor plus the compositor's keymap file each time (`TestKopflosKeymapSwitchDoesNotLeakFds`).
- The live test `SEAMWALK_LIVE=1 go test ./internal/input/wayland/` moves the real pointer; without the variable it
  does not run.
- Edge strip at least 8 px: the pointer reaches only width−3. Entry just behind the edge (1.5 %), otherwise the strip
  triggers again at once.

- Failure paths of a visit: an edge opens only toward a neighbor that answered the last ping and reports `eingabe=ja` in
  the ping (`sideOpen`, `online`, `canInput`); a dial error sets it to offline. `visit.dialTimeout` 1.5 s,
  `pingEvery` 0.5 s, `deadAfter` 2 s; `forward` never blocks (a full queue on a key ends the visit). If `vis.Run`
  ends, the service ends with an error and systemd restarts it. On the receiver the Run loop never waits for the
  sender either: `sendReturn` writes the return frame in a goroutine, and every write to the sender goes through
  `writeReceiver` with a `writeWait` deadline (`TestReturnDoesNotWaitForSenderThatStopsReading`). `inject` holds
  `r.kmu` across `Backend.Inject` and drops events once `endReceive` set `r.ended`, so no injected key stays down
  (`TestNoKeyStuckWhenVisitEndsDuringInject`).
- Receiver's emergency brake: `seamwalk abweisen [NAME] [--minuten N]` (ctl `abweisen`, `node.RefuseVisits`,
  `visit.Controller.Refuse`) ends the visit of NAME at once and makes `Accept` refuse it until then; `pingMeta(to)`
  tells the refused neighbor `eingabe=nein`, so it closes its edge (pinged at once and again when the time is up).
  The return strip alone refuses nothing: the receiver cannot tell the visitor's motion from its own mouse. In memory
  only; a restart lifts it. Decision `docs/entscheidungen/2026-12-21-besuch-abweisen.md`.
- Emergency brake: the configured key (`notbremse_taste`, default Pause) and three Esc within 1 s (`notbremse_esc`, default on; `visit.forward`, text in `BrakeText`);
  `pruefen` and `einrichten` name it. A seat machine without a visit holds the mouse against any foreign claim
  (`learnActive`).
- Chain A → B → C: `endReceive` also ends the forwarding by B (`Vorgänger weg`), otherwise B would stay hooked to C after
  an emergency brake or a line failure on A; test `TestChainEndsWhenFirstVisitEnds`.
- Monitors: `wayland/outputs.go` reads position and size via xdg-output; strips go to the outermost monitor of their
  side (`OuterOutput`), `WarpPoint` converts the entry there. Without xdg-output it keeps the behavior for one monitor.
  `trackOutputs` follows plugging and unplugging through `Session.OnGlobal`; with xdg-output v2 the update ends with
  `xdg_output.done`, so both done events count. Strips are rebuilt at once, during a visit only after it
  (`rebuild`). Checked headless (`tests/kopflos.sh monitore`), not on a real multi-monitor setup.
- Pointer lock: Sway grants the lock only once the strip has keyboard focus, and reports the leave of the previous
  visit late. Losing the lock therefore does not end a visit at once: `watch` waits `lockGrace` (400 ms), asks once
  more, and only then reports the loss; keyboard enter re-requests the lock (`relock`). `gen` discards stale timers.
- Keyboard layout: the sender sends its XKB keymap right after entry (kinds 9/10, `wire/keymap.go`), only to
  neighbors whose ping says `belegung=ja` (`canKeymap`). The receiver sets it on its virtual keyboard and returns to its
  own (`UseKeymap(nil)`) after the visit. The backend's own keymap is only updated while `foreign` is false, otherwise
  the keymap event of the foreign one overwrites it. In `visit` the controller owns the keymap state (`kmMu`,
  `foreign`; lock order `kmMu` before `mu`): every new visit starts on the own keymap (reset in `Accept`), a replaced
  visit can no longer apply its keymap, and the reset after the last visit happens under the same lock as the idle
  check (`TestReplacingVisitWithoutKeymapRestoresOwn`, three machines).
- Foreign keymaps: the compositor compiles a virtual keyboard's keymap synchronously in its main loop and drops the
  whole Wayland connection on a compile error (wlroots: „no memory“), and libxkbcommon follows `include` paths, also
  absolute ones (a FIFO there froze Sway). So the receiver takes one keymap per visit, only before the first other
  frame after entry (`receiver.kmShut`, `TestOnlyOneKeymapPerVisitRightAfterEnter`); `wire.CheckKeymap` refuses
  include, augment, override, replace and alternate as whole words anywhere in the text (case-insensitive; compiled
  keymaps never contain them, keysyms like `includes` stay allowed); and `Backend.UseKeymap` passes a foreign keymap
  to the compositor only after `xkbcli compile-keymap` compiled it (`keymapcheck.go`: no include path, empty
  environment, 2 s deadline, outside `Session.Mu`). Without `xkbcli` no foreign keymap is taken (cgo is off, so there
  is no libxkbcommon in the process); `pruefen` warns. A keymap equal to the own one or the one already on the virtual
  keyboard is not sent again, the last vetted one is not checked again. A refused keymap only logs; the visit types
  with the own keymap.
- Per-transition edge mode: `trust.Peer.Edge` (`kante` in `peers.json`, empty = like all) overrides `config.kante`
  for the way from here to that neighbor; `gesperrt` exists only there (`config.ValidPeerEdge`). An unknown `kante` or an
  invalid `seite`/`seite_drueben` in `peers.json` stops loading with file and peer named (`trust.checkLayout`, also
  before `Add`/`Update` write), and `edge.KindFor` treats an unknown mode as `gesperrt`, never as open. `edge.Mode.Allowed`
  opens regardless of mode only the way back to the neighbor this machine is receiving a visit from
  (`receivingFrom`); `gesperrt` applies to the seat machine too. `sideOpen` passes "" because `visit.Controller` keeps the
  return strip itself (EdgeWatch) and `visPrev` lags behind it (Notify comes after Refresh); only `Status` passes
  `visPrev.ReceivingFrom`. The mode applies only outgoing: an incoming visit is accepted whatever the mode
  (decision `docs/entscheidungen/2026-12-20-platz-aus-ping.md`). `kante wechseln` in
  seamless mode only switches the general mode to `umschalten` when no transition has its own `umschalten`; otherwise
  the key toggles just those. Set via `seamwalk kante MODUS --nachbar NAME`, ctl `kante [MODUS, NAME]`, GUI POST
  `kante {was, nachbar}`; property row `kante-modus`.
- go-wayland panics on events for objects already destroyed (e.g. keyboard leave for a destroyed strip);
  `wl.Session.dispatch` recovers and counts them in `Discarded`.
- Clipboard: `PreferMime` takes text before image (table cells offer both). Only `desktop.Transferable` types (text/…,
  image/…, not `text/uri-list`) are sent, and `handleClip` refuses every other type: a file list pasted in a file
  manager would move files there. `Clipboard.Read(ctx, max)` goes through `readTool`: at most `max` bytes
  (`zwischenablage_max_bytes`, then `ErrTooBig`, which the service shows as a notification) and `readTimeout` (10 s) per
  query, so a selection owner that never answers cannot stop sharing; ledger row `zwischenablage-lesen`.
- Keyboard shortcuts: when capturing, the backend requests `zwp_keyboard_shortcuts_inhibit_manager_v1` for the strip
  (`proto/inhibit`, generated with `go-wayland-scanner`); `pruefen` reports if the compositor does not offer it.
- Frame format of the input stream (`internal/wire`): 2 bytes length, 1 byte kind, big-endian, at most 64 bytes; NaN,
  infinity and edges > Bottom are rejected, shares are clamped to 0–1. New kinds need a test in `wire_test.go` and a
  mutation in `verify/edits/rahmen-gueltig.json`. Kind 9 carries a piece of the gzipped keymap (1–63 bytes), kind 10
  ends it with the packed length; `KeymapAssembler` accepts it only if the length matches and the result is an XKB keymap.
- „Who is active“: the sender sets `active` to the target; the receiver reports to the other neighbors (not to the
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
  toward `MaxRejections` (6, `Session.Reject`). Cancelling closes the running connection, `serveOne` checks `ctx` right
  before `Finish(true)`, and `ServeCheck` returns only after every handler ended (no `onAttempt` afterwards); the GUI
  waits for `pairRun.done`. Ledger rows `kopplung-fremde`, `kopplung-sitzung`.
- Proof of key in the hello: each side sends its certificate (`zertifikat`) and an ECDSA signature (`beleg`) over
  `proofBinding(cpaceKey, role)`; the other side checks port, that the fingerprint is the certificate's, that it is not its
  own, and the signature (`helloWire.verify`). A code knower therefore cannot register a neighbor's public fingerprint.
  The own `Hello` carries `Cert` (`json:"-"`); without it no proof is sent, which is what 0.3.3 and older do: they get a
  refusal naming an older version instead of hanging (`TestPeerWithoutProofGetsClearMessage`, ledger row `kopplung-beleg`).
  Reasons that come from the other side are cleaned with `ui.Clean` on receipt (`Rejected.Reason`).
- The code never goes on the command line (`/proc/<pid>/cmdline` is readable by every account): `koppeln --code` is
  refused with a hint; the prompt reads stdin, also without a terminal (`echo CODE | seamwalk koppeln ADRESSE`, as in
  `tests/zwei-dienste.sh`).
- Pairing saves only after both sides agree: after the hello of the waiting machine, the joining one sends a sealed
  confirmation (third key from HKDF; each key seals exactly one message), and the waiting machine answers with a receipt byte.
  New messages in the protocol need their own key.
- `seamwalk pruefen` and `nachbarn` ping without meta. `handlePing` learns endpoint, seat, active and the capabilities
  (`eingabe`, `belegung`, `ueber_eck`) only from a ping that carries `eingabe` (every service sends it); a bare ping
  only marks the sender online (`TestBarePingKeepsCapabilities`, ledger row `ping-nackt`).
- A neighbor's address and port are learned by the service from its ping (sender IP, `port`); in tests this is always 127.0.0.1.
  After three missed pings `noteMiss` asks mDNS/Tailscale and probes every find under the name at once
  (`probeFound`, `Client.CallAt`, at most `maxProbes`); only an address that answers with the stored fingerprint is stored,
  so fake entries ahead of the real one do not keep it away (ledger row `adresse-wiederfinden`).
- The waiting side also checks the side during pairing (`pairCheck`): if the opposite side of the proposal is already taken
  there, it refuses and names the matching `--seite`. The hello of the joining machine carries `seite` for this.
- One neighbor per edge, enforced in `trust.Store`: `Add`, `Update` (when the side changes) and `SetSide` check under
  the file lock and return `*trust.SideTakenError`; loading refuses a missing or unknown `seite`. Code that
  moves a neighbor uses `SetSide`, never a check followed by a separate write. A peers.json of an older version may
  still hold two on one edge: `sidePeers` takes the first by name for both target (`neighbourSides`) and release
  (`sideOpen`), and `SideConflict` names the other in `pruefen` and the log.
- `seamwalk anordnen` refuses an occupied side (as `koppeln` does); on a ping each neighbor reports with `seite_von_dir` and
  `seite_zeit` where it sees the requester and since when. If that differs, the newer setting applies: the machine with the
  older one takes it over at the ping (`noteSideDrift`); if the time is missing, `nachbarn`, `pruefen` and the log warn.
  `noteSideDrift` and `handleArrange` never move a neighbor onto a side another one holds (`trust.Store.SetSide` refuses it under the file lock); if the neighbor
  refuses (`*channel.RemoteError`), `Arrange` takes the local change back. If the newer setting cannot be taken over
  (side taken here), `SideMismatch` names the command for the other machine, the ping answer carries
  `seite_abgelehnt=ja`, and the machine that set it keeps a hint (`drift`, status field `abgleich`, shown on the map
  card) instead of assuming it will settle (`TestRefusedDriftIsReportedBack`).
- Across a corner: `trust.Peer.SideThere` (`seite_drueben`, empty = opposite side) is the edge over there; `Peer.There()`
  gives it. Only toward a neighbor whose ping says `ueber_eck=ja` (`takesCorner`), otherwise it would turn the arrangement
  back. The visitor's entry edge comes from the receiver's own arrangement (`visit.Accept`, `sideOf`), not from the frame.
  Decision `docs/entscheidungen/2026-12-09-ueber-eck.md`; ledger row `anordnung-eck`.
- Foreign text (mDNS and Tailscale names, refusal reasons, remote errors, file names, transcripts, notifications) goes through
  `ui.Clean` (control and C1 characters and Unicode format characters out, except ZWJ/ZWNJ; U+2028/2029 become spaces);
  `desktop.NotifyArgs` escapes `<`, `>`, `&` in the body (notification servers read body markup, the summary is plain
  text) and ends options with `--`; the tray's `notify` uses it too. There is no remote request that types text; only a
  visit types on another machine. Every transcript, remote or local (the own backend may transcribe the recording of a
  mic neighbor), goes through `typedText` in `finishDictation` before it is typed. `ydotool` (KDE/GNOME) gets only ASCII
  (`cmdTyper.asciiOnly`, `ErrNotTypable`; its key table reads bytes from 0x80 as signed); such a transcript goes into
  the clipboard with a note instead, and `DictationResult.Clipboard` makes the command, page and tray say so (ledger row
  `tippen-ascii`).
- Limits (O356): `channel.MaxPendingPerHost` (8 connections before the header per sender: IPv4 address, IPv6 /64, or the
  full address of a paired machine, so a stranger only locks out itself and its /64; a paired machine whose address
  changed counts as a stranger until a ping from the new address gets through, `handlePing` learns it) and `MaxPending` (512 for all strangers
  together; addresses of paired machines from `trust.Peer.Addr` do not count toward it, `pairedAddr`), after the
  header `MaxLivePerPeer` (16 connections per fingerprint: before the header, requests and streams together; the next
  one gets the error „zu viele offene Verbindungen …“) and `BodyIdle` (30 s progress deadline for every read of the
  payload and every 64 KiB of the answer, `payload`, `writeWithin`), `node.MaxFile` (16 GiB) and `DiskReserve` (1 GiB)
  via `reserveDisk` (under `diskMu` it checks `fitsOnDisk` against free space minus what running transfers still write,
  counted by `countingWriter`, and allows at most `MaxFilesPerPeer` = 4 files per neighbor at once; ledger row
  `datei-platz`). Per-neighbor brakes in `internal/node/bremse.go` (ledger row `ratenbremse`): `sperren` at most once per
  `LockEvery` (3 s, later ones get an error), endpoint and seat from incoming pings stored in one write at most once per
  `PingLearnEvery` (10 s, `learnFromPing`; the next ping brings a skipped change), file notifications combined per
  `FileNoteEvery` (`noteFile`/`flushFileNotes`), and „abgewiesen“ log lines at most once a minute per sender (IPv6 per
  /64) with the count skipped, at most `rejectLogHosts` senders remembered. `Serve` treats EMFILE/ENFILE from Accept as passing (`acceptCanWait`, backoff
  up to 1 s) instead of ending the service. `listenHost` returns an error instead of falling back to all interfaces. The
  control socket is refused unless the folder is 0700 and the socket 0600, and answers only the own user (`SO_PEERCRED`).
  The units set `UMask=0077`; the service unit also sets `NoNewPrivileges`, `LockPersonality`, `RestrictRealtime`,
  `RestrictSUIDSGID` and `SystemCallArchitectures=native` (no namespace options: in user mode they need unprivileged
  user namespaces). The tray unit stays at `UMask` because the browser and file manager it starts inherit every
  restriction (snaps fail under `NoNewPrivileges`). Helpers the service runs must not need setuid. Decision
  `docs/entscheidungen/2026-12-21-lieferkette-und-unit-haertung.md`, ledger row `units-gehaertet`.
- `seamwalk entkoppeln` sends the neighbor „abmelden“ (`handleFarewell`), so that it forgets us too. If it cannot confirm
  that a running service reloaded (no `XDG_RUNTIME_DIR`, or `neuladen` gets no answer), it returns `*staleService` (exit
  code ≠ 0, the GUI shows it); the neighbor is forgotten anyway, and `pingLoop` rereads `peers.json` every `PingEvery`
  (15 s, `syncStore`, which also forgets peers from `TakeGone`). Ledger row `entkoppeln-dienst`. The joining machine
  tries the remaining sides itself if the person chose none and the side is taken (`sideClashMark`).
- `senden` without `--an`: active neighbor, otherwise the only one, otherwise the last one visited (`lastVisited`).
- The user units come from `Unit()`/`TrayUnit()` and live in `contrib/systemd/` too; `TestSystemdUnitsMatchContrib`
  keeps both equal except for comment lines, so change them together. Sway and
  Hyprland without uwsm do not start `graphical-session.target` – `einrichten` and `pruefen` say so.
- Clipboard entries of the type `x-kde-passwordManagerHint` (password managers) are never read by the adapter (`desktop.IsSecret`).
  Types and data come from separate `wl-paste`/`xclip` calls, so `readChecked` asks for the types again after the data and
  drops the copy if they are secret now or differ (`ErrSecret`, `ErrChanged`); the watcher reports the new content anyway.
- Transcription: `transcribeLocal` takes `transcribeRun` (one transcription at a time, own dictation included);
  `handleTranscribe` first takes a place via `takeTranscribeSlot` (1 running + `TranscribeQueue` = 2 waiting, at most one
  place per neighbor in `transcribeBy`, so one neighbor cannot fill the queue with silent requests) without waiting and
  refuses otherwise („Warteschlange … voll“ or „schon eine Transkription“), before it reads the WAV. It runs with
  `r.UntilHangup(ctx)`, so the backend process ends when the neighbor closes the connection. A request handler's own
  `ctx` is the service's and does not end with the connection; long work for a neighbor belongs under `UntilHangup`
  (call it after reading the body). `UntilHangup` clears the connection's read deadline after draining the body, before its
  watcher reads: a progress deadline on the body would otherwise cancel every transcription (and every waiting one)
  that takes longer than the deadline (`TestUntilHangupOutlastsReadDeadline`). Code that sets a read deadline after
  that point would end the watcher. If the body arrived incomplete (`bodyLeft`), `UntilHangup` returns an ended context
  and starts no watcher, because `serveConn` still drains the same `bufio.Reader` (`TestUntilHangupEndsAtOnceOnTruncatedBody`;
  the watcher and the drain on one reader are a data race). If the transcription machine refuses
  (`*channel.RemoteError`), the local fallback names the refusal (`fallbackNote`), not „nicht erreichbar“. Every paired neighbor may
  transcribe, there is no setting for it (decision `docs/entscheidungen/2026-12-20-grenzen-diktat-und-dateien.md`;
  ledger row `transkription-grenze`).
- Recordings end by themselves after `dictation.MaxRecording` (`limitRecording`); `stop` may be called any number of times afterwards.
  The recorder gets SIGTERM when seamwalk dies (`Pdeathsig`, ledger row `rekorder-endet`); outside systemd nothing else
  would close the microphone. Pdeathsig follows the thread that started the process, so never start it from a goroutine
  that holds `runtime.LockOSThread`.
- The channel certificate carries the neutral name „seamwalk“; for existing identities the old name stays in the
  certificate until `cert.pem` and `key.pem` are generated anew.
- „Who has the mouse“ carries a counter (`activeSeq`, meta `aktiv`, in the ping as `aktiv_zaehler`): the newer one wins, so
  a machine that is not directly paired with the target also learns who has the mouse. „Newer“ is serial-number
  arithmetic (`newerSeq`, RFC 1982: at most `seqAhead` = 2^63 ahead, wrapping): there is no ceiling a neighbor could push
  it to (audit S30, `TestActiveCounterNeverRunsOut`). Never compare counters with `<`/`>`. The active name is not limited
  to the trust list, because a machine learns about machines it is not paired with (b in b–a–c). The seat machine starts with counter 1.
- If the active neighbor fails (two missed pings) or is unpaired, „active“ goes back to the seat machine
  (`resetActiveIfLost`, `dropActive`, also when unpairing and in `Reload`); a machine we are not paired with
  stays unjudged. `Target` (send without `--an`) skips machines that missed two pings (`looksOff`).
  The edges are set by `refreshEdges` from mode, edge key and neighbors; strips exist only toward neighbors that stand there.
  An edge key (`druecken`, `loslassen`, `wechseln`) acts only on this machine; a visit ends a held key (`edge.Release` in `onVisit`).
  With equal counters the larger name wins (`learnActive`).
- At start, the existing clipboard is only noted (`clip.Sync.Baseline`), not sent.
- The X11 clipboard poller reads the whole content (up to `zwischenablage_max_bytes`; a copy above it counts as one change)
  every 700 ms; a comparison of the TARGETS alone would miss changed text
  of the same type (open, noticeable only with large images).
- `Run` pings at once (`pingLoop`) and closes `firstPing` after that first round; the node tests' `start()` waits for it,
  otherwise a late first round runs beside the test's own `PingAll` calls (race on `drift`, `TestNewerSideWinsAfterDrift`).
- Unix socket paths are limited to 108 bytes: tests with sockets put them under a short folder.
- Unpairing must end everything the peer still holds: `node.forget` closes its waiting connections and streams
  (`channel.Server.DropPeer`), its visit (`visit.Controller.Drop`), its recording and its „active“ claim. `serveConn` checks
  the trust list again after reading the header, so a connection held open across the unpairing gets no answer.
  A request stays tracked until `serveConn` returns; `DropPeer` closes it while payload bytes are still missing
  (`live[fp][conn] == true`). Once the last byte is read (`settle`, also at once for length 0) it is left alone, so the
  answer to „abmelden“, whose handler unpairs, still arrives. Handlers with an effect therefore ask `n.stillPaired(r)`
  right before it (`handleClip` before writing the clipboard, `handleFile` before keeping the file); a new handler
  with an effect needs the same check (`TestEffectsNeedPeerStillPaired`). A payload that ends early is
  `io.ErrUnexpectedEOF`, never a short body.
  The check after the handshake and the tracking happen in one step under the server lock (`trackIfTrusted`), and
  unpairing removes the entry before it calls `DropPeer`: a connection is either refused or closed by `DropPeer`.
  `Reload` finds peers removed by another process via `trust.Store.TakeGone`.
- The identity (`cert.pem`, `key.pem` directly in the settings folder) is created under the file lock `identitaet.sperre` and written via a
  temporary name, certificate last: service, GUI, tray and a command often start at the same time on a fresh folder,
  and two identities would leave a freshly paired neighbor „unreachable“ (`TestConcurrentLoadOrCreateMakesOneIdentity`).
- Why a neighbor is unreachable comes from the last failed call (`node.setReachable`, `node.Reason`; status field
  `grund`); a refusal by the neighbor (`*channel.RemoteError`) means it is there. `Arrange` returns `*NotReached` when the
  change holds here but the neighbor was off; the GUI shows that as a yellow hint (`hinweis` in the answer of POST
  `anordnen`), a refusal (text ends with „nichts geändert“) as an error.
  The reason reaches the page as `grund` in `gui.Neighbour` (`stateFrom`, `TestStateCarriesUnreachableReason`); a new
  status field needs the same step there, or the page never sees it.
- The trust list is shared by the service and the commands: `Add`/`Update`/`Remove` reread `peers.json` under the file lock
  `peers.json.sperre` before writing, so a stale copy never restores a removed peer.
- `platz` in a ping or in the pairing hello is the neighbor's own claim: `learnSeat` (answers to own pings) and `learnFromPing` (incoming pings) store it in `trust.Peer.Seat` for
  display only. It opens no edge and does not pick the microphone; `diktat.mikro = platz` records on a neighbor only if it
  claims the seat and is visiting this machine right now (`micNode`, `visPrev.ReceivingFrom`), otherwise here. Several
  seat claims (this machine included) are reported by `node.SeatConflict` in `pruefen` and in the log; property row
  `platz-angabe`, tests in `internal/node/platz_test.go`.
- Neighbors record with this microphone only if `diktat.mikro_verleihen` allows it (default `platz`: only the seat machine
  lends); recordings go to `~/.cache/seamwalk/aufnahme` (0700, cleared at start), one recorder per neighbor (`recMu`).
- `seamwalk gui` passes the browser only the path of a start page (`fenster.html`, 0600, in `config.RuntimeDir()`); the
  key must never appear in a browser's argv (`/proc/<pid>/cmdline` is readable by every account).

- Whole-network map (decision `docs/entscheidungen/2026-12-20-netzkarte.md`, ledger rows `netz-plan`, `netz-sicht`,
  `netzauftrag`): every service puts its own entry (`netz.Entry`: its links with side, side over there, `abseits`,
  online) and the entries it heard into the ping (meta `netz`, at most 16 KiB, 32 machines). `netz.View.MergeFrom` takes
  them unsigned, so: about a directly paired machine only that machine's own entry counts (`SetDirect`, always, even
  against a higher `Stand` someone brought earlier); a `Stand` more than `MaxAhead` (10 min) ahead of the own clock is
  dropped; one neighbor brings at most `MaxPerVia` (8) other machines in; a full view drops a remote entry for a direct
  one; entries expire after 2 min without a newer `Stand`, and tombstones keep a copy passed around in a loop from
  coming back. A change wakes the ping loop (`kickNet`, at most every 700 ms), so others hear it within seconds.
- The map is the setting: `netz.Plan` turns a layout into orders (`netz.Op`): paired machines that touch get the side
  of the map, paired ones that do not touch are `abseits` (`trust.Peer.Away`, `edge.Allowed` keeps them closed except
  the way back of a running visit, and the `eingabe` handler refuses incoming visits from them, because a peer on
  0.4.0 or older ignores `abseits` and keeps its strip), unpaired ones never get an order. Closing orders run first.
  A drag sends the moved machines (`bewegt`); `netz.Focus` then keeps only the orders for their links plus those whose
  current edge a kept order needs, so a drag never quietly rewrites links it did not touch (a ring with a corner link
  that does not fit the grid, a drift elsewhere); only „So übernehmen“ (no `bewegt`) applies the whole plan.
  `Node.ApplyLayout` runs one map at a time (`layoutMu`) and runs the orders in rounds and, when two orders block each other (a swap), parks one on free sides `abseits` first. An
  order for two other machines goes as `netzauftrag` (meta `ziel`, `mit`, `seite`, `drueben`, `abseits`, `ttl` ≤ 6,
  `von` = origin) over paired online machines (`nextHop`, BFS over the view) to one end, which runs `arrangeLink` like
  `seamwalk anordnen`; it never pairs. Brakes: 24 orders per 10 s per sender, and per
  (sender, origin) for executing (`von` is only what the station claims, so it cannot use up another origin's share). A machine with
  `anordnung_sperren` (GUI: „Umstellen über andere Karten“ off) refuses orders and `karte=ja` arranges; its own map and
  `seamwalk anordnen` still work. `noteSideDrift` also adopts a newer `abseits` when the sides are equal. A side set by a
  map is marked (`trust.Peer.SideByMap`, `seite_von_karte`; ping answer `seite_karte=ja`), so a locked machine that was
  off while a third one moved it does not adopt it through `noteSideDrift` either: it keeps its side, notes the drift
  „nicht übernommen“ and answers `seite_abgelehnt=ja` (`TestArrangeLockedIgnoresMapDriftFromNeighbour`). A local
  `seamwalk anordnen` clears the mark; an older neighbor that sends no `seite_karte` is adopted as before.
- Map in the GUI: POST `/api/karte {lage: {name: {x,y}}, bewegt: [name]}` → `{zustand, ergebnis{erledigt, umgestellt, hinweise,
  fehler}}` (ctl `karte`, 55 s). The page shows `umgestellt` at once (`mapApplied`) and keeps the dragged layout
  (`mapHold`) until the state shows it, at most 10 s, because remote machines report only with the next ping; without
  that the card jumped back for about two seconds. Before each redraw it measures a card that did not move and shifts
  the new map so that card stays put (`noteAnchor`/`holdAnchor`); card size stays for the session (`mapSize`). If the
  kept grid would no longer fit the box, its empty old columns are dropped and a map that fits is centred, and the dropped
  card is scrolled into view: keeping the anchor at any price had left it cut off at the edge. A map that scrolls fades
  at the edge that has more and shows a „+N ›“ button naming the machines outside (`cue` in drawMap); names split
  before the last hyphen (`nameParts`), so a narrow card shortens the start and keeps the end („rech…-a“). A remote
  machine's dot follows what its neighbors report about it (`netz.Layout`: any link online wins, otherwise off),
  not its own entry, which lives on for up to 2 min after it stops. An order whose far end is off is still entered
  at the reachable end, which answers `nicht_erreicht`/`grund`/`eingetragen`; the page shows it as a yellow hint
  (`NotReached.At`), not as success. `runOp` tries end A first and end B second; a `NotReached` from either end is the hint, never the
  error of the first try (`TestOrderWhoseFirstEndIsOffSaysSo`, found on real hardware). The card line „über X“ names the machine's neighbor on the shortest path over
  pairings from here (`routeTo`), the full path is in its title. The
  dragged positions are saved relative to this machine in `karte.json` (0600, at most 64), so loose and `abseits` parts
  stay where they were dropped (`netz.LayoutHinted`). Only the dark design exists; there is no light theme.
- `tests/netz-dienste.sh` starts five real services from a prepared `peers.json` (square a b / d c, e `abseits` at c):
  whole view seen from a, a drag via order, a swap of b and d (blocked orders resolved by the intermediate step), the
  change reaching e, and 400 for an unknown machine. `NETZ_BLEIBEN=1` keeps them running for a browser.

## Where things go in the project

Plans `docs/plaene/`, decisions `docs/entscheidungen/`, reports `docs/berichte/`, raw data `work/`
(gitignored), Waybar and systemd examples `contrib/`.

## Languages

`README.md` and `AGENTS.md` are written in English. `README.de.md` is the German translation of the README, and
`README.es.md` and `README.pt-BR.md` are the Spanish and Brazilian Portuguese translations: whoever changes `README.md`
updates all translations in the same commit and runs `readme-sprachen stempeln .`. Plans, decisions and reports in `docs/`
stay German.

## README translations

`.github/workflows/readme-uebersetzen.yml` runs when `README.md` changes on the main branch: if a
translation (`README.de.md`, in public repos also `README.es.md`, `README.pt-BR.md`) is stale, it opens an issue for
the Copilot coding agent, which translates, stamps and opens a pull request; review it before merging.
`scripts/copilot_auftrag.py` builds the issue (findings and commit range only, never README text; rules in
`custom_instructions`) and finds an open one only if the workflow or someone with write access opened it.
`nur-uebersetzungen.yml` (`pull_request_target`, runs the base branch's script, never PR code) fails a Copilot pull
request that touches anything but `README.<lang>.md`, including the old path of a rename; it blocks merging only once
`nur-uebersetzungen` is a required check in the ruleset `main-pruefungen`. zizmor runs pinned (`version:` in
`sicherheit.yml`); bump it by hand. Ledger row `copilot-auftrag`.
`scripts/readme_sprachen.py` is a copy from `dev/ablage`; update both files with
`dev/readme-vorlage/scripts/readme-einbauen <repo> --nur-uebersetzen`.
