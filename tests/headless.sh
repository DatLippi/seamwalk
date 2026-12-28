#!/usr/bin/env bash
# Headless check run for the Wayland backend: two invisible Sways (swa sends, swb receives) with the real packages
# visit and input/wayland. Does not touch the machine's mouse and keyboard. Needs sway and xkbcli (libxkbcommon).
# Checks: the keymap travels along (AltGr, Shift, Z/Y), key repeat, Esc after click and scroll, across and back several
# times, lock screen on both sides, several monitors including unplugging and plugging in, foreign keymaps (broken,
# include on a FIFO, switching without a descriptor leak; Go tests TestHeadless* in internal/input/wayland with their
# own Sway).
# Usage: tests/headless.sh [scenario …]   (without one, all; RAW=1 shows the log of every run)
set -uo pipefail
cd "$(dirname "$0")/.."
for t in sway swaymsg xkbcli; do
  command -v "$t" >/dev/null || { echo "skipped: $t missing"; exit 0; }
done
# Own folder per run (keep it short: Wayland sockets allow at most 108 characters of path); programs live in it too.
RUN=$(mktemp -d "${XDG_RUNTIME_DIR:-/tmp}/swk.XXXXXX")
BIN=$RUN/bin; mkdir -p "$BIN"
PIDS=()
trap 'stop; rm -rf "$RUN"' EXIT
for p in seat window lock visit; do go build -o "$BIN/$p" "./tests/headless/$p" || exit 1; done

