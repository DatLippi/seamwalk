# Interface: ticket against proof, the server proves itself

As of: 2026-12-20 · Occasion: audit 2026-12-20, finding S03 (a stale `gui.json`).

## Starting point

`seamwalk gui` found a running interface through `gui.json` in the runtime folder and sent it the permanent key in the
header `X-Seamwalk-Key` to fetch a ticket. Whether the own interface was still listening there was checked only by a TCP
connection attempt. If the interface ended without cleaning up (SIGHUP when closing the terminal, SIGKILL, a crash),
`gui.json` pointed at a free port. Another account on the machine could occupy it and got the key at the next
`seamwalk gui`, and `seamwalk gui` opened its page in the app window without an address bar.

## Decision

- **The key does not leave the command.** `POST /api/ticket` carries a fresh nonce (32 bytes, hex, header
  `X-Seamwalk-Nonce`) and the proof `HMAC-SHA256(key, "seamwalk-gui-ticket\0" + nonce)` (header `X-Seamwalk-Proof`). The
  server issues a ticket only for a valid nonce and a matching proof. It no longer accepts the key itself.
- **The server proves itself.** Next to the ticket, the answer carries `proof` =
  `HMAC-SHA256(key, "seamwalk-gui-server\0" + nonce)`. `seamwalk gui` uses the ticket only if the proof is right. The two
  labels make sure that a foreign server cannot mirror the proof back as its own.
- **If the proof is missing, a new interface of its own starts.** It overwrites `gui.json`. An older interface deletes
  `gui.json` at its end only as long as the file still has its own content.
- **SIGHUP ends every command in an orderly way** (next to Ctrl+C and SIGTERM), so that the `defer` cleanups run. Against
  SIGKILL and crashes this does not help. That is what the proof is for.

## Deviation from the audit's proposal

The proposal was an intermediate step: first a challenge with the nonce, and only after the server's proof send the key in
the header. The method here needs one request less and does not send the key at all. That also removes the time window
between proof and ticket request in which the server could have been swapped.

## Rejected

- **Checking PID or UID of the listening socket** (through `/proc/net/tcp` and `/proc/<pid>/fd`): that depends on Linux
  details and leaves the time window between the check and the request open. The proof by key covers both and can be
  tested without platform code.
- **Remembering seen nonces on the server (against replay):** a proof is seen only by whoever holds the port that
  `seamwalk gui` turns to. As long as the own interface is running, it holds it itself. A stranger thus sees proofs only
  for a key whose interface has already ended. Every start creates a new key.

## Check

`TestTicketNeedsProofAndServerProvesKey` (server), `TestFetchTicketNeverHandsKeyToForeignServer`,
`TestFetchTicketFromOwnServer`, `TestSIGHUPRemovesGUIJSON`, `TestEndingGUIKeepsNewerGUIJSON` (command). Ledger rows
`gui-access` (16 of 16 mutations caught) and `gui-key` (5 of 5).

Not covered: during a simultaneous update, an old `seamwalk gui` cannot read a proof from a new interface and vice versa.
Then a second interface starts. That is harmless, because the old one ends as soon as its window is closed.
