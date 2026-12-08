#!/usr/bin/env bash
# Schreibt die Ausgaben der wichtigsten Befehle eines frischen Rechners in eine Datei (Vorher/Nachher-Vergleich
# und Bild für die README). Läuft in einem Wegwerf-Ordner; fasst ~/.config nicht an.
set -uo pipefail
cd "$(dirname "$0")/.."
go build -o seamwalk ./cmd/seamwalk
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
export SEAMWALK_HOME="$T/home" XDG_RUNTIME_DIR="$T/run" NO_COLOR=1
mkdir -p "$SEAMWALK_HOME" "$XDG_RUNTIME_DIR"
printf '{"name":"rechner-a","port":4243,"kopplungs_port":%s,"netz":"lan","kante":"nahtlos","zwischenablage":true,"zwischenablage_max_bytes":20971520,"im_netz_melden":false,"desktop":"fake","diktat":{"backend":"fake","mikro":"ziel"}}' \
  "$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')" > "$SEAMWALK_HOME/config.json"
run() { printf '\n$ seamwalk %s\n' "$*"; ./seamwalk "$@" 2>&1 | sed -E 's/[0-9]{1,3}(\.[0-9]{1,3}){3}/192.0.2.10/g'; }
{
run
run koppel
( ./seamwalk koppeln > "$T/k.txt" 2>&1 & p=$!; sleep 1; kill -INT $p; wait $p ) 2>/dev/null
printf '\n$ seamwalk koppeln\n'; sed -E 's/[0-9]{1,3}(\.[0-9]{1,3}){3}/192.0.2.10/g; s/[0-9]{2}:[0-9]{2}:[0-9]{2}/10:42:00/' "$T/k.txt"
run koppeln 192.0.2.1:1 --code 12345
run nachbarn
run anordnen
run status
run senden
run senden README.md
run diktat umschalten
run kante zu
run pruefen
} > "${1:-/dev/stdout}"
