#!/usr/bin/env bash
# Kopfloser Prüflauf für das Wayland-Backend: zwei unsichtbare Sways (swa sendet, swb empfängt) mit den echten Paketen
# visit und input/wayland. Fasst Maus und Tastatur des Rechners nicht an. Braucht sway und xkbcli (libxkbcommon).
# Prüft: Belegung reist mit (AltGr, Shift, Z/Y), Tastenwiederholung, Esc nach Klick und Scrollen, mehrmals hin und
# zurück, Sperrbildschirm auf beiden Seiten, mehrere Monitore samt Ab- und Anstecken, fremde Belegungen (kaputt, include
# auf eine FIFO, Wechsel ohne Deskriptor-Leck; Go-Tests TestKopflos* in internal/input/wayland mit eigenem Sway).
# Aufruf: tests/kopflos.sh [szenario …]   (ohne Angabe alle; ROH=1 zeigt das Protokoll jedes Laufs)
set -uo pipefail
cd "$(dirname "$0")/.."
for t in sway swaymsg xkbcli; do
  command -v "$t" >/dev/null || { echo "übersprungen: $t fehlt"; exit 0; }
done
# Eigener Ordner je Lauf (kurz halten: Wayland-Sockets vertragen höchstens 108 Zeichen Pfad); Programme laufen mit.
RUN=$(mktemp -d "${XDG_RUNTIME_DIR:-/tmp}/swk.XXXXXX")
BIN=$RUN/bin; mkdir -p "$BIN"
PIDS=()
trap 'stop; rm -rf "$RUN"' EXIT
for p in sitz fenster sperre besuch; do go build -o "$BIN/$p" "./tests/kopflos/$p" || exit 1; done

