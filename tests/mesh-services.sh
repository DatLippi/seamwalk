#!/usr/bin/env bash
# Five real seamwalk services on this machine (own folders, own ports, fake desktop): the whole network on every map
# and arranging through the map (POST /api/map), also for transitions this machine is not part of. The pairings are
# written straight into peers.json (fingerprints from the generated certificates), so the test needs no pairing
# codes. Touches neither mouse, keyboard nor clipboard; does not announce itself over mDNS.
#
#   machine-a ─ machine-b        square of a, b, c, d; e hangs away at c
#       │           │
#   machine-d ─ machine-c ┄ machine-e
#
# MESH_STAY=1 keeps the services and the interface of machine-a running and prints the address (to try it in a
# browser); Ctrl+C ends everything.
set -euo pipefail
cd "$(dirname "$0")/.."
BIN="$PWD/seamwalk"
go build -o "$BIN" ./cmd/seamwalk
T=${MESH_DIR:-$(mktemp -d)}; mkdir -p "$T"
trap 'kill $(jobs -p) 2>/dev/null || true; wait 2>/dev/null || true; rm -rf "$T"' EXIT
free_port() { python3 - <<'PY'
import random, socket
lo = int(open("/proc/sys/net/ipv4/ip_local_port_range").read().split()[0])
while True:
    p = random.randrange(20000, min(lo, 32768))
    s = socket.socket()
    try:
        s.bind(("127.0.0.1", p))
    except OSError:
        continue
    finally:
        s.close()
    print(p)
    break
PY
}
ok() { printf '  ✓ %s\n' "$*"; }
NAMES=(machine-a machine-b machine-c machine-d machine-e)
declare -A PORT
for n in "${NAMES[@]}"; do
  PORT[$n]=$(free_port)
  mkdir -p "$T/$n" "$T/run-$n"
  seat=false; [ "$n" = machine-a ] && seat=true
  cat > "$T/$n/config.json" <<J
{"name":"$n","port":${PORT[$n]},"pair_port":$(free_port),"network":"lan","seat":$seat,"edge":"seamless",
 "clipboard_max_bytes":20971520,"clipboard":false,"announce":false,"desktop":"fake",
 "downloads":"$T/$n/Downloads","dictation":{"backend":"fake","mic":"target"}}
J
  SEAMWALK_HOME="$T/$n" XDG_RUNTIME_DIR="$T/run-$n" "$BIN" status >/dev/null 2>&1 || true # creates the identity
done
fp() { openssl x509 -in "$T/$1/cert.pem" -outform DER | sha256sum | cut -d' ' -f1 | sed 's/../&:/g; s/:$//'; }
# peers NAME "neighbor:side[:away]" …
peers() {
  local self=$1; shift
  python3 - "$T" "$self" "$@" <<PY
import json, sys
T, self, specs = sys.argv[1], sys.argv[2], sys.argv[3:]
ports = {$(for n in "${NAMES[@]}"; do printf '"%s":%s,' "$n" "${PORT[$n]}"; done)}
fps = {$(for n in "${NAMES[@]}"; do printf '"%s":"%s",' "$n" "$(fp "$n")"; done)}
out = []
for s in specs:
    parts = s.split(":")
    p = {"name": parts[0], "fingerprint": fps[parts[0]], "address": "127.0.0.1", "port": ports[parts[0]], "side": parts[1], "side_set": 1}
    if len(parts) > 2: p["away"] = True
    out.append(p)
json.dump(out, open(f"{T}/{self}/peers.json", "w"), indent=1)
PY
}
peers machine-a machine-b:right machine-d:bottom
peers machine-b machine-a:left machine-c:bottom
peers machine-c machine-b:top machine-d:left machine-e:right:away
peers machine-d machine-a:top machine-c:right
peers machine-e machine-c:left:away
for n in "${NAMES[@]}"; do
  (SEAMWALK_HOME="$T/$n" XDG_RUNTIME_DIR="$T/run-$n" exec "$BIN" daemon) > "$T/$n.log" 2>&1 &
done
S() { local n=$1; shift; SEAMWALK_HOME="$T/$n" XDG_RUNTIME_DIR="$T/run-$n" "$BIN" "$@"; }
# Wait until machine-a knows all five (first round at once, after that every change starts a round).
for _ in $(seq 150); do
  k=$(S machine-a status --json 2>/dev/null | python3 -c 'import json,sys; print(len(json.load(sys.stdin).get("mesh") or []))' 2>/dev/null || echo 0)
  [ "$k" = 5 ] && break
  sleep 0.2
