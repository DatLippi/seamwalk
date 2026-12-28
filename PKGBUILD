# Arch package for seamwalk. Build from inside the repo: makepkg -si
pkgname=seamwalk
pkgver=0.6.0 # x-release-please-version
pkgrel=1
pkgdesc="Mouse, keyboard, clipboard, files and dictation across several Linux machines"
arch=('x86_64' 'aarch64')
url="https://github.com/datlippi/seamwalk"
license=('GPL-3.0-only')
depends=('glibc')
makedepends=('go')
optdepends=(
  'wl-clipboard: clipboard on Wayland'
  'wtype: paste dictation on Hyprland/Sway'
  'ydotool: paste dictation on KDE/GNOME'
  'xclip: clipboard on X11'
  'xdotool: paste dictation on X11'
  'pipewire: recording for dictation (pw-record)'
  'avahi: find machines on the home network'
  'libnotify: notifications'
  'chromium: own window for the interface (seamwalk gui); Chrome, Brave or any browser works too'
  'whisper.cpp: transcribe dictation'
  'libxkbcommon: xkbcli checks the keyboard layout of a visitor before the compositor gets it'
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
