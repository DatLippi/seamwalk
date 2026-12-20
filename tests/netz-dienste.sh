#!/usr/bin/env bash
# Fünf echte seamwalk-Dienste auf diesem Rechner (eigene Ordner, eigene Ports, Fake-Desktop): das ganze Netz auf jeder
# Karte und Umstellen über die Karte (POST /api/karte), auch für Übergänge, an denen der eigene Rechner nicht beteiligt
# ist. Die Kopplungen stehen direkt in peers.json (Fingerabdrücke aus den erzeugten Zertifikaten), damit der Test ohne
# Koppel-Codes auskommt. Fasst weder Maus, Tastatur noch Zwischenablage an; meldet sich nicht per mDNS.
#
#   rechner-a ─ rechner-b        Quadrat aus a, b, c, d; e hängt abseits an c
#       │           │
#   rechner-d ─ rechner-c ┄ rechner-e
#
# NETZ_BLEIBEN=1 lässt Dienste und Oberfläche von rechner-a laufen und gibt die Adresse aus (zum Ausprobieren im
# Browser); Strg+C beendet alles.
set -euo pipefail
cd "$(dirname "$0")/.."
BIN="$PWD/seamwalk"
go build -o "$BIN" ./cmd/seamwalk
T=${NETZ_DIR:-$(mktemp -d)}; mkdir -p "$T"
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
NAMES=(rechner-a rechner-b rechner-c rechner-d rechner-e)
declare -A PORT
for n in "${NAMES[@]}"; do
  PORT[$n]=$(free_port)
  mkdir -p "$T/$n" "$T/run-$n"
  seat=false; [ "$n" = rechner-a ] && seat=true
  cat > "$T/$n/config.json" <<J
{"name":"$n","port":${PORT[$n]},"kopplungs_port":$(free_port),"netz":"lan","platz":$seat,"kante":"nahtlos",
 "zwischenablage_max_bytes":20971520,"zwischenablage":false,"im_netz_melden":false,"desktop":"fake",
 "downloads":"$T/$n/Downloads","diktat":{"backend":"fake","mikro":"ziel"}}
J
  SEAMWALK_HOME="$T/$n" XDG_RUNTIME_DIR="$T/run-$n" "$BIN" status >/dev/null 2>&1 || true # legt die Identität an
done
fp() { openssl x509 -in "$T/$1/cert.pem" -outform DER | sha256sum | cut -d' ' -f1 | sed 's/../&:/g; s/:$//'; }
# peers NAME "nachbar:seite[:abseits]" …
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
    p = {"name": parts[0], "fingerabdruck": fps[parts[0]], "adresse": "127.0.0.1", "port": ports[parts[0]], "seite": parts[1], "seite_gesetzt": 1}
    if len(parts) > 2: p["abseits"] = True
    out.append(p)
json.dump(out, open(f"{T}/{self}/peers.json", "w"), indent=1)
PY
}
peers rechner-a rechner-b:rechts rechner-d:unten
peers rechner-b rechner-a:links rechner-c:unten
peers rechner-c rechner-b:oben rechner-d:links rechner-e:rechts:abseits
peers rechner-d rechner-a:oben rechner-c:rechts
peers rechner-e rechner-c:links:abseits
for n in "${NAMES[@]}"; do
  (SEAMWALK_HOME="$T/$n" XDG_RUNTIME_DIR="$T/run-$n" exec "$BIN" dienst) > "$T/$n.log" 2>&1 &
done
S() { local n=$1; shift; SEAMWALK_HOME="$T/$n" XDG_RUNTIME_DIR="$T/run-$n" "$BIN" "$@"; }
# Warten, bis rechner-a alle fünf kennt (erste Runde sofort, danach stößt jede Änderung eine Runde an).
for _ in $(seq 150); do
  k=$(S rechner-a status --json 2>/dev/null | python3 -c 'import json,sys; print(len(json.load(sys.stdin).get("netz") or []))' 2>/dev/null || echo 0)
  [ "$k" = 5 ] && break
  sleep 0.2
