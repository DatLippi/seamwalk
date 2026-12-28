#!/bin/bash
# Plays visits between a real KDE and a real GNOME over their portals, headless in a container: once from KDE to GNOME
# and once back, at the same time. The real desktop is not touched. Needs podman.
#
#   tests/headless-portal.sh [scenario …]   default: all but reconnect. The first run builds the image (about 5 minutes, 3 GB).
#   IF_BUILT=1   skip instead of building (as ./check.sh does)
#   NEWEST=1     today's KDE and GNOME instead of the pinned ones; builds them anew each time
#   RAW=1        print every log
#
# Nobody can click a consent dialog there, so the permissions are stored beforehand as if the user had allowed them
# once (tests/headless/portal/seed.go). The dialogs themselves and a lock by a real login stay a hand check.
set -u
cd "$(dirname "$0")/.."
all=(back_and_forth parked corner hold esc lock monitors stress)
extra=reconnect # not in the default: it provokes a crash of gnome-shell itself (mutter #5327)
scenarios=("$@"); [ $# = 0 ] && scenarios=("${all[@]}")
for s in "${scenarios[@]}"; do
  [[ " ${all[*]} $extra " == *" $s "* ]] || { echo "unknown scenario $s (there are: ${all[*]} $extra)"; exit 2; }
done
command -v podman >/dev/null || { echo "skipped: podman is missing"; exit 0; }

files=tests/headless/portal
if [ -n "${NEWEST:-}" ]; then
  image=localhost/seamwalk-portal:newest
  podman build -q --no-cache --memory 3g --build-arg DATE=newest -t "$image" "$files" >/dev/null || exit 1
else
  image=localhost/seamwalk-portal:$(sha256sum "$files/Containerfile" | cut -c1-12)
  if ! podman image exists "$image"; then
    [ -n "${IF_BUILT:-}" ] && { echo "skipped: no image yet, tests/headless-portal.sh builds it"; exit 0; }
    echo "building the image once (about 5 minutes)"
    podman build -q --memory 3g -t "$image" "$files" >/dev/null || exit 1
  fi
fi

run=$(mktemp -d) id=seamwalk-portal-$$
trap 'podman rm -f -t 0 "$id-kde" "$id-gnome" >/dev/null 2>&1; rm -rf "$run"' EXIT
trap 'exit 130' INT TERM
CGO_ENABLED=0 go build -o "$run/bin/" ./tests/headless/portal ./tests/headless/window || exit 1

play() { # play SENDER RECEIVER
  timeout 300 podman run --rm --init --name "$id-$1" --network none --memory 2g --cpus 3 \
    -v "$PWD/$files:/test:ro" -v "$run/bin:/bin/helpers:ro" \
    -v "$PWD/contrib/desktop/seamwalk.desktop:/usr/share/applications/seamwalk.desktop:ro" \
    "$image" /test/run.sh "$1" "$2" "${scenarios[@]}" >"$run/$1.log" 2>&1
}
play kde gnome & play gnome kde & wait

fail=0
for pair in "kde gnome" "gnome kde"; do
  read -r a b <<<"$pair"
  log=$run/$a.log
  [ -n "${RAW:-}" ] && cat "$log"
  for s in "${scenarios[@]}"; do
    case $(grep "^result $s " "$log") in
      "result $s 0") echo "✓ $a → $b: $s" ;;
      *) echo "✗ $a → $b: $s"; fail=1; bad=1 ;;
    esac
  done
  if [ -n "${bad:-}" ]; then
    [ -n "${RAW:-}" ] || { grep -v "^log " "$log" | grep "^FAIL\|^not ready\|^window:\|^no way" || tail -n 40 "$log"; echo "(RAW=1 prints the whole log)"; }
    bad=
  fi
done
exit $fail