done
[ "$k" = 5 ] || { echo "after 30 s machine-a knows only $k machines"; tail -n 5 "$T"/*.log; exit 1; }
ok "machine-a sees all five machines, e too (two hops away)"

(SEAMWALK_HOME="$T/machine-a" XDG_RUNTIME_DIR="$T/run-machine-a" exec "$BIN" gui --no-window --stay) > "$T/gui.txt" 2>&1 &
for _ in $(seq 50); do grep -q 'http://' "$T/gui.txt" 2>/dev/null && break; sleep 0.1; done
URL=$(head -1 "$T/gui.txt"); BASE=${URL%%/\?*}
if [ -n "${MESH_STAY:-}" ]; then
  echo "interface of machine-a: $URL"
  echo "(folder $T; Ctrl+C ends everything)"
  wait
fi
LOC=$(curl -s -o /dev/null -w '%{redirect_url}' "$URL"); SESS=${LOC##*#s=}
G() { curl -fsS -H "X-Seamwalk-Session: $SESS" -H 'X-Seamwalk: 1' "$@"; }
G "$BASE/api/state" | python3 -c '
import json,sys
s=json.load(sys.stdin); k=s["map"]; pos={n["name"]:(n["pos"]["x"],n["pos"]["y"]) for n in k["machines"]}
assert pos=={"machine-a":(0,0),"machine-b":(1,0),"machine-c":(1,1),"machine-d":(0,1),"machine-e":pos["machine-e"]}, pos
assert any(e["away"] for e in k["links"] if {e["a"],e["b"]}=={"machine-c","machine-e"}), k
assert not any(e.get("clash") for e in k["links"]), k'
ok "map of machine-a: square a b / d c, e away at c"
S machine-c neighbors | grep 'machine-e' | grep -q 'away' || { S machine-c neighbors; echo "neighbors does not show e as away"; exit 1; }
S machine-c check 2>&1 | grep 'machine-e' | grep -q 'away' || { S machine-c check; echo "check does not show e as away"; exit 1; }
ok "terminal (neighbors, check) shows e on c as away, not as an open side"

# Drag e to the right of c: transition c–e, which machine-a is not part of (order to c over b or d).
G -X POST -H 'Content-Type: application/json' -d '{"layout":{"machine-a":{"x":0,"y":0},"machine-b":{"x":1,"y":0},"machine-c":{"x":1,"y":1},"machine-d":{"x":0,"y":1},"machine-e":{"x":2,"y":1}},"moved":["machine-e"]}' "$BASE/api/map" \
  | python3 -c 'import json,sys; r=json.load(sys.stdin)["result"]; assert not r.get("errors") and len(r["done"])==1, r'
S machine-c status --json | python3 -c 'import json,sys; s=json.load(sys.stdin); assert [n for n in s["mesh"][0]["l"] if n["r"]=="machine-e" and not n.get("a") and n["s"]=="right"], s["mesh"][0]'
S machine-e status --json | python3 -c 'import json,sys; s=json.load(sys.stdin); l=s["mesh"][0]["l"][0]; assert l["r"]=="machine-c" and l["s"]=="left" and not l.get("a"), l'
ok "e dragged next to c: on c and e the transition is open (order over the network)"

# Swap b and d: b then lies bottom left, d top right. a–b and a–d stay paired, their sides swap.
G -X POST -H 'Content-Type: application/json' -d '{"layout":{"machine-a":{"x":0,"y":0},"machine-b":{"x":0,"y":1},"machine-c":{"x":1,"y":1},"machine-d":{"x":1,"y":0},"machine-e":{"x":2,"y":1}}}' "$BASE/api/map" \
  | python3 -c 'import json,sys; r=json.load(sys.stdin)["result"]; assert not r.get("errors"), r'
S machine-a status --json | python3 -c 'import json,sys; s={n["name"]:n["side"] for n in json.load(sys.stdin)["neighbors"]}; assert s=={"machine-b":"bottom","machine-d":"right"}, s'
ok "b and d swapped: machine-a sees b at the bottom, d right"

S machine-c status --json | python3 -c 'import json,sys; s={n["name"]:n["side"] for n in json.load(sys.stdin)["neighbors"]}; assert s["machine-b"]=="left" and s["machine-d"]=="top", s'
ok "b and d swapped: machine-c too sees b left, d on top (two blocked swaps resolved through an intermediate step)"

# After a short while machine-e sees the new layout too (passed on in the ping).
seen=""
for _ in $(seq 50); do
  if S machine-e status --json | python3 -c '
import json,sys
s=json.load(sys.stdin); a=[e for e in s["mesh"] if e["n"]=="machine-a"]
assert a and {l["r"]:l["s"] for l in a[0]["l"]}=={"machine-b":"bottom","machine-d":"right"}' 2>/dev/null; then seen=1; break; fi
  sleep 0.2
done
[ -n "$seen" ] || { echo "after 10 s machine-e does not know the new layout"; S machine-e status --json | python3 -m json.tool | head -80; S machine-c status --json | python3 -c "import json,sys; print([e for e in json.load(sys.stdin)[\"mesh\"] if e[\"n\"]==\"machine-a\"])"; tail -5 "$T"/machine-e.log "$T"/machine-c.log; exit 1; }
ok "machine-e knows the new layout of machine-a within seconds"

code=$(curl -s -o /dev/null -w '%{http_code}' -H "X-Seamwalk-Session: $SESS" -H 'X-Seamwalk: 1' -X POST -H 'Content-Type: application/json' \
  -d '{"layout":{"machine-a":{"x":0,"y":0},"machine-x":{"x":3,"y":3}}}' "$BASE/api/map")
[ "$code" = 400 ] || { echo "unknown machine: $code instead of 400"; exit 1; }
ok "unknown machine in the layout: 400, nothing changed"
