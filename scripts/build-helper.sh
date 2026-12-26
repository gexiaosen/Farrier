#!/bin/bash
# Builds farrier-helper for arm64 and amd64 and merges them into one
# universal binary at app/resources/darwin/bin/farrier-helper.
#
# mygo build copies resources/darwin/** into Contents/Resources/ and signs
# every Mach-O it finds there with the app, so the bundled app carries a
# helper of its own (found through FindHelper's Resources/bin candidate).
#
# Usage: scripts/build-helper.sh [output-path]
set -euo pipefail

cd "$(dirname "$0")/.."
out="${1:-app/resources/darwin/bin/farrier-helper}"
mkdir -p "$(dirname "$out")"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

for arch in arm64 amd64; do
    CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" go build -trimpath \
        -ldflags "-s -w" -o "$work/farrier-helper-$arch" ./cmd/farrier-helper
done

lipo -create -output "$out" "$work/farrier-helper-arm64" "$work/farrier-helper-amd64"
chmod 755 "$out"
lipo -archs "$out"
