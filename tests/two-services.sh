#!/usr/bin/env bash
# Two real seamwalk services on this machine (own folders, own ports, fake desktop, fake dictation): pairing on the
# command line, then status, send, edge, dictation, arrange, neighbors, the interface (gui), unpair.
# Touches neither mouse, keyboard, mic nor clipboard; does not announce itself over mDNS.
set -euo pipefail
[ -n "${DEBUG_TWO:-}" ] && set -x
cd "$(dirname "$0")/.."
BIN="$PWD/seamwalk"
go build -o "$BIN" ./cmd/seamwalk
T=${TWO_DIR:-$(mktemp -d)}; mkdir -p "$T"
trap 'rc=$?; kill $(jobs -p) 2>/dev/null || true; [ $rc -ne 0 ] && [ -n "${DEBUG_TWO:-}" ] && tail -n 20 "$T"/*.txt; rm -rf "$T"' EXIT
# Free ports below the range for outgoing connections (ip_local_port_range): a port from it can be taken as the source
# port of a pairing or ping call until the service starts (bind: address already in use).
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
mk() { # name port pairport seat server
  mkdir -p "$T/$1"
  cat > "$T/$1/config.json" <<J
{"name":"$1","port":$2,"pair_port":$3,"network":"lan","seat":$4,"edge":"seamless",
 "clipboard_max_bytes":20971520,"clipboard":true,"announce":false,"desktop":"fake",
 "downloads":"$T/$1/Downloads/seamwalk","dictation":{"server":"$5","backend":"fake","mic":"target"}}
J
}
PA=$(free_port); KA=$(free_port); PB=$(free_port); KB=$(free_port)
mk machine-a "$PA" "$KA" true ""
mk machine-b "$PB" "$KB" false machine-a
A() { SEAMWALK_HOME="$T/machine-a" XDG_RUNTIME_DIR="$T/run-a" "$BIN" "$@"; }
B() { SEAMWALK_HOME="$T/machine-b" XDG_RUNTIME_DIR="$T/run-b" "$BIN" "$@"; }
mkdir -p "$T/run-a" "$T/run-b"
ok() { printf '  ✓ %s\n' "$*"; }

