#!/usr/bin/env bash
# Zwei echte seamwalk-Dienste auf diesem Rechner (eigene Ordner, eigene Ports, Fake-Desktop, Fake-Diktat):
# koppeln über die Befehlszeile, dann Status, Senden, Kante, Diktat, Anordnen, Nachbarn, die Oberfläche (gui), Entkoppeln.
# Fasst weder Maus, Tastatur, Mikrofon oder Zwischenablage an; meldet sich nicht per mDNS.
set -euo pipefail
[ -n "${DEBUG_ZWEI:-}" ] && set -x
cd "$(dirname "$0")/.."
BIN="$PWD/seamwalk"
go build -o "$BIN" ./cmd/seamwalk
T=${ZWEI_DIR:-$(mktemp -d)}; mkdir -p "$T"
trap 'rc=$?; kill $(jobs -p) 2>/dev/null || true; [ $rc -ne 0 ] && [ -n "${DEBUG_ZWEI:-}" ] && tail -n 20 "$T"/*.txt; rm -rf "$T"' EXIT
# Freie Ports unterhalb des Bereichs für ausgehende Verbindungen (ip_local_port_range): Ein Port daraus kann bis zum
# Start des Dienstes als Quellport eines Koppel- oder Ping-Aufrufs belegt sein (bind: address already in use).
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
{"name":"$1","port":$2,"kopplungs_port":$3,"netz":"lan","platz":$4,"kante":"nahtlos",
 "zwischenablage_max_bytes":20971520,"zwischenablage":true,"im_netz_melden":false,"desktop":"fake",
 "downloads":"$T/$1/Downloads/seamwalk","diktat":{"server":"$5","backend":"fake","mikro":"ziel"}}
J
}
PA=$(free_port); KA=$(free_port); PB=$(free_port); KB=$(free_port)
mk rechner-a "$PA" "$KA" true ""
mk rechner-b "$PB" "$KB" false rechner-a
A() { SEAMWALK_HOME="$T/rechner-a" XDG_RUNTIME_DIR="$T/run-a" "$BIN" "$@"; }
B() { SEAMWALK_HOME="$T/rechner-b" XDG_RUNTIME_DIR="$T/run-b" "$BIN" "$@"; }
mkdir -p "$T/run-a" "$T/run-b"
ok() { printf '  ✓ %s\n' "$*"; }

