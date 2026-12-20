#!/usr/bin/env bash
# Selbsttest: Format, vet, Tests (mit Race-Detector), Tests der Workflow-Skripte (scripts/test_*.py), Build,
# Vorführung, zwei echte Dienste, kopfloser Wayland-Lauf (nur mit sway und xkbcli), Paketbeschreibung.
# Fasst weder Maus, Tastatur, Mikrofon oder Zwischenablage an.
set -euo pipefail
cd "$(dirname "$0")"
step() { printf '\n== %s\n' "$*"; }
step "gofmt";        test -z "$(gofmt -l cmd internal)" || { gofmt -l cmd internal; exit 1; }
step "go vet";       go vet ./...
step "go test -race"; go test -race -count=1 ./...
step "Skripte";      PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s scripts -p 'test_*.py'
step "Build";        go build -o seamwalk ./cmd/seamwalk
step "Vorführung";   NO_COLOR=1 ./seamwalk vorfuehren
step "Zwei Dienste"; ./tests/zwei-dienste.sh
step "Netzkarte mit fünf Diensten"; ./tests/netz-dienste.sh
if command -v sway >/dev/null && command -v xkbcli >/dev/null; then
  step "Kopflos (zwei unsichtbare Sways)"; ./tests/kopflos.sh
else
  step "Kopflos übersprungen: sway oder xkbcli (libxkbcommon) fehlt – das Wayland-Backend bleibt hier ungeprüft"
fi
if command -v makepkg >/dev/null; then
  step "PKGBUILD";   makepkg --printsrcinfo >/dev/null && echo ok
fi
printf '\nalles grün\n'