done
[ "$k" = 5 ] || { echo "rechner-a kennt nach 30 s nur $k Rechner"; tail -n 5 "$T"/*.log; exit 1; }
ok "rechner-a sieht alle fünf Rechner, auch e (zwei Stationen entfernt)"

(SEAMWALK_HOME="$T/rechner-a" XDG_RUNTIME_DIR="$T/run-rechner-a" exec "$BIN" gui --kein-fenster --bleiben) > "$T/gui.txt" 2>&1 &
for _ in $(seq 50); do grep -q 'http://' "$T/gui.txt" 2>/dev/null && break; sleep 0.1; done
URL=$(head -1 "$T/gui.txt"); BASE=${URL%%/\?*}
if [ -n "${NETZ_BLEIBEN:-}" ]; then
  echo "Oberfläche von rechner-a: $URL"
  echo "(Ordner $T; Strg+C beendet alles)"
  wait
fi
LOC=$(curl -s -o /dev/null -w '%{redirect_url}' "$URL"); SITZ=${LOC##*#s=}
G() { curl -fsS -H "X-Seamwalk-Sitzung: $SITZ" -H 'X-Seamwalk: 1' "$@"; }
G "$BASE/api/zustand" | python3 -c '
import json,sys
s=json.load(sys.stdin); k=s["karte"]; pos={n["name"]:(n["lage"]["x"],n["lage"]["y"]) for n in k["rechner"]}
assert pos=={"rechner-a":(0,0),"rechner-b":(1,0),"rechner-c":(1,1),"rechner-d":(0,1),"rechner-e":pos["rechner-e"]}, pos
assert any(e["abseits"] for e in k["uebergaenge"] if {e["a"],e["b"]}=={"rechner-c","rechner-e"}), k
assert not any(e.get("widerspruch") for e in k["uebergaenge"]), k'
ok "Karte von rechner-a: Quadrat a b / d c, e abseits an c"
S rechner-c nachbarn | grep 'rechner-e' | grep -q 'abseits' || { S rechner-c nachbarn; echo "nachbarn zeigt e nicht als abseits"; exit 1; }
S rechner-c pruefen 2>&1 | grep 'rechner-e' | grep -q 'abseits' || { S rechner-c pruefen; echo "pruefen zeigt e nicht als abseits"; exit 1; }
ok "Terminal (nachbarn, pruefen) zeigt e auf c als abseits, nicht als offene Seite"

# e rechts neben c ziehen: Übergang c–e, an dem rechner-a nicht beteiligt ist (Auftrag über b oder d an c).
G -X POST -H 'Content-Type: application/json' -d '{"lage":{"rechner-a":{"x":0,"y":0},"rechner-b":{"x":1,"y":0},"rechner-c":{"x":1,"y":1},"rechner-d":{"x":0,"y":1},"rechner-e":{"x":2,"y":1}},"bewegt":["rechner-e"]}' "$BASE/api/karte" \
  | python3 -c 'import json,sys; r=json.load(sys.stdin)["ergebnis"]; assert not r.get("fehler") and len(r["erledigt"])==1, r'
S rechner-c status --json | python3 -c 'import json,sys; s=json.load(sys.stdin); assert [n for n in s["netz"][0]["l"] if n["r"]=="rechner-e" and not n.get("a") and n["s"]=="rechts"], s["netz"][0]'
S rechner-e status --json | python3 -c 'import json,sys; s=json.load(sys.stdin); l=s["netz"][0]["l"][0]; assert l["r"]=="rechner-c" and l["s"]=="links" and not l.get("a"), l'
ok "e neben c gezogen: auf c und e ist der Übergang offen (Auftrag über das Netz)"

# b und d tauschen: b liegt dann unten links, d oben rechts. a–b und a–d bleiben gekoppelt, ihre Seiten tauschen.
G -X POST -H 'Content-Type: application/json' -d '{"lage":{"rechner-a":{"x":0,"y":0},"rechner-b":{"x":0,"y":1},"rechner-c":{"x":1,"y":1},"rechner-d":{"x":1,"y":0},"rechner-e":{"x":2,"y":1}}}' "$BASE/api/karte" \
  | python3 -c 'import json,sys; r=json.load(sys.stdin)["ergebnis"]; assert not r.get("fehler"), r'
S rechner-a status --json | python3 -c 'import json,sys; s={n["name"]:n["seite"] for n in json.load(sys.stdin)["nachbarn"]}; assert s=={"rechner-b":"unten","rechner-d":"rechts"}, s'
ok "b und d getauscht: rechner-a sieht b unten, d rechts"

S rechner-c status --json | python3 -c 'import json,sys; s={n["name"]:n["seite"] for n in json.load(sys.stdin)["nachbarn"]}; assert s["rechner-b"]=="links" and s["rechner-d"]=="oben", s'
ok "b und d getauscht: auch rechner-c sieht b links, d oben (zwei blockierte Tausche über einen Zwischenschritt gelöst)"

# Nach kurzer Zeit sieht auch rechner-e die neue Lage (Weitergabe im Ping).
seen=""
for _ in $(seq 50); do
  if S rechner-e status --json | python3 -c '
import json,sys
s=json.load(sys.stdin); a=[e for e in s["netz"] if e["n"]=="rechner-a"]
assert a and {l["r"]:l["s"] for l in a[0]["l"]}=={"rechner-b":"unten","rechner-d":"rechts"}' 2>/dev/null; then seen=1; break; fi
  sleep 0.2
done
[ -n "$seen" ] || { echo "rechner-e kennt die neue Lage nach 10 s nicht"; S rechner-e status --json | python3 -m json.tool | head -80; S rechner-c status --json | python3 -c "import json,sys; print([e for e in json.load(sys.stdin)[\"netz\"] if e[\"n\"]==\"rechner-a\"])"; tail -5 "$T"/rechner-e.log "$T"/rechner-c.log; exit 1; }
ok "rechner-e kennt die neue Lage von rechner-a binnen Sekunden"

code=$(curl -s -o /dev/null -w '%{http_code}' -H "X-Seamwalk-Sitzung: $SITZ" -H 'X-Seamwalk: 1' -X POST -H 'Content-Type: application/json' \
  -d '{"lage":{"rechner-a":{"x":0,"y":0},"rechner-x":{"x":3,"y":3}}}' "$BASE/api/karte")
[ "$code" = 400 ] || { echo "unbekannter Rechner: $code statt 400"; exit 1; }
ok "unbekannter Rechner in der Lage: 400, nichts geändert"
