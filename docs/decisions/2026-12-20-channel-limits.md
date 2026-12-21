# Limits of the channel after the header and per sender

As of: 2026-12-20 · Occasion: audit 2026-12-20, findings S02, S06 and S09 (`internal/channel`, `internal/node`).

## Decision

- **Tracked to the end.** Every connection stays tracked in the server (`live`) from the handshake to the end of
  `serveConn`. `DropPeer` closes streams and every request whose payload has not fully arrived yet. As soon as the last
  byte is read (`settle`, at once for length 0), `DropPeer` lets the request run to its end.
- **Check again before the effect.** `handleClip` and `handleFile` ask `stillPaired` right before their effect (setting
  the clipboard, keeping the file and reporting it). That closes the gap between "payload fully there" and "effect";
  unpairing always removes the entry before `DropPeer`.
- **Progress deadline.** After the header, every read of the payload and every piece of the answer (64 KiB) may wait at
  most `BodyIdle` (30 s) for the other side. A payload that ends before the last byte is an error
  (`io.ErrUnexpectedEOF`), not a shortened clipboard.
- **Limit per fingerprint.** A paired machine holds at most `MaxLivePerPeer` (16) connections open at once, before the
  header, requests and streams together. The next one gets the refusal "too many open connections from this machine".
  Other paired machines are not affected.
- **Accept.** EMFILE and ENFILE count as passing: `Serve` waits (5 ms, doubled up to 1 s) and keeps accepting.
- **Places before the header.** Foreign senders count per IPv4 address and per IPv6 /64. The address of a paired machine
  (`trust.Peer.Addr`) counts per full address under its own key and does not count toward `MaxPending`. So a stranger
  with many addresses, even from the same /64 in the LAN, does not lock the paired machines out.

## Where the proposal was too narrow

- "Tracked until the end of the handler so that DropPeer closes it", taken literally, would have swallowed the answer to
  "farewell": its handler unpairs itself and calls `DropPeer`, which would then close its own connection;
  `seamwalk unpair` reported "not reachable". So the request stays tracked to the end (for the limit) but can be closed
  only as long as payload is missing. What takes effect afterwards is secured by the repeated check.
- "Deadline depending on `length`": a total deadline from length and minimum rate aborts large files over slow paths
  (relay, weak Wi-Fi) without anyone attacking. A progress deadline per read was chosen. How much a paired machine can
  tie up at most is limited by `MaxLivePerPeer` (for the clipboard about 16 × 20 MB).
- "Keep places free for paired machines": instead of a fixed share of `MaxPending`, addresses of paired machines do not
  count toward the total limit at all. A fixed share would again be a common pot that a stranger in the same /64 could
  have filled.

## Rejected

- **Total deadline per request** (see above).
- **One clipboard per neighbor at a time:** a second quick copy would fail, and the sender would consider the neighbor
  off until the next ping.
- **Up-front buffer of the full length** for the clipboard: occupied memory with the header already, before a byte
  arrives.

## Limits

- An address of a paired machine that has changed (DHCP, changing IPv6 privacy addresses) counts like a stranger until a
  ping from it arrives (`handlePing` learns the address). This ping itself needs a place before the header. If a stranger
  keeps 8 silent connections open at the same IPv4 address or in the same IPv6 /64, the machine with the new address stays
  locked out until the stranger stops. Before the correction this took 64 addresses, now one in the same /64 is enough.
  Machines with an unchanged address are not affected.
- A paired machine can still hold up to 16 connections with one byte per 30 s. Paired means full trust (README, section
  "Security"); the limit prevents this from becoming the end of the service.

## Check

`TestDropPeerClosesRequestWaitingForBody`, `TestBodyCutShortIsAnError`, `TestAnsweredRequestSurvivesDropPeer`,
`TestStalledBodyEndsAfterIdle`, `TestUnreadResponseEndsAfterIdle`, `TestRequestsPerPeerAreLimited`,
`TestServeKeepsAcceptingAfterTooManyFiles`, `TestPairedAddressKeepsPlaceAgainstManyStrangers`,
`TestIPv6StrangersCountPerPrefix` (`internal/channel`), `TestClipboardRequestCutOffByUnpair`,
`TestFileRequestCutOffByUnpair`, `TestEffectsNeedPeerStillPaired` (`internal/node`). All except
`TestAnsweredRequestSurvivesDropPeer` fail on the state before the correction. Ledger row `channel-trust`
(27 of 27 mutations caught).