# stop beendet genau die Prozesse, die dieser Lauf gestartet hat (nach PID, nicht nach Namen).
stop() {
  [ ${#PIDS[@]} -gt 0 ] && kill "${PIDS[@]}" 2>/dev/null
  for _ in $(seq 50); do kill -0 "${PIDS[@]}" 2>/dev/null || break; sleep 0.1; done
  PIDS=()
  rm -rf "$RUN/swa" "$RUN/swb"
}

# start <name> <monitore> <layout>: kopfloser Sway unter $RUN/<name> mit Tastatur der Belegung und Zeiger.
start() {
  local R=$RUN/$1; mkdir -p -m700 "$R"; printf '%b' "$2" >"$R/config"
  env -u WAYLAND_DISPLAY -u HYPRLAND_INSTANCE_SIGNATURE -u SWAYSOCK XDG_RUNTIME_DIR="$R" \
    WLR_HEADLESS_OUTPUTS="$(grep -c '^output' "$R/config")" WLR_BACKENDS=headless WLR_LIBINPUT_NO_DEVICES=1 \
    WLR_RENDERER=pixman setsid sway -c "$R/config" >"$R/sway.log" 2>&1 &
  PIDS+=($!)
  for _ in $(seq 50); do [ -S "$R/wayland-1" ] && break; sleep 0.1; done
  XDG_RUNTIME_DIR="$R" WAYLAND_DISPLAY=wayland-1 setsid "$BIN/sitz" "$3" >"$R/sitz.log" 2>&1 &
  PIDS+=($!)
  sleep 0.5
}

EIN='output HEADLESS-1 resolution 1920x1080 position 0 0\n'
ZWEI='output HEADLESS-1 resolution 1920x1080 position 0 0\noutput HEADLESS-2 resolution 1280x720 position 1920 200\n'
ZWEI_B='output HEADLESS-1 resolution 1920x1080 position 1280 0\noutput HEADLESS-2 resolution 2560x1440 scale 2 position 0 0\n'
FEHLER=0

# lauf <name> <monitore A> <monitore B> <layout A> <layout B> <szenario> [env …]: legt $OUT und $FENSTER an.
lauf() {
  local name=$1; stop
  start swa "$2" "$4"; start swb "$3" "$5"
  XDG_RUNTIME_DIR=$RUN/swb WAYLAND_DISPLAY=wayland-1 setsid "$BIN/fenster" >"$RUN/swb/fenster.log" 2>&1 &
  PIDS+=($!)
  sleep 0.8
  OUT=$(env KOPFLOS_RUN="$RUN" "${@:7}" timeout 120 "$BIN/besuch" "$6" 2>&1); local rc=$?
  [ -z "${ROH:-}" ] || { echo "=== $name"; echo "$OUT"; } >&2
  FENSTER=$(cat "$RUN/swb/fenster.log")
  if [ $rc -ne 0 ] || grep -q '^FEHLER' <<<"$OUT"; then
    echo "✗ $name"; grep -E '^(FEHLER|panic|Monitor)' <<<"$OUT" | sed 's/^/    /'; FEHLER=1; return 1
  fi
}
ok()   { echo "✓ $1"; }
nein() { echo "✗ $1"; FEHLER=1; }
erwarte() { local name=$1; if eval "$2"; then ok "$name"; else nein "$name"; fi; }
tasten() { grep '^taste' <<<"$FENSTER" | awk '$3==1{printf "%s ", $2}'; }

szenario_belegung() {
  lauf "Belegung: deutsch → US-Empfänger" "$EIN" "$EIN" de us tasten || return
  local b; b=$(grep '^belegung' <<<"$FENSTER" | awk '{print $2}' | tr '\n' ' ')
  erwarte "Tasten kommen an (AltGr, Q, Shift, 2, Z, Y)" '[ "$(tasten)" = "100 16 42 3 44 21 " ]'
  erwarte "AltGr kommt als Mod5 (LevelThree), Shift als Shift" 'grep -q "^mods 128 " <<<"$FENSTER" && grep -q "^mods 1 " <<<"$FENSTER"'
  # Belegungen: eigene (us) → die des Senders (de) → nach dem Besuch wieder die eigene.
  erwarte "Empfänger übernimmt die Belegung des Senders und stellt danach die eigene wieder her" \
    'set -- $b; [ $# -ge 3 ] && [ "$1" = "${!#}" ] && [ "$2" != "$1" ]'
  lauf "Belegung: Empfänger ohne „belegung=ja“" "$EIN" "$EIN" de us tasten OHNE_BELEGUNG=1 || return
  erwarte "ohne Zusage bleibt die Belegung des Empfängers" \
    '[ "$(grep "^belegung" <<<"$FENSTER" | sort -u | wc -l)" = 1 ]'
}

szenario_halten() {
  lauf "Taste halten" "$EIN" "$EIN" de de halten || return
  local d; d=$(grep '^taste 30 ' <<<"$FENSTER" | awk '{print $4}' | tr '\n' ' ')
  erwarte "Fenster kennt die Wiederholrate des Empfängers" 'grep -q "^wiederholung [1-9]" <<<"$FENSTER"'
  erwarte "ein Drücken, ein Loslassen nach etwa 1,5 s (wiederholt wird drüben)" \
    'set -- $d; [ $# = 2 ] && [ $(( $2 - $1 )) -ge 1200 ] && [ $(( $2 - $1 )) -le 2000 ]'
}

szenario_esc() {
  lauf "Esc nach Klick und Scrollen" "$EIN" "$EIN" de de esc || return
  erwarte "30 von 30 Esc drücken und loslassen" \
    '[ "$(grep -c "^taste 1 1 " <<<"$FENSTER")" = 30 ] && [ "$(grep -c "^taste 1 0 " <<<"$FENSTER")" = 30 ]'
}

szenario_hin_und_her() {
  lauf "dreimal hin und zurück" "$EIN" "$EIN" de de hin-und-her && ok "dreimal hin und zurück"
}

szenario_sperre() {
  lauf "Sperre auf dem Sender" "$EIN" "$EIN" de de sperre-sender || return
  erwarte "Sperre auf dem Sender: Besuch endet, danach wieder hinüber" 'grep -q "^taste 31 1" <<<"$FENSTER"'
  lauf "Sperre auf dem Empfänger" "$EIN" "$EIN" de de sperre-empfaenger || return
  erwarte "Sperre auf dem Empfänger: Taste ins Sperrfeld, nicht ins Fenster; danach zurück" \
    '! grep -q "^taste 30 " <<<"$FENSTER"'
}

szenario_monitore() {
  lauf "zwei Monitore" "$ZWEI" "$ZWEI_B" de de hin-und-her || return
  erwarte "Kante am äußeren Monitor, Höhe bleibt (47 %)" 'grep -q "Zeiger zu b (rechts, 47 %)" <<<"$OUT"'
  lauf "äußeren Monitor abstecken" "$ZWEI" "$EIN" de de hin-und-her VORHER="output HEADLESS-2 disable" || return
  erwarte "nach dem Abstecken liegt die Kante am verbliebenen Monitor" 'grep -q "Zeiger zu b (rechts, 50 %)" <<<"$OUT"'
  lauf "ab- und wieder anstecken" "$ZWEI" "$EIN" de de hin-und-her \
    VORHER="output HEADLESS-2 disable|output HEADLESS-2 enable" || return
  erwarte "nach dem Wiederanstecken liegt die Kante wieder am äußeren Monitor" 'grep -q "Zeiger zu b (rechts, 47 %)" <<<"$OUT"'
}

szenario_eck() {
  lauf "über Eck" "$EIN" "$EIN" de de hin-und-her ECK=1 || return
  erwarte "über Eck: links hinaus, unten hinein, dreimal hin und zurück" \
    'grep -q "Zeiger zu b (links" <<<"$OUT" && grep -q "an der Kante unten" <<<"$OUT"'
}

szenario_fremde_belegung() {
  stop
  local out
  out=$(KOPFLOS_RUN="$RUN" SEAMWALK_KOPFLOS=1 timeout 180 go test -count=1 -v -run '^TestKopflos' ./internal/input/wayland/ 2>&1)
  [ -z "${ROH:-}" ] || { echo "=== fremde Belegung"; echo "$out"; } >&2
  grep -E '^\s+kopflos_test' <<<"$out" | sed 's/^/    /'
  erwarte "fremde Belegung: kaputte und include auf FIFO abgewiesen, Compositor und Verbindung bleiben, kein Deskriptor-Leck" \
    'grep -q "^ok" <<<"$out" && ! grep -q -- "--- SKIP" <<<"$out"'
}

ALLE="belegung halten esc hin_und_her sperre monitore eck fremde_belegung"
for s in ${@:-$ALLE}; do "szenario_${s//-/_}"; done
[ $FEHLER = 0 ] && echo "kopflos: alles grün" || { echo "kopflos: Fehler"; exit 1; }
