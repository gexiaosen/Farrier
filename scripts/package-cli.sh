#!/bin/bash
# Builds the command line tools (farrier + farrier-helper) for macOS and
# packs them into per-architecture and universal archives for a GitHub
# Release.
#
# Usage: scripts/package-cli.sh <version> <outdir>
# Writes:
#   <outdir>/farrier-<version>-macos-arm64.tar.gz
#   <outdir>/farrier-<version>-macos-amd64.tar.gz
#   <outdir>/farrier-<version>-macos-universal.tar.gz
set -euo pipefail

version="${1:?usage: package-cli.sh <version> <outdir>}"
outdir="${2:?usage: package-cli.sh <version> <outdir>}"
cd "$(dirname "$0")/.."
mkdir -p "$outdir"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

for arch in arm64 amd64; do
    pack="$work/pack-$arch"
    mkdir -p "$pack"
    CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" go build -trimpath \
        -ldflags "-s -w -X github.com/gexiaosen/farrier/internal/cli.version=${version}" \
        -o "$pack/farrier" ./cmd/farrier
    CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" go build -trimpath \
        -ldflags "-s -w" -o "$pack/farrier-helper" ./cmd/farrier-helper
    chmod 755 "$pack/farrier" "$pack/farrier-helper"
    archive="$outdir/farrier-${version}-macos-${arch}.tar.gz"
    tar -C "$pack" -czf "$archive" farrier farrier-helper
    echo "$archive"
done

# Universal slices are merged from the two builds above; the per-arch
# directories stay single-architecture.
pack="$work/pack-universal"
mkdir -p "$pack"
for cmd in farrier farrier-helper; do
    lipo -create -output "$pack/$cmd" "$work/pack-arm64/$cmd" "$work/pack-amd64/$cmd"
    chmod 755 "$pack/$cmd"
done
archive="$outdir/farrier-${version}-macos-universal.tar.gz"
tar -C "$pack" -czf "$archive" farrier farrier-helper
echo "$archive"
