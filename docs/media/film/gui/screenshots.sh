#!/usr/bin/env bash
# Screenshots of the real seamwalk interface for the film's GUI part.
# Starts three real seamwalk services on this machine (notebook – desktop – laptop in a row, fake desktop, no mDNS,
# touches neither mouse, keyboard nor clipboard), opens the interface of "desktop" and photographs its pages with
# headless Chrome. Built after tests/mesh-services.sh of the seamwalk repo.
#   SEAMWALK_SRC=<seamwalk checkout> scripts/gui/screenshots.sh   → assets/generated/gui/*.png
set -euo pipefail
cd "$(dirname "$0")/../.."
SRC=${SEAMWALK_SRC:?seamwalk checkout}
OUT=$PWD/assets/generated/gui; mkdir -p "$OUT"
T=$(mktemp -d); BIN="$T/seamwalk"
trap 'kill $(jobs -p) 2>/dev/null || true; wait 2>/dev/null || true; rm -rf "$T"' EXIT
(cd "$SRC" && go build -o "$BIN" ./cmd/seamwalk)
free_port() { python3 -c '
import random, socket
lo = int(open("/proc/sys/net/ipv4/ip_local_port_range").read().split()[0])
while True:
    p = random.randrange(20000, min(lo, 32768)); s = socket.socket()
    try: s.bind(("127.0.0.1", p))
    except OSError: continue
    finally: s.close()
    print(p); break'; }
NAMES=(notebook desktop laptop)
declare -A PORT
for n in "${NAMES[@]}"; do
  PORT[$n]=$(free_port); mkdir -p "$T/$n" "$T/run-$n" "$T/$n/Downloads"
  seat=false; [ "$n" = desktop ] && seat=true
  cat > "$T/$n/config.json" <<J
{"name":"$n","port":${PORT[$n]},"pair_port":$(free_port),"network":"lan","seat":$seat,"edge":"seamless",
 "clipboard_max_bytes":20971520,"clipboard":false,"announce":false,"desktop":"fake",
 "downloads":"$T/$n/Downloads","dictation":{"backend":"fake","mic":"target"}}
J
  SEAMWALK_HOME="$T/$n" XDG_RUNTIME_DIR="$T/run-$n" "$BIN" status >/dev/null 2>&1 || true
done
fp() { openssl x509 -in "$T/$1/cert.pem" -outform DER | sha256sum | cut -d' ' -f1 | sed 's/../&:/g; s/:$//'; }
peers() {
  local self=$1; shift
  python3 - "$T" "$self" "$@" <<PY
import json, sys
T, self, specs = sys.argv[1], sys.argv[2], sys.argv[3:]
ports = {$(for n in "${NAMES[@]}"; do printf '"%s":%s,' "$n" "${PORT[$n]}"; done)}
fps = {$(for n in "${NAMES[@]}"; do printf '"%s":"%s",' "$n" "$(fp "$n")"; done)}
out = [{"name": s.split(":")[0], "fingerprint": fps[s.split(":")[0]], "address": "127.0.0.1",
        "port": ports[s.split(":")[0]], "side": s.split(":")[1], "side_set": 1} for s in specs]
json.dump(out, open(f"{T}/{self}/peers.json", "w"), indent=1)
PY
}
peers desktop notebook:left laptop:right
peers notebook desktop:right
peers laptop desktop:left
for n in "${NAMES[@]}"; do
  (SEAMWALK_HOME="$T/$n" XDG_RUNTIME_DIR="$T/run-$n" exec "$BIN" daemon) > "$T/$n.log" 2>&1 &
done
S() { local n=$1; shift; SEAMWALK_HOME="$T/$n" XDG_RUNTIME_DIR="$T/run-$n" "$BIN" "$@"; }
for _ in $(seq 150); do
  k=$(S desktop status --json 2>/dev/null | python3 -c 'import json,sys; print(len(json.load(sys.stdin).get("mesh") or []))' 2>/dev/null || echo 0)
  [ "$k" = 3 ] && break; sleep 0.2
done
(SEAMWALK_HOME="$T/desktop" XDG_RUNTIME_DIR="$T/run-desktop" exec "$BIN" gui --no-window --stay) > "$T/gui.txt" 2>&1 &
for _ in $(seq 50); do grep -q 'http://' "$T/gui.txt" 2>/dev/null && break; sleep 0.1; done
URL=$(head -1 "$T/gui.txt"); BASE=${URL%%/\?*}
LOC=$(curl -s -o /dev/null -w '%{redirect_url}' "$URL"); SESS=${LOC##*#s=}
shot() { # name page
  timeout 60 /usr/bin/chromium --headless=new --disable-gpu --hide-scrollbars --force-device-scale-factor=1 \
    --window-size=1440,900 --timeout=12000 --user-data-dir="$T/chrome-$1" \
    --screenshot="$OUT/$1.png" "$BASE/#s=$SESS&$2" >/dev/null 2>&1
  echo "  $OUT/$1.png"
}
G() { curl -fsS -H "X-Seamwalk-Session: $SESS" -H 'X-Seamwalk: 1' "$@"; }
# a received file for the Files page: the sunset photo from the film, sent from notebook to desktop
cp assets/scratch/film/vacation.jpg "$T/vacation.jpg"
S notebook send "$T/vacation.jpg" --to desktop >/dev/null
shot overview /
shot files /files
# the Pair page with a code on show: start waiting through the interface's own API first
G -X POST -H 'Content-Type: application/json' -d '{}' "$BASE/api/pair/wait" >/dev/null
shot pair /pair
# the Pair page lists this machine's real addresses: replace them with documentation addresses
uv run --quiet --python 3.13 --with skia-python --with numpy python scripts/gui/clean_pair.py "$OUT/pair.png"