# stop ends exactly the processes this run started (by PID, not by name).
stop() {
  [ ${#PIDS[@]} -gt 0 ] && kill "${PIDS[@]}" 2>/dev/null
  for _ in $(seq 50); do kill -0 "${PIDS[@]}" 2>/dev/null || break; sleep 0.1; done
  PIDS=()
  rm -rf "$RUN/swa" "$RUN/swb"
}

# start <name> <monitors> <layout>: headless Sway under $RUN/<name> with a keyboard of that layout and a pointer.
start() {
  local R=$RUN/$1; mkdir -p -m700 "$R"; printf '%b' "$2" >"$R/config"
  env -u WAYLAND_DISPLAY -u HYPRLAND_INSTANCE_SIGNATURE -u SWAYSOCK XDG_RUNTIME_DIR="$R" \
    WLR_HEADLESS_OUTPUTS="$(grep -c '^output' "$R/config")" WLR_BACKENDS=headless WLR_LIBINPUT_NO_DEVICES=1 \
    WLR_RENDERER=pixman setsid sway -c "$R/config" >"$R/sway.log" 2>&1 &
  PIDS+=($!)
  for _ in $(seq 50); do [ -S "$R/wayland-1" ] && break; sleep 0.1; done
  XDG_RUNTIME_DIR="$R" WAYLAND_DISPLAY=wayland-1 setsid "$BIN/seat" "$3" >"$R/seat.log" 2>&1 &
  PIDS+=($!)
  sleep 0.5
}

ONE='output HEADLESS-1 resolution 1920x1080 position 0 0\n'
TWO='output HEADLESS-1 resolution 1920x1080 position 0 0\noutput HEADLESS-2 resolution 1280x720 position 1920 200\n'
TWO_B='output HEADLESS-1 resolution 1920x1080 position 1280 0\noutput HEADLESS-2 resolution 2560x1440 scale 2 position 0 0\n'
FAILED=0

# run <name> <monitors A> <monitors B> <layout A> <layout B> <scenario> [env …]: sets $OUT and $WINDOW.
run() {
  local name=$1; stop
  start swa "$2" "$4"; start swb "$3" "$5"
  XDG_RUNTIME_DIR=$RUN/swb WAYLAND_DISPLAY=wayland-1 setsid "$BIN/window" >"$RUN/swb/window.log" 2>&1 &
  PIDS+=($!)
  sleep 0.8
  OUT=$(env HEADLESS_RUN="$RUN" "${@:7}" timeout 120 "$BIN/visit" "$6" 2>&1); local rc=$?
  [ -z "${RAW:-}" ] || { echo "=== $name"; echo "$OUT"; } >&2
  WINDOW=$(cat "$RUN/swb/window.log")
  if [ $rc -ne 0 ] || grep -q '^FAIL' <<<"$OUT"; then
    echo "✗ $name"; grep -E '^(FAIL|panic|Monitor)' <<<"$OUT" | sed 's/^/    /'
    tail -n 5 "$RUN"/sw[ab]/sway.log 2>/dev/null | sed 's/^/    /' # why a Sway dropped the connection, if it says so
    FAILED=1; return 1
  fi
}
ok()     { echo "✓ $1"; }
no()     { echo "✗ $1"; FAILED=1; }
expect() { local name=$1; if eval "$2"; then ok "$name"; else no "$name"; fi; }
keys()   { grep '^key' <<<"$WINDOW" | awk '$3==1{printf "%s ", $2}'; }

scenario_keymap() {
  run "keymap: German → US receiver" "$ONE" "$ONE" de us keys || return
  local b; b=$(grep '^keymap' <<<"$WINDOW" | awk '{print $2}' | tr '\n' ' ')
  expect "keys arrive (AltGr, Q, Shift, 2, Z, Y)" '[ "$(keys)" = "100 16 42 3 44 21 " ]'
  expect "AltGr arrives as Mod5 (LevelThree), Shift as Shift" 'grep -q "^mods 128 " <<<"$WINDOW" && grep -q "^mods 1 " <<<"$WINDOW"'
  # Keymaps: own (us) → the sender's (de) → after the visit the own one again.
  expect "receiver takes the sender's keymap and restores its own afterwards" \
    'set -- $b; [ $# -ge 3 ] && [ "$1" = "${!#}" ] && [ "$2" != "$1" ]'
  run "keymap: receiver without \"keymap=yes\"" "$ONE" "$ONE" de us keys NO_KEYMAP=1 || return
  expect "without the promise the receiver's keymap stays" \
    '[ "$(grep "^keymap" <<<"$WINDOW" | sort -u | wc -l)" = 1 ]'
}

scenario_hold() {
  run "hold a key" "$ONE" "$ONE" de de hold || return
  local d; d=$(grep '^key 30 ' <<<"$WINDOW" | awk '{print $4}' | tr '\n' ' ')
  expect "the window knows the receiver's repeat rate" 'grep -q "^repeat [1-9]" <<<"$WINDOW"'
  expect "one press, one release after about 1.5 s (the repeat happens over there)" \
    'set -- $d; [ $# = 2 ] && [ $(( $2 - $1 )) -ge 1200 ] && [ $(( $2 - $1 )) -le 2000 ]'
}

scenario_esc() {
  run "Esc after click and scroll" "$ONE" "$ONE" de de esc || return
  expect "30 of 30 Esc pressed and released" \
    '[ "$(grep -c "^key 1 1 " <<<"$WINDOW")" = 30 ] && [ "$(grep -c "^key 1 0 " <<<"$WINDOW")" = 30 ]'
}

scenario_back_and_forth() {
  run "across and back three times" "$ONE" "$ONE" de de back-and-forth && ok "across and back three times"
}

scenario_lock() {
  run "lock on the sender" "$ONE" "$ONE" de de lock-sender || return
  expect "lock on the sender: the visit ends, then across again" 'grep -q "^key 31 1" <<<"$WINDOW"'
  run "lock on the receiver" "$ONE" "$ONE" de de lock-receiver || return
  expect "lock on the receiver: the key goes into the lock field, not the window; then back" \
    '! grep -q "^key 30 " <<<"$WINDOW"'
}

# The visit log names the target and the side as "b (right, 47 %)"; the receiver's log lines start with "B: ".
scenario_monitors() {
  run "two monitors" "$TWO" "$TWO_B" de de back-and-forth || return
  expect "edge at the outer monitor, height stays (47 %)" 'grep -q "^A: .* b (right, 47 %)" <<<"$OUT"'
  run "unplug the outer monitor" "$TWO" "$ONE" de de back-and-forth BEFORE="output HEADLESS-2 disable" || return
  expect "after unplugging the edge is on the remaining monitor" 'grep -q "^A: .* b (right, 50 %)" <<<"$OUT"'
  run "unplug and plug in again" "$TWO" "$ONE" de de back-and-forth \
    BEFORE="output HEADLESS-2 disable|output HEADLESS-2 enable" || return
  expect "after plugging in again the edge is on the outer monitor again" 'grep -q "^A: .* b (right, 47 %)" <<<"$OUT"'
}

scenario_corner() {
  run "across a corner" "$ONE" "$ONE" de de back-and-forth CORNER=1 || return
  expect "across a corner: out on the left, in at the bottom, across and back three times" \
    'grep -q "^A: .* b (left" <<<"$OUT" && grep -q "^B: .*bottom" <<<"$OUT"'
}

scenario_foreign_keymap() {
  stop
  local out
  out=$(HEADLESS_RUN="$RUN" SEAMWALK_HEADLESS=1 timeout 180 go test -count=1 -v -run '^TestHeadless' ./internal/input/wayland/ 2>&1)
  [ -z "${RAW:-}" ] || { echo "=== foreign keymap"; echo "$out"; } >&2
  grep -E '^\s+headless_test' <<<"$out" | sed 's/^/    /'
  expect "foreign keymap: broken one and include on a FIFO refused, compositor and connection stay, no descriptor leak" \
    'grep -q "^ok" <<<"$out" && ! grep -q -- "--- SKIP" <<<"$out"'
}

ALL="keymap hold esc back_and_forth lock monitors corner foreign_keymap"
for s in ${@:-$ALL}; do "scenario_${s//-/_}"; done
[ $FAILED = 0 ] && echo "headless: all green" || { echo "headless: failures"; exit 1; }
