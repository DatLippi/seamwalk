# Pairing hardened against strangers and code knowers

As of: 2026-12-21 · Occasion: security audit 2026-12-20, low findings S11, S12, S20, S21, S27, S28 and the note S39
(report `docs/reports/2026-12-20-security-audit.md`).

## Decision

### Code not on the command line (S11)

- `seamwalk pair ADDRESS --code CODE` no longer exists. The command line is in `/proc/<pid>/cmdline`, which every
  account on the machine can read; a second account could have read the code along and, while the joining side is still
  being asked for the side, paired first itself.
- Whoever gives `--code` gets a message at once with the way that remains: type the code at the prompt or give it on
  standard input (`echo CODE | seamwalk pair ADDRESS`). The prompt reads standard input even without a terminal; `echo` is
  built into the shell and does not appear in the process list.
- Rejected: keeping `--code` with a warning. A warning does not prevent reading along, and the only user in the project
  (`tests/two-services.sh`) gets by with standard input.

### Proof of key in the hello (S12)

- Each side sends in the sealed hello its certificate (`certificate`, DER) and an ECDSA signature (`proof`) over a value
  that arises by HKDF from the CPace key of this attempt and its role (joiner, waiter). The other side checks: port
  1–65535, fingerprint = SHA-256 over exactly this certificate, not its own, signature valid. Only then does `pairCheck`
  see the hello.
- So someone who knows the code cannot have a public fingerprint of another neighbor (which every TLS handshake shows)
  registered under a new or old name, and a broken fingerprint no longer uses up the code on one side only. A proof that
  is passed on does not fit: it holds only for the CPace key of its attempt and for its direction.
- Rejected: taking over the fingerprint only at the first TLS contact. That would have needed a half-paired state in the
  trust list; the proof in the existing hello needs no new message.

### Compatibility with 0.3.3

- Older versions send no proof and overlook the new fields. Both directions end with a refusal that says "older seamwalk
  version … update on both machines", neither side saves, and nobody hangs: a new waiting machine refuses the older
  joining one with `replyRejected` (0.3.3 understands that); a new joining machine denies the confirmation to the older
  waiting machine, which then shows "… refuses: …".
- Whoever still has a machine with 0.3.3 has to update it before the next pairing. Existing pairings stay, the channel is
  unchanged.

### Strangers without the code (S27, S28)

- Connections to the pairing port run side by side until their first message; at most 8 per sender (IPv4 address, IPv6
  per /64), at most 64 in total, above that the connection is closed at once. Silent connections thus hold only their own
  place and keep no joiner from another address out. From the first message on, still only one guesses at a time
  (`turn`), so nobody can guess the code several times at once.
- Only a real guess costs a failed attempt: a valid CPace message after which the hello is wrong or missing. An invalid
  first message (garbage) creates no key and reveals nothing about the code; it no longer counts. Three real guesses
  still lock. That stays on purpose: without a lock a stranger could guess any number of times in 120 seconds. Whoever
  guesses is in the list of attempts with their address.
- Connections without a guess appear at most once per sender and at most eight times per session in the list of attempts.
  With at most three failed attempts and six refusals, the list stays short in terminal and interface instead of growing
  with every connection.

### Cancelling (S21)

- When the context ends (Ctrl+C, "Cancel" in the interface), `ServeCheck` also closes the running connection, and
  `serveOne` no longer agrees right before `Finish(true)`. `ServeCheck` returns only when no attempt is running any more.
  The interface waits for the end of the attempt (`pairRun.done`, at most 3 s) instead of polling in steps.
- The joining side too no longer agrees after a cancel; then neither side saves.

### Refusals (S39)

- Refusals after a proven code (name, side, proof of key, refusal by the joiner) still cost no failed attempt, but after
  six the session locks (`MaxRejections`, `Session.Reject`). The joiner tries occupied sides itself (at most three
  refusals), and there is room left for a second run.
- Rejected: wording the reasons more briefly. They name the matching next step (`--side …`, `--replace`), and whoever
  knows the code is standing in front of the waiting machine's screen anyway.

### Foreign refusal reasons (S20)

- A reason that the other side sends is cleaned with `ui.Clean` on receipt (`Rejected.Reason`), in both directions.
  Before, `joinErr` passed the field uncleaned to the terminal.

## Check

- Regression tests: `internal/pairing/limits_test.go`, `internal/pairing/proof_test.go`,
  `cmd/seamwalk/pair_proof_test.go`; the cases for S11, S12, S20, S21, S27, S28 and S39 fail on the state of 0.3.3.
- Ledger: new rows `pairing-proof` and `pairing-strangers`, extended `pairing-session` (refusals in the exhaustive model)
  and `foreign-text` (reason from the network).
