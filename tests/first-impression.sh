#!/usr/bin/env bash
# Writes the output of the most important commands on a fresh machine into a file (before/after comparison and the
# picture for the README). Runs in a throwaway folder; does not touch ~/.config.
set -uo pipefail
cd "$(dirname "$0")/.."
go build -o seamwalk ./cmd/seamwalk
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
export SEAMWALK_HOME="$T/home" XDG_RUNTIME_DIR="$T/run" NO_COLOR=1
mkdir -p "$SEAMWALK_HOME" "$XDG_RUNTIME_DIR"
printf '{"name":"machine-a","port":4243,"pair_port":%s,"network":"lan","edge":"seamless","clipboard":true,"clipboard_max_bytes":20971520,"announce":false,"desktop":"fake","dictation":{"backend":"fake","mic":"target"}}' \
  "$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')" > "$SEAMWALK_HOME/config.json"
run() { printf '\n$ seamwalk %s\n' "$*"; ./seamwalk "$@" 2>&1 | sed -E 's/[0-9]{1,3}(\.[0-9]{1,3}){3}/192.0.2.10/g'; }
{
run
run pai
( ./seamwalk pair > "$T/k.txt" 2>&1 & p=$!; sleep 1; kill -INT $p; wait $p ) 2>/dev/null
printf '\n$ seamwalk pair\n'; sed -E 's/[0-9]{1,3}(\.[0-9]{1,3}){3}/192.0.2.10/g; s/[0-9]{2}:[0-9]{2}:[0-9]{2}/10:42:00/' "$T/k.txt"
run neighbors
run arrange
run status
run send
run send README.md
run dictation toggle
run edge shut
run check
} > "${1:-/dev/stdout}"
