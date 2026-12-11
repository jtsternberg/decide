#!/usr/bin/env bash
# Cross-compiles static release binaries into dist/, with a SHA256SUMS file.
# Usage: scripts/build.sh [version]   (default: git describe, else "dev")
set -euo pipefail

cd "$(dirname "$0")/.."
version="${1:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
targets=(darwin/arm64 linux/amd64)

rm -rf dist
mkdir -p dist
for target in "${targets[@]}"; do
	os="${target%/*}"
	arch="${target#*/}"
	out="dist/decide-${os}-${arch}"
	CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
		go build -trimpath -ldflags "-s -w -X main.version=${version}" -o "$out" ./cmd/decide
	echo "built $out ($version)"
done

cd dist
if command -v sha256sum >/dev/null; then
	sha256sum decide-* > SHA256SUMS
else
	shasum -a 256 decide-* > SHA256SUMS
fi
cat SHA256SUMS
