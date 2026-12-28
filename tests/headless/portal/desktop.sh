#!/bin/bash
# Runs in the container: starts one desktop with its real portals on a bus of its own and leaves its environment in
# /run/NAME.env. Usage: desktop.sh kde|gnome NAME
set -eu
kind=$1 name=$2
export XDG_RUNTIME_DIR=/run/$name HOME=/root/$name XDG_SESSION_TYPE=wayland LANG=C.UTF-8 NO_AT_BRIDGE=1 GTK_A11Y=none
export DBUS_SESSION_BUS_ADDRESS=unix:path=$XDG_RUNTIME_DIR/bus
mkdir -p "$HOME" "$XDG_RUNTIME_DIR/services" && chmod 700 "$XDG_RUNTIME_DIR"
log=/run/log; mkdir -p "$log"

# Only the services a desktop needs here start by themselves; the portals are started below, in order.
for s in ca.desrt.dconf org.freedesktop.impl.portal.PermissionStore org.gnome.ScreenSaver; do
  ln -sf "/usr/share/dbus-1/services/$s.service" "$XDG_RUNTIME_DIR/services/"
done
cat > "$XDG_RUNTIME_DIR/bus.conf" <<XML
<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN" "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig><type>session</type><listen>$DBUS_SESSION_BUS_ADDRESS</listen>
<servicedir>$XDG_RUNTIME_DIR/services</servicedir>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy>
</busconfig>
XML
case $kind in
  kde)   export XDG_CURRENT_DESKTOP=KDE XDG_SESSION_DESKTOP=KDE ;;
  gnome) export XDG_CURRENT_DESKTOP=GNOME XDG_SESSION_DESKTOP=gnome GSETTINGS_BACKEND=keyfile ;;
esac
export WAYLAND_DISPLAY=wayland-$name
ln -sf /bin/true /usr/local/bin/seamwalk # the portal knows an app only if the program in its .desktop file exists
dbus-daemon --config-file="$XDG_RUNTIME_DIR/bus.conf" --fork
up() { for _ in $(seq 100); do busctl --address="$DBUS_SESSION_BUS_ADDRESS" status "$1" >/dev/null 2>&1 && return; sleep 0.1; done
  echo "FAIL $name: $1 did not start"; tail -n 20 "$log/$name".*; exit 1; }
case $kind in
  kde)
    # KWin locks for real; only the window with the password field is replaced by one that unlocks on SIGTERM.
    printf '#!/bin/sh\necho $$ > "$XDG_RUNTIME_DIR/greeter.pid"\ntrap "exit 0" TERM\nsleep 1000 & wait\n' > /usr/lib/kscreenlocker_greet
    kwin_wayland --virtual --width 1280 --height 720 --output-count 2 --socket "$WAYLAND_DISPLAY" >"$log/$name.kwin" 2>&1 &
    up org.kde.KWin
    QT_QPA_PLATFORM=wayland /usr/lib/xdg-desktop-portal-kde >"$log/$name.backend" 2>&1 & ;;
  gnome)
    gnome-shell --headless --unsafe-mode --virtual-monitor 1280x720 --virtual-monitor 1280x720 \
      --wayland-display "$WAYLAND_DISPLAY" >"$log/$name.shell" 2>&1 &
    up org.gnome.Mutter.ServiceChannel; up org.gnome.Shell.Introspect
    /usr/lib/xdg-desktop-portal-gnome >"$log/$name.backend" 2>&1 & ;;
esac
up "org.freedesktop.impl.portal.desktop.$kind"
/usr/lib/xdg-desktop-portal >"$log/$name.portal" 2>&1 &
up org.freedesktop.portal.Desktop
env | grep -E '^(XDG_|HOME|DBUS_|WAYLAND_|QT_|GSETTINGS_)' > "/run/$name.env"
echo "$name: $kind is up"
