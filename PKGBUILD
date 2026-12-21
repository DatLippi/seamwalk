# Arch-Paket für seamwalk. Bauen aus dem Repo heraus: makepkg -si
pkgname=seamwalk
pkgver=0.5.0 # x-release-please-version
pkgrel=1
pkgdesc="Maus, Tastatur, Zwischenablage, Dateien und Diktat über mehrere Linux-Rechner"
arch=('x86_64' 'aarch64')
url="https://github.com/datlippi/seamwalk"
license=('GPL-3.0-only')
depends=('glibc')
makedepends=('go')
optdepends=(
  'wl-clipboard: Zwischenablage unter Wayland'
  'wtype: Diktat einfügen unter Hyprland/Sway'
  'ydotool: Diktat einfügen unter KDE/GNOME'
  'xclip: Zwischenablage unter X11'
  'xdotool: Diktat einfügen unter X11'
  'pipewire: Aufnahme fürs Diktat (pw-record)'
  'avahi: Rechner im Heimnetz finden'
  'libnotify: Benachrichtigungen'
  'chromium: eigenes Fenster für die Oberfläche (seamwalk gui); Chrome, Brave oder jeder Browser geht auch'
  'whisper.cpp: Diktat transkribieren'
  'libxkbcommon: xkbcli prüft die Tastaturbelegung eines Besuchers, bevor der Compositor sie bekommt'
)
source=()

build() {
  cd "$startdir"
  export CGO_ENABLED=0 GOFLAGS="-trimpath -mod=readonly -modcacherw"
  go build -ldflags "-s -w" -o "$srcdir/seamwalk" ./cmd/seamwalk
}

check() {
  cd "$startdir"
  go test ./...
}

package() {
  install -Dm755 "$srcdir/seamwalk" "$pkgdir/usr/bin/seamwalk"
  install -Dm644 "$startdir/contrib/systemd/seamwalk.service" "$pkgdir/usr/lib/systemd/user/seamwalk.service"
  install -Dm644 "$startdir/contrib/systemd/seamwalk-tray.service" "$pkgdir/usr/lib/systemd/user/seamwalk-tray.service"
  install -Dm644 "$startdir/contrib/desktop/seamwalk.desktop" "$pkgdir/usr/share/applications/seamwalk.desktop"
  install -Dm644 "$startdir/internal/gui/web/icon.svg" "$pkgdir/usr/share/icons/hicolor/scalable/apps/seamwalk.svg"
  install -Dm644 "$startdir/contrib/waybar/config.jsonc" "$pkgdir/usr/share/seamwalk/waybar/config.jsonc"
  install -Dm644 "$startdir/contrib/waybar/style.css" "$pkgdir/usr/share/seamwalk/waybar/style.css"
  install -Dm644 "$startdir/README.md" "$pkgdir/usr/share/doc/seamwalk/README.md"
}
