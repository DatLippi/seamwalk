# Home network as the default, Tailscale as a network mode, pairing by code

- **Date:** 2026-11-30
- **What:** Machines find each other by mDNS in the home network and pair by a short code (PAKE, e.g. SPAKE2); after
  that all seamwalk data runs over TLS with the paired certificates. The network mode `tailscale` gets the peers from
  `tailscale status --json` and listens only on the tailnet address; pairing and encryption stay the same.
- **Why:** seamwalk should be usable for everyone, as simple as Mouse without Borders, and not depend on a VPN. One
  transport for clipboard, files and dictation keeps the code small.
- **Rejected:** Taildrop for files and `tailscale whois` for the access check – both worked only inside the tailnet.
