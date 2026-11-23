#!/usr/bin/env bash
# Compila AppGuard y la app de prueba para Windows (sin CGO), tras pasar los tests.
set -euo pipefail
cd "$(dirname "$0")"
VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
go test ./...
GOOS=windows go vet ./...
mkdir -p dist
for arch in amd64 arm64; do
  GOOS=windows GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "dist/appguard-$arch.exe" ./cmd/appguard
  GOOS=windows GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "dist/fakeintrusive-$arch.exe" ./cmd/fakeintrusive
done
cp dist/appguard-amd64.exe dist/appguard.exe
cp dist/fakeintrusive-amd64.exe dist/fakeintrusive.exe
ls -lh dist
