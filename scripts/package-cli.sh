#!/bin/bash
# Builds the command line tools (farrier + farrier-helper) as universal
# macOS binaries and packs them into one archive for a GitHub Release.
#
# Usage: scripts/package-cli.sh <version> <outdir>
# Writes: <outdir>/farrier-<version>-macos-universal.tar.gz
set -euo pipefail

version="${1:?usage: package-cli.sh <version> <outdir>}"
outdir="${2:?usage: package-cli.sh <version> <outdir>}"
cd "$(dirname "$0")/.."
mkdir -p "$outdir"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/pack"

for arch in arm64 amd64; do
    CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" go build -trimpath \
        -ldflags "-s -w -X github.com/gexiaosen/farrier/internal/cli.version=${version}" \
        -o "$work/farrier-$arch" ./cmd/farrier
    CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" go build -trimpath \
        -ldflags "-s -w" -o "$work/farrier-helper-$arch" ./cmd/farrier-helper
done

for cmd in farrier farrier-helper; do
    lipo -create -output "$work/pack/$cmd" "$work/$cmd-arm64" "$work/$cmd-amd64"
    chmod 755 "$work/pack/$cmd"
done

archive="$outdir/farrier-${version}-macos-universal.tar.gz"
tar -C "$work/pack" -czf "$archive" farrier farrier-helper
echo "$archive"
