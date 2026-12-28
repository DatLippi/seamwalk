#!/bin/bash
# Runs in the container: one desktop as A (sender), one as B (receiver), then the scenarios one after another.
# Usage: run.sh KIND_A KIND_B SCENARIO…   Each scenario ends with a line "result SCENARIO 0|1".
set -u
here=$(dirname "$0") a=$1 b=$2; shift 2
rm -rf /run/systemd/seats # otherwise gnome-shell insists on logind
mkdir -p /run/dbus && dbus-uuidgen --ensure
cat > /run/system.conf <<'XML'
<busconfig><type>system</type><listen>unix:path=/run/dbus/system_bus_socket</listen>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>
XML
dbus-daemon --config-file=/run/system.conf --fork # empty, but both desktops want one
"$here/desktop.sh" "$a" a & pa=$!
"$here/desktop.sh" "$b" b & pb=$!
wait $pa || exit 1
wait $pb || exit 1
/bin/helpers/portal seed a && /bin/helpers/portal seed b || exit 1
for s in "$@"; do
  timeout 60 /bin/helpers/portal "$s" a b
  code=$?
  [ $code = 124 ] && echo "FAIL $s took longer than 60 s"
  echo "result $s $((code != 0))"
done
for d in a b; do
  for f in /run/log/$d.*; do echo "log ${f#/run/log/}"; tail -n 30 "$f"; done
done
