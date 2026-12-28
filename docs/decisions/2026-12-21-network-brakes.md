# Network and service: unpairing without `reload`, finds in the network, counter without end, brakes per neighbor

As of: 2026-12-21 · Occasion: audit 2026-12-20, findings S22, S29, S30, S31, S33 and S43 (`internal/channel`,
`internal/node`, `cmd/seamwalk`).

## Decision

- **Unpairing when `reload` does not arrive (S22).** `seamwalk unpair` (and the interface) reports an error
  (`staleService`) if it is not certain that a running service has taken over the new list: without `XDG_RUNTIME_DIR`
  there is no way to check whether one is running; a control socket that does not answer `reload` counts the same. If no
  service is running, there is nothing to report. The neighbor is removed from `peers.json` in every case. The service
  also rereads the trust list itself on every ping tick (`PingEvery`, 15 s) (`syncStore`) and ends what a vanished
  neighbor still has open, entries from `TakeGone` after an own change included.
- **Checking finds in the network (S29).** After three missed pings, `noteMiss` pings all finds under the neighbor's name
  at once (`probeFound`, at most 16, through `Client.CallAt` with the stored fingerprint, deadline 3 s after the search).
  The first address that gets through the handshake is stored. False mDNS entries in front of the real one no longer keep
  it away.
- **Counter "who has the mouse" without end (S30).** The counter wraps around; "newer" means at most 2^63 ahead
  (serial-number arithmetic like RFC 1982, `newerSeq`). There is no limit any more that a neighbor could drive it to;
  after every reported value, the next real change wins again everywhere.
- **Brakes per neighbor (S31).** `lock` is executed per neighbor at most every 3 s, further ones get a refusal. Address,
  port and seat claim from incoming pings are stored by the service in one write and at most every 10 s per neighbor; a
  skipped change comes with the next ping (a service pings every 15 s). Notifications "File from …" come once at once per
  neighbor, further files within 5 s are combined into one notification at the end of the window ("4 more files"). The
  log still names every file with its path.
- **Session tickets off (S33).** Server and client set `SessionTicketsDisabled`. On a resumption, Go did not check
  `VerifyPeerCertificate`; an unpaired machine got through the handshake, and only the second check stopped it. Every
  connection is a request of its own anyway, a full handshake costs little here.
- **Refused handshakes throttled (S43).** Per sender (IPv4 address, IPv6 /64) at most one line per minute, the next one
  names the number of throttled attempts. The throttle remembers 256 senders; all further ones count together. A stranger
  thus brings at most 257 lines per minute into the log instead of one per attempt.

## Where the proposal was too narrow

- **"Name only from the trust list" (correction proposal for S30)** is not implemented: in the chain b–a–c, c learns from
  a that b has the mouse although c is not paired with b. A paired neighbor can report itself as active anyway; the damage
  of the finding was the dead counter, not the name.
- **"Limit jumps" (S30)** is rejected in favor of serial-number arithmetic: a freshly started machine begins at 0 or 1 and
  has to take over the group's counter in one jump, however large it is. With a jump limit it would stay cut off after
  a long runtime of the group; with an exception for fresh machines, a neighbor could set exactly that one to the edge.
- **"Reload peers.json by mtime before every accept" (S22)** is not implemented; the tick is enough. An unpaired machine
  gets in at most until the next tick (15 s), and only if `reload` did not arrive. Then the command now says so.
- **Ping changes:** What is throttled are the changes that write `peers.json` (address, port, seat). Capabilities
  (`input`, `keymap`, `corner`) and "active" change only memory and stay unthrottled, so that edges and "who has the
  mouse" do not lag behind.

## Rejected

- **`VerifyConnection` instead of tickets off (S33):** would also hold on resumption, but tickets bring nothing with one
  connection per request between two machines in the LAN, and without them the special case does not exist at all.
- **Checking finds one after the other (S29):** Every silent find cost up to 5 s of waiting, and `PingAll` waits for
  `noteMiss`. Checked at the same time, the search ends with the first real hit.
- **Reporting success when a lock is throttled (S31):** Whoever unlocks and locks again within 3 s would stay unnoticed
  unlocked on this machine. The refusal is in the sender's log.
