# lan-mouse comes as a package dependency

> Superseded on 2026-12-08 by `docs/decisions/2026-12-08-own-input-core.md`: seamwalk carries mouse and keyboard itself.

- **Date:** 2026-11-30
- **What:** seamwalk does not ship lan-mouse itself but names it as a dependency. Whoever installs seamwalk gets
  lan-mouse from the package manager along with it (Arch: `extra/lan-mouse`). Where there is no package,
  `seamwalk setup` builds it from source.
- **Why:** This is the usual way on Linux: security updates for lan-mouse arrive through the normal system update,
  distributions are more willing to take packages that do not drag foreign code along, and we keep no copy of our own.
  Whoever installs seamwalk still types only one command. lan-mouse is not modified; improvements go to the lan-mouse
  project as contributions (Lippi, 2026-11-30).
- **Rejected:** lan-mouse as `third_party/lan-mouse` (git subtree) in the repo – briefly done that way on 2026-11-30 and
  taken back: our own copy that we would have to keep up with for good.