# Koppeln: A wartet, B tritt bei. Den Code liest das Skript aus der Ausgabe von A.
(SEAMWALK_HOME="$T/rechner-a" XDG_RUNTIME_DIR="$T/run-a" exec "$BIN" koppeln) > "$T/a-koppeln.txt" 2>&1 &
for _ in $(seq 50); do grep -q "gültig bis" "$T/a-koppeln.txt" 2>/dev/null && break; sleep 0.1; done
CODE=$(python3 - "$T/a-koppeln.txt" <<'P'
import sys,re
rows=[l.rstrip("\n") for l in open(sys.argv[1]) if "█" in l][:5]
font={"█████|█   █|█   █|█   █|█████":"0","  █  | ██  |  █  |  █  | ███ ":"1","█████|    █|█████|█    |█████":"2",
"█████|    █| ████|    █|█████":"3","█   █|█   █|█████|    █|    █":"4","█████|█    |█████|    █|█████":"5",
"█████|█    |█████|█   █|█████":"6","█████|    █|   █ |  █  |  █  ":"7","█████|█   █|█████|█   █|█████":"8",
"█████|█   █|█████|    █|█████":"9"}
rows=[r[4:] for r in rows]  # BigCode rückt immer um 4 Zeichen ein; eine führende 1 hat selbst Leerraum
code="";i=0
while len(code)<6:
    key="|".join(r[i:i+5].ljust(5) for r in rows); code+=font[key]; i+=7
    if len(code)==3: i+=3
print(code)
P
)
[ ${#CODE} -eq 6 ] || { echo "Code nicht gelesen"; cat "$T/a-koppeln.txt"; exit 1; }
echo "$CODE" | B koppeln "127.0.0.1:$KA" --seite rechts > "$T/b-koppeln.txt" 2>&1  # Code über die Standardeingabe, nie in der Befehlszeile
wait %1 || true
grep -q "gekoppelt mit rechner-b" "$T/a-koppeln.txt" && grep -q "gekoppelt mit rechner-a" "$T/b-koppeln.txt"
ok "koppeln über die Befehlszeile (Code $CODE aus den großen Ziffern gelesen)"

# Falscher Code wird abgewiesen (neue Sitzung).
(SEAMWALK_HOME="$T/rechner-a" XDG_RUNTIME_DIR="$T/run-a" exec "$BIN" koppeln) > "$T/a2.txt" 2>&1 &  # exec: kill trifft seamwalk selbst
KOPPELN=$!
for _ in $(seq 50); do grep -q "gültig bis" "$T/a2.txt" 2>/dev/null && break; sleep 0.1; done
if echo 000000 | B koppeln "127.0.0.1:$KA" --seite rechts > "$T/b2.txt" 2>&1; then echo "falscher Code angenommen"; exit 1; fi
grep -q "falscher Code" "$T/b2.txt"
kill $KOPPELN 2>/dev/null || true; wait $KOPPELN 2>/dev/null || true
ok "falscher Code abgewiesen: $(grep -o 'falscher Code[^–]*' "$T/b2.txt" | head -1 | sed 's/ *$//')"

# Neu installierter rechner-b (neues Zertifikat, alter Name): beide lehnen ab, keiner speichert, der Code gilt weiter.
mkdir -p "$T/neu-b" "$T/run-nb"; sed "s#$T/rechner-b/#$T/neu-b/#" "$T/rechner-b/config.json" > "$T/neu-b/config.json"
NB() { SEAMWALK_HOME="$T/neu-b" XDG_RUNTIME_DIR="$T/run-nb" "$BIN" "$@"; }
(SEAMWALK_HOME="$T/rechner-a" XDG_RUNTIME_DIR="$T/run-a" exec "$BIN" koppeln) > "$T/a3.txt" 2>&1 &
KOPPELN=$!
for _ in $(seq 50); do grep -q "gültig bis" "$T/a3.txt" 2>/dev/null && break; sleep 0.1; done
CODE3=$(grep -oE '^ +[0-9]{3} [0-9]{3}$' "$T/a3.txt" | tr -d ' ' | head -1)
if echo "$CODE3" | NB koppeln "127.0.0.1:$KA" --seite rechts > "$T/nb.txt" 2>&1; then echo "Neuinstallation ohne --ersetzen angenommen"; cat "$T/nb.txt"; exit 1; fi
grep -q "auf keinem der beiden Rechner gespeichert" "$T/nb.txt"
for _ in $(seq 30); do grep -q "der Code gilt weiter" "$T/a3.txt" && break; sleep 0.1; done
grep -q "der Code gilt weiter" "$T/a3.txt"
kill $KOPPELN 2>/dev/null || true; wait $KOPPELN 2>/dev/null || true
[ "$(python3 -c 'import json,sys;print(len(json.load(open(sys.argv[1]))))' "$T/neu-b/peers.json" 2>/dev/null || echo 0)" = 0 ]
ok "Neuinstallation unter altem Namen: beide lehnen ab, nichts gespeichert, Hinweis auf --ersetzen"

(SEAMWALK_HOME="$T/rechner-a" XDG_RUNTIME_DIR="$T/run-a" exec "$BIN" dienst) > "$T/a-dienst.log" 2>&1 &  # exec: $! ist der Dienst selbst
(SEAMWALK_HOME="$T/rechner-b" XDG_RUNTIME_DIR="$T/run-b" exec "$BIN" dienst) > "$T/b-dienst.log" 2>&1 &
# Warten, bis beide Dienste auf dem Steuer-Socket antworten (höchstens 15 s); sonst laut abbrechen, mit dem Protokoll.
bereit=""
for _ in $(seq 150); do
  if A status --json 2>/dev/null | grep -q '"rechner"' && B status --json 2>/dev/null | grep -q '"rechner"'; then bereit=1; break; fi
  sleep 0.1
done
[ -n "$bereit" ] || { echo "Dienste antworten nach 15 s nicht:"; tail -n 20 "$T/a-dienst.log" "$T/b-dienst.log"; exit 1; }

A nachbarn | grep -q "rechner-b"; ok "nachbarn: $(A nachbarn | tr -s ' ' | head -1)"
A status --json | python3 -c 'import json,sys; s=json.load(sys.stdin); assert s["rechner"]=="rechner-a" and s["nachbarn"][0]["seite"]=="links", s'
ok "status --json: rechner-b steht links von rechner-a"
B status --waybar | python3 -c 'import json,sys; w=json.load(sys.stdin); assert w["class"]=="dort" and w["text"]=="rechner-a", w'
ok "status --waybar: B weiß, dass die Maus auf dem Sitz-Rechner A liegt"

echo "Hallo von A" > "$T/gruss.txt"
A senden "$T/gruss.txt" --an rechner-b >/dev/null
cmp "$T/gruss.txt" "$T/rechner-b/Downloads/seamwalk/gruss.txt"
A senden "$T/gruss.txt" --an rechner-b >/dev/null
[ -f "$T/rechner-b/Downloads/seamwalk/gruss (2).txt" ]
ok "senden: Datei angekommen, zweite Kopie als 'gruss (2).txt'"

B kante halten >/dev/null; B status --json | grep -q '"kante":"halten"'
B kante druecken; B status --json | grep -q '"kante_offen":true'
B kante loslassen; B status --json | grep -q '"kante_offen":false'
B kante nahtlos >/dev/null
ok "kante: halten, drücken, loslassen, nahtlos"

B diktat umschalten | grep -q "Aufnahme läuft"
B diktat umschalten | grep -q 'eingefügt: "hello"'
ok "diktat: auf B aufgenommen, auf A transkribiert, auf B eingefügt"

A anordnen rechner-b oben >/dev/null
B status --json | grep -q '"seite":"unten"'
ok "anordnen: rechner-b oben bei A → rechner-a unten bei B"

A sperren | grep -q "mitgesperrt: rechner-b"
ok "sperren: rechner-b sperrt mit"

# Oberfläche: der Webserver von A spricht mit dem Dienst (Schlüssel, Zustand, Anordnen, Hochladen, Prüfung).
(SEAMWALK_HOME="$T/rechner-a" XDG_RUNTIME_DIR="$T/run-a" exec "$BIN" gui --kein-fenster --bleiben) > "$T/a-gui.txt" 2>&1 &
GUI=$!
for _ in $(seq 50); do grep -q 'http://' "$T/a-gui.txt" 2>/dev/null && break; sleep 0.1; done
URL=$(head -1 "$T/a-gui.txt"); BASE=${URL%%/\?*}
[ -n "$BASE" ] && [ "$BASE" != "$URL" ]
[ "$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/zustand")" = 403 ]
LOC=$(curl -s -o /dev/null -w '%{redirect_url}' "$URL")
SITZ=${LOC##*#s=}
[ -n "$SITZ" ] && [ "$SITZ" != "$LOC" ]
[ "$(curl -s -o /dev/null -w '%{http_code}' "$URL")" = 403 ]   # Ticket gilt nur einmal
G() { curl -fsS -H "X-Seamwalk-Sitzung: $SITZ" -H 'X-Seamwalk: 1' "$@"; }
G "$BASE/api/zustand" | python3 -c 'import json,sys; s=json.load(sys.stdin); assert s["dienst"] and s["rechner"]=="rechner-a" and s["nachbarn"][0]["name"]=="rechner-b", s'
ok "gui: ohne Sitzung 403, Ticket gilt einmal, mit Sitzung Zustand von rechner-a mit Nachbar rechner-b"
[ "$(curl -s -o /dev/null -w '%{http_code}' -H "X-Seamwalk-Sitzung: $SITZ" -X POST "$BASE/api/sperren")" = 403 ]
G -X POST -H 'Content-Type: application/json' -d '{"name":"rechner-b","seite":"links"}' "$BASE/api/anordnen" >/dev/null
B status --json | grep -q '"seite":"rechts"'
ok "gui: Änderung nur mit Kopf X-Seamwalk; Anordnen über die Oberfläche → rechner-b links, auf B steht rechner-a rechts"
BEFORE=$(ls "$T/rechner-b/Downloads/seamwalk" | wc -l)
G -F an=rechner-b -F "datei=@$T/gruss.txt;filename=aus der gui.txt" "$BASE/api/senden" | grep -q '"an":"rechner-b"'
cmp "$T/gruss.txt" "$T/rechner-b/Downloads/seamwalk/aus der gui.txt"
[ "$(ls "$T/rechner-b/Downloads/seamwalk" | wc -l)" -eq $((BEFORE + 1)) ]
ok "gui: Datei hochgeladen und an rechner-b gesendet, Name erhalten"
G "$BASE/api/pruefen" | python3 -c 'import json,sys; l=json.load(sys.stdin); assert any(x["art"]=="ok" and "Dienst läuft" in x["text"] for x in l), l'
ok "gui: Prüfung liefert dieselben Zeilen wie seamwalk pruefen"
# Jede Seite einmal im kopflosen Chrome (nur, wenn einer da ist; wie headless.sh bei sway): kein „null“, „undefined“ oder
# „NaN“ im sichtbaren Text, kein Fehler der Seite (app.js schreibt ihn an das Wurzelelement).
CHROME=$(command -v google-chrome-stable chromium chromium-browser google-chrome 2>/dev/null | head -1 || true)
if [ -n "$CHROME" ]; then
  for seite in / /koppeln /dateien /einstellungen /pruefung; do
    timeout 40 "$CHROME" --headless=new --disable-gpu --no-first-run --user-data-dir="$T/chrome${seite//\//-}" --timeout=5000 \
      --dump-dom "$BASE/#s=$SITZ&$seite" > "$T/seite.html" 2>/dev/null || true
    python3 - "$T/seite.html" "$seite" <<'P'
import html.parser, re, sys
src = open(sys.argv[1], encoding="utf-8").read()
m = re.search(r'data-seitenfehler="([^"]*)"', src)
assert not m, f"{sys.argv[2]}: Seitenfehler {m.group(1)}"
class T(html.parser.HTMLParser):
    skip = 0; text = []
    def handle_starttag(self, tag, a): self.skip += tag in ("script", "style")
    def handle_endtag(self, tag): self.skip -= tag in ("script", "style")
    def handle_data(self, d):
        if not self.skip: self.text.append(d)
t = T(); t.feed(src); text = " ".join(t.text)
assert re.search(r'id="page"[^>]*>\s*<', src), f"{sys.argv[2]}: Seite nicht gezeichnet"
bad = re.findall(r"\b(null|undefined|NaN)\b", text)
assert not bad, f"{sys.argv[2]}: {bad} im Text"
P
  done
  ok "gui: alle fünf Seiten im kopflosen Chrome ohne „null“, „undefined“, „NaN“ und ohne Seitenfehler"
else
  echo "  · gui: kein Chrome/Chromium – Seitentest übersprungen"
fi
URL2=$(A gui --kein-fenster)
[ "${URL2%%/\?*}" = "$BASE" ] && [ "$URL2" != "$URL" ]
ok "gui: ein zweiter Aufruf findet den laufenden Server und bekommt ein eigenes Ticket"
kill "$GUI" 2>/dev/null || true; wait "$GUI" 2>/dev/null || true
[ ! -e "$T/rechner-a/run/gui.json" ]
ok "gui: beim Beenden räumt der Server seine Datei auf"

A entkoppeln rechner-b >/dev/null
if B senden "$T/gruss.txt" --an rechner-a > "$T/b-nach.txt" 2>&1; then echo "entkoppelter Rechner kommt durch"; exit 1; fi
ok "entkoppeln: B kommt bei A nicht mehr durch"
echo "  alle Schritte gelungen"
