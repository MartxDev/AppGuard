#!/usr/bin/env bash
# Compila AppGuard y la app de prueba para Windows (sin CGO), tras pasar los tests.
set -euo pipefail
cd "$(dirname "$0")"
VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"

# Recursos del .exe (icono, VERSIONINFO, manifiesto): la versión numérica sale
# de la etiqueta (v1.2.3 → 1.2.3); si no hay, se conservan los que ya existen.
NUMVER="$(echo "$VERSION" | sed -nE 's/^v?([0-9]+\.[0-9]+\.[0-9]+).*/\1/p')"
if [ -n "$NUMVER" ]; then
  go run ./tools/genassets -version "$NUMVER"
fi

go test ./...
GOOS=windows go vet ./...
mkdir -p dist
# Actualizaciones: repositorio de GitHub Releases y clave pública ed25519
# (opcional; si se indica, solo se instalan versiones firmadas con su par).
LDX="-X main.version=$VERSION"
[ -n "${UPDATE_REPO:-}" ] && LDX="$LDX -X appguard/internal/update.Repo=$UPDATE_REPO"
[ -n "${UPDATE_PUBLIC_KEY:-}" ] && LDX="$LDX -X appguard/internal/update.PublicKey=$UPDATE_PUBLIC_KEY"
for arch in amd64 arm64; do
  # -H windowsgui: la interfaz, la bandeja y el bloqueo IFEO no abren consola;
  # los comandos de texto se enganchan a la consola desde la que se lanzan.
  GOOS=windows GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H windowsgui $LDX" -o "dist/appguard-$arch.exe" ./cmd/appguard
  GOOS=windows GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "dist/fakeintrusive-$arch.exe" ./cmd/fakeintrusive
done
cp dist/appguard-amd64.exe dist/appguard.exe
cp dist/fakeintrusive-amd64.exe dist/fakeintrusive.exe
ls -lh dist
