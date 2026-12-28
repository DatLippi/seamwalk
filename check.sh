#!/usr/bin/env bash
# Self-test: format, vet, tests (with the race detector), tests of the workflow scripts (scripts/test_*.py), the scan
# for German left in the repo (scripts/check_english.py), build,
# demo, two real services, the network map with five services, headless Wayland run (only with sway and xkbcli), headless
# KDE and GNOME (only with podman and the image that tests/headless-portal.sh builds once), package description. Touches neither mouse, keyboard, mic nor clipboard.
set -euo pipefail
cd "$(dirname "$0")"
step() { printf '\n== %s\n' "$*"; }
step "gofmt";        test -z "$(gofmt -l cmd internal tests)" || { gofmt -l cmd internal tests; exit 1; }
step "go vet";       go vet ./...
step "go test -race"; go test -race -count=1 ./...
step "Scripts";      PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s scripts -p 'test_*.py'
step "English";      PYTHONDONTWRITEBYTECODE=1 python3 scripts/check_english.py
step "Build";        go build -o seamwalk ./cmd/seamwalk
# The demo gets its own settings folder: the settings and a running service of this machine (an older version, say)
# must not change the result.
step "Demo";         demo_home="$(mktemp -d)"; NO_COLOR=1 SEAMWALK_HOME="$demo_home" ./seamwalk demo; rm -rf "$demo_home"
step "Two services"; ./tests/two-services.sh
step "Network map with five services"; ./tests/mesh-services.sh
portal_log="$(mktemp)"; IF_BUILT=1 ./tests/headless-portal.sh >"$portal_log" 2>&1 & portal=$! # beside the Sways, about a minute
if command -v sway >/dev/null && command -v xkbcli >/dev/null; then
  step "Headless (two invisible Sways)"; ./tests/headless.sh
else
  step "Headless skipped: sway or xkbcli (libxkbcommon) missing – the Wayland backend stays unchecked here"
fi
step "Headless (KDE and GNOME over their portals)"
wait "$portal" && portal=0 || portal=$?; cat "$portal_log"; rm -f "$portal_log"; test "$portal" = 0
if command -v makepkg >/dev/null; then
  step "PKGBUILD";   makepkg --printsrcinfo >/dev/null && echo ok
fi
printf '\nall green\n'