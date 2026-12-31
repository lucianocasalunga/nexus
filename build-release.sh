#!/usr/bin/env bash
# Gera os binários de distribuição do Nexus Relay para Linux e Windows.
# macOS (darwin) precisa ser compilado em runner macOS — ver .github/workflows/build-relay.yml.
# Pré-requisitos: Go com CGO, aarch64-linux-gnu-gcc, x86_64-w64-mingw32-gcc.
# Exemplo no Ubuntu: sudo apt install gcc-aarch64-linux-gnu gcc-mingw-w64-x86-64
#
# Uso: ./build-release.sh [versão]
# Saída: ./dist/

set -euo pipefail

GO="${GO:-$(which go)}"
VERSION="${1:-$(git describe --always --dirty 2>/dev/null || echo dev)}"
OUTDIR=dist
LDFLAGS="-s -w -X main.version=${VERSION}"

echo "=== Nexus Relay ${VERSION} — build cross-platform ==="
mkdir -p "$OUTDIR"

echo "  → linux/amd64   (CGO nativo)"
CGO_ENABLED=1 GOOS=linux GOARCH=amd64 \
  "$GO" build -mod=vendor -trimpath -ldflags="$LDFLAGS" \
  -o "${OUTDIR}/nexus-linux-x64" .

echo "  → linux/arm64   (cross: aarch64-linux-gnu-gcc)"
CGO_ENABLED=1 GOOS=linux GOARCH=arm64 CC=aarch64-linux-gnu-gcc \
  "$GO" build -mod=vendor -trimpath -ldflags="$LDFLAGS" \
  -o "${OUTDIR}/nexus-linux-arm64" .

echo "  → windows/amd64 (cross: x86_64-w64-mingw32-gcc)"
CGO_ENABLED=1 GOOS=windows GOARCH=amd64 CC=x86_64-w64-mingw32-gcc \
  "$GO" build -mod=vendor -trimpath -ldflags="$LDFLAGS" \
  -o "${OUTDIR}/nexus-win-x64.exe" .

echo ""
echo "=== Gerando .deb ==="
bash pkg/deb/build-deb.sh "${OUTDIR}/nexus-linux-x64" "$VERSION" "$OUTDIR"

echo ""
echo "=== SHA256SUMS ==="
cd "$OUTDIR"
sha256sum nexus-linux-x64 nexus-linux-arm64 nexus-win-x64.exe nexus-linux-x64.deb \
  | tee SHA256SUMS.txt
cd ..

echo ""
echo "=== Tamanhos ==="
ls -lh "$OUTDIR"

echo ""
echo "✅  Build concluído em ./${OUTDIR}/"
