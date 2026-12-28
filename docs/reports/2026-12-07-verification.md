# Verification of seamwalk (rebuild with 100x) – 2026-12-07

What is checked, with what, and what is not. Basis for the question "can this be handed on?".

## Properties that must never break

Ledger: `verify/ledger.tsv`, checks in the `props_test.go` files, one planted bug each in `verify/red/`,
mutation reports in `verify/mutation/`. `100x verify status` is green (all 8 hold).

| Property | Kind | Mutations caught |
|---|---|---|
| pairing-session | exhaustive | 6 of 6 |
| pairing-protocol | sample | 6 of 7 (the survivor is equivalent: Serve ends after the first success, a second attempt never arrives) |
| channel-trust | sample | 3 of 5 (two survivors hit only one of two protection layers) |
| edge-mode | exhaustive | 5 of 5 |
| clipboard-echo | exhaustive | 6 of 6 |
| file-storage | sample | 5 of 6 (survivor: second protection layer) |
| system-end-to-end | sample | 4 of 4 |
| trust-list-names | sample | 4 of 4 |

Since judge round 2, pairing-protocol also requires: something is stored only when both sides agree; a refusal costs
neither a code nor an attempt.

Bugs found and fixed while checking: the clipboard echo window was 10 min instead of 3 s (repeated copies got lost);
file names were cut in the middle of a UTF-8 character.

## Procedures

- `./check.sh`: gofmt, vet, `go test -race`, build, demo, `tests/two-services.sh` (two real services on one machine,
  14 steps), `tests/first-impression.sh`, `makepkg --printsrcinfo`.
- Demo (`seamwalk demo`), output of 2026-12-07:

```
  seamwalk demo – two machines on this device, mouse, keyboard, microphone and clipboard stay untouched
  ✓     1 ms  Pairing with a 6-digit code
             Code 921 580 on machine-a, typed on machine-b
             Fingerprints exchanged: 67:7e:23:b3… ⇄ 10:fb:bc:11…
  ✓    <1 ms  lan-mouse set up (no manual step)
             machine-a: authorize-key machine-b ba:bc:04:06:2e:80:1e:2a:c1:40:e0:7d:e0:54:8f:d6:0d:8c:af:89:e5:41:ae:a5:e5:1e:87:3d:c2:37:c2:21
             machine-a: add-client   # → Client 0
             machine-a: set-host 0 127.0.0.1
             machine-a: set-ips 0 127.0.0.1
             machine-a: set-port 0 4242
             machine-a: set-position 0 left
             machine-a: # only over the socket, lan-mouse cli has no command for it: UpdateEnterHook 0 "…/seamwalk enter machine-b"
             machine-a: activate 0
             machine-a: save-config
             machine-b: authorize-key machine-a a5:cf:ab:d6:bd:c1:c2:cd:3b:fd:24:e8:d8:21:c0:a4:5a:99:3d:41:22:72:7e:a9:dd:e9:58:8f:a9:e2:13:7e
             machine-b: add-client   # → Client 0
             machine-b: set-host 0 127.0.0.1
             machine-b: set-ips 0 127.0.0.1
             machine-b: set-port 0 4242
             machine-b: set-position 0 right
             machine-b: # only over the socket, lan-mouse cli has no command for it: UpdateEnterHook 0 "…/seamwalk enter machine-a"
             machine-b: activate 0
             machine-b: save-config
  ✓    <1 ms  Layout
               ┌───────────┐    ┌───────────────┐
               │ machine-b │ ◀▶ │ ▸ machine-a ◂ │
               └───────────┘    └───────────────┘
  ✓     6 ms  Ctrl+C on A, Ctrl+V on B
             B has "Greetings from machine-a"
  ✓   300 ms  No echo back
             A sent 1, B received 1, B sent 0
  ✓     5 ms  Image from B to A
             A has image/png, 256 KB
  ✓    29 ms  Send a file
             3 MB to machine-b:~/Downloads/seamwalk/Vacation 2026.jpg, SHA-256 matches
  ✓     1 ms  Dictation on B, transcribed on A
             Mic machine-b → server machine-a → pasted on machine-b: "Dictated on machine-b"
  ✓     1 ms  Mouse goes from A to B, pointer at the edge
             A left at 25 % height → B right edge (5117, 360), active: machine-b
  ✓     1 ms  A foreign machine is refused
             TLS handshake fails, nothing pasted
  All 10 steps succeeded in 355 ms
```

## Independent judge rounds (Opus), status after round 12

- Round 1 (code and behavior): 17 findings, 16 fixed, 1 deferred (dictations over 10 min).
- Round 2 (shipping): 13 findings (5 major), 12 fixed; deferred: a run on two real machines.

## Not checked

- No run on two real machines: the mouse has never actually crossed over yet. The wire to lan-mouse is checked
  against the lan-mouse 0.11.0 source and a rebuilt socket.
- KDE and GNOME not tried on real machines.