# Pairing: A waits, B joins. The script reads the code from the output of A.
(SEAMWALK_HOME="$T/machine-a" XDG_RUNTIME_DIR="$T/run-a" exec "$BIN" pair) > "$T/a-pair.txt" 2>&1 &
for _ in $(seq 50); do grep -q "valid until" "$T/a-pair.txt" 2>/dev/null && break; sleep 0.1; done
CODE=$(python3 - "$T/a-pair.txt" <<'P'
import sys,re
rows=[l.rstrip("\n") for l in open(sys.argv[1]) if "█" in l][:5]
font={"█████|█   █|█   █|█   █|█████":"0","  █  | ██  |  █  |  █  | ███ ":"1","█████|    █|█████|█    |█████":"2",
"█████|    █| ████|    █|█████":"3","█   █|█   █|█████|    █|    █":"4","█████|█    |█████|    █|█████":"5",
"█████|█    |█████|█   █|█████":"6","█████|    █|   █ |  █  |  █  ":"7","█████|█   █|█████|█   █|█████":"8",
"█████|█   █|█████|    █|█████":"9"}
rows=[r[4:] for r in rows]  # BigCode always indents by 4 characters; a leading 1 has space of its own
code="";i=0
while len(code)<6:
    key="|".join(r[i:i+5].ljust(5) for r in rows); code+=font[key]; i+=7
    if len(code)==3: i+=3
print(code)
P
)
[ ${#CODE} -eq 6 ] || { echo "code not read"; cat "$T/a-pair.txt"; exit 1; }
echo "$CODE" | B pair "127.0.0.1:$KA" --side right > "$T/b-pair.txt" 2>&1  # the code over standard input, never on the command line
wait %1 || true
grep -q "paired with machine-b" "$T/a-pair.txt" && grep -q "paired with machine-a" "$T/b-pair.txt"
ok "pair on the command line (code $CODE read from the big digits)"

# A wrong code is refused (new session).
(SEAMWALK_HOME="$T/machine-a" XDG_RUNTIME_DIR="$T/run-a" exec "$BIN" pair) > "$T/a2.txt" 2>&1 &  # exec: kill hits seamwalk itself
PAIRING=$!
for _ in $(seq 50); do grep -q "valid until" "$T/a2.txt" 2>/dev/null && break; sleep 0.1; done
if echo 000000 | B pair "127.0.0.1:$KA" --side right > "$T/b2.txt" 2>&1; then echo "wrong code accepted"; exit 1; fi
grep -q "wrong code" "$T/b2.txt"
kill $PAIRING 2>/dev/null || true; wait $PAIRING 2>/dev/null || true
ok "wrong code refused: $(grep -o 'wrong code[^–]*' "$T/b2.txt" | head -1 | sed 's/ *$//')"

# Newly installed machine-b (new certificate, old name): both refuse, neither stores, the code stays valid.
mkdir -p "$T/new-b" "$T/run-nb"; sed "s#$T/machine-b/#$T/new-b/#" "$T/machine-b/config.json" > "$T/new-b/config.json"
NB() { SEAMWALK_HOME="$T/new-b" XDG_RUNTIME_DIR="$T/run-nb" "$BIN" "$@"; }
(SEAMWALK_HOME="$T/machine-a" XDG_RUNTIME_DIR="$T/run-a" exec "$BIN" pair) > "$T/a3.txt" 2>&1 &
PAIRING=$!
for _ in $(seq 50); do grep -q "valid until" "$T/a3.txt" 2>/dev/null && break; sleep 0.1; done
CODE3=$(grep -oE '^ +[0-9]{3} [0-9]{3}$' "$T/a3.txt" | tr -d ' ' | head -1)
if echo "$CODE3" | NB pair "127.0.0.1:$KA" --side right > "$T/nb.txt" 2>&1; then echo "reinstall without --replace accepted"; cat "$T/nb.txt"; exit 1; fi
grep -q "stored on neither machine" "$T/nb.txt"
for _ in $(seq 30); do grep -q "the code stays valid" "$T/a3.txt" && break; sleep 0.1; done
grep -q "the code stays valid" "$T/a3.txt"
kill $PAIRING 2>/dev/null || true; wait $PAIRING 2>/dev/null || true
[ "$(python3 -c 'import json,sys;print(len(json.load(open(sys.argv[1]))))' "$T/new-b/peers.json" 2>/dev/null || echo 0)" = 0 ]
ok "reinstall under the old name: both refuse, nothing stored, hint at --replace"

(SEAMWALK_HOME="$T/machine-a" XDG_RUNTIME_DIR="$T/run-a" exec "$BIN" daemon) > "$T/a-daemon.log" 2>&1 &  # exec: $! is the service itself
(SEAMWALK_HOME="$T/machine-b" XDG_RUNTIME_DIR="$T/run-b" exec "$BIN" daemon) > "$T/b-daemon.log" 2>&1 &
# Wait until both services answer on the control socket (at most 15 s); otherwise stop loudly, with the log.
ready=""
for _ in $(seq 150); do
  if A status --json 2>/dev/null | grep -q '"machine"' && B status --json 2>/dev/null | grep -q '"machine"'; then ready=1; break; fi
  sleep 0.1
done
[ -n "$ready" ] || { echo "services do not answer after 15 s:"; tail -n 20 "$T/a-daemon.log" "$T/b-daemon.log"; exit 1; }

A neighbors | grep -q "machine-b"; ok "neighbors: $(A neighbors | tr -s ' ' | head -1)"
A status --json | python3 -c 'import json,sys; s=json.load(sys.stdin); assert s["machine"]=="machine-a" and s["neighbors"][0]["side"]=="left", s'
ok "status --json: machine-b stands left of machine-a"
B status --waybar | python3 -c 'import json,sys; w=json.load(sys.stdin); assert w["class"]=="there" and w["text"]=="machine-a", w'
ok "status --waybar: B knows that the mouse is on the seat machine A"

echo "Hello from A" > "$T/hello.txt"
A send "$T/hello.txt" --to machine-b >/dev/null
cmp "$T/hello.txt" "$T/machine-b/Downloads/seamwalk/hello.txt"
A send "$T/hello.txt" --to machine-b >/dev/null
[ -f "$T/machine-b/Downloads/seamwalk/hello (2).txt" ]
ok "send: file arrived, second copy as 'hello (2).txt'"

B edge hold >/dev/null; B status --json | grep -q '"edge":"hold"'
B edge press; B status --json | grep -q '"edge_open":true'
B edge release; B status --json | grep -q '"edge_open":false'
B edge seamless >/dev/null
ok "edge: hold, press, release, seamless"

B dictation toggle | grep -q "recording"
B dictation toggle | grep -q 'pasted: "hello"'
ok "dictation: recorded on B, transcribed on A, pasted on B"

A arrange machine-b top >/dev/null
B status --json | grep -q '"side":"bottom"'
ok "arrange: machine-b on top at A → machine-a at the bottom at B"

A lock | grep -q "locked too: machine-b"
ok "lock: machine-b locks too"

# Interface: the web server of A talks to the service (key, state, arrange, upload, check).
(SEAMWALK_HOME="$T/machine-a" XDG_RUNTIME_DIR="$T/run-a" exec "$BIN" gui --no-window --stay) > "$T/a-gui.txt" 2>&1 &
GUI=$!
for _ in $(seq 50); do grep -q 'http://' "$T/a-gui.txt" 2>/dev/null && break; sleep 0.1; done
URL=$(head -1 "$T/a-gui.txt"); BASE=${URL%%/\?*}
[ -n "$BASE" ] && [ "$BASE" != "$URL" ]
[ "$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/state")" = 403 ]
LOC=$(curl -s -o /dev/null -w '%{redirect_url}' "$URL")
SESS=${LOC##*#s=}
[ -n "$SESS" ] && [ "$SESS" != "$LOC" ]
[ "$(curl -s -o /dev/null -w '%{http_code}' "$URL")" = 403 ]   # a ticket counts only once
G() { curl -fsS -H "X-Seamwalk-Session: $SESS" -H 'X-Seamwalk: 1' "$@"; }
G "$BASE/api/state" | python3 -c 'import json,sys; s=json.load(sys.stdin); assert s["service"] and s["machine"]=="machine-a" and s["neighbors"][0]["name"]=="machine-b", s'
ok "gui: 403 without a session, a ticket counts once, with a session the state of machine-a with neighbor machine-b"
[ "$(curl -s -o /dev/null -w '%{http_code}' -H "X-Seamwalk-Session: $SESS" -X POST "$BASE/api/lock")" = 403 ]
G -X POST -H 'Content-Type: application/json' -d '{"name":"machine-b","side":"left"}' "$BASE/api/arrange" >/dev/null
B status --json | grep -q '"side":"right"'
ok "gui: changes only with the header X-Seamwalk; arranging through the interface → machine-b left, on B machine-a stands right"
BEFORE=$(ls "$T/machine-b/Downloads/seamwalk" | wc -l)
G -F to=machine-b -F "file=@$T/hello.txt;filename=from the gui.txt" "$BASE/api/send" | grep -q '"to":"machine-b"'
cmp "$T/hello.txt" "$T/machine-b/Downloads/seamwalk/from the gui.txt"
[ "$(ls "$T/machine-b/Downloads/seamwalk" | wc -l)" -eq $((BEFORE + 1)) ]
ok "gui: file uploaded and sent to machine-b, name kept"
G "$BASE/api/check" | python3 -c 'import json,sys; l=json.load(sys.stdin); assert any(x["kind"]=="ok" and "service running" in x["text"] for x in l), l'
ok "gui: the check returns the same lines as seamwalk check"
# Every page once in headless Chrome (only if one is installed; like headless.sh with sway): no "null", "undefined" or
# "NaN" in the visible text, no page error (app.js writes it to the root element).
CHROME=$(command -v google-chrome-stable chromium chromium-browser google-chrome 2>/dev/null | head -1 || true)
if [ -n "$CHROME" ]; then
  for page in / /pair /files /settings /check; do
    timeout 40 "$CHROME" --headless=new --disable-gpu --no-first-run --user-data-dir="$T/chrome${page//\//-}" --timeout=5000 \
      --dump-dom "$BASE/#s=$SESS&$page" > "$T/page.html" 2>/dev/null || true
    python3 - "$T/page.html" "$page" <<'P'
import html.parser, re, sys
src = open(sys.argv[1], encoding="utf-8").read()
m = re.search(r'data-page-error="([^"]*)"', src)
assert not m, f"{sys.argv[2]}: page error {m.group(1)}"
class T(html.parser.HTMLParser):
    skip = 0; text = []
    def handle_starttag(self, tag, a): self.skip += tag in ("script", "style")
    def handle_endtag(self, tag): self.skip -= tag in ("script", "style")
    def handle_data(self, d):
        if not self.skip: self.text.append(d)
t = T(); t.feed(src); text = " ".join(t.text)
assert re.search(r'id="page"[^>]*>\s*<', src), f"{sys.argv[2]}: page not drawn"
bad = re.findall(r"\b(null|undefined|NaN)\b", text)
assert not bad, f"{sys.argv[2]}: {bad} in the text"
P
  done
  ok "gui: all five pages in headless Chrome without \"null\", \"undefined\", \"NaN\" and without a page error"
else
  echo "  · gui: no Chrome/Chromium – page test skipped"
fi
URL2=$(A gui --no-window)
[ "${URL2%%/\?*}" = "$BASE" ] && [ "$URL2" != "$URL" ]
ok "gui: a second call finds the running server and gets its own ticket"
kill "$GUI" 2>/dev/null || true; wait "$GUI" 2>/dev/null || true
[ ! -e "$T/machine-a/run/gui.json" ]
ok "gui: on exit the server cleans up its file"

A unpair machine-b >/dev/null
if B send "$T/hello.txt" --to machine-a > "$T/b-after.txt" 2>&1; then echo "unpaired machine gets through"; exit 1; fi
ok "unpair: B no longer gets through at A"
echo "  all steps passed"
