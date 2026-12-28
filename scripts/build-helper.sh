#!/bin/bash
# Builds farrier-helper for the platforms Farrier ships:
#   - macOS arm64 + amd64 merged into one universal binary at
#     app/resources/darwin/bin/farrier-helper
#   - Linux arm64 / amd64 binaries at
#     app/resources/linux-arm64/bin/farrier-helper and
#     app/resources/linux-amd64/bin/farrier-helper
#   - Windows arm64 / amd64 binaries at
#     app/resources/windows-arm64/bin/farrier-helper.exe and
#     app/resources/windows-amd64/bin/farrier-helper.exe
#
# mygo build copies resources/<goos>-<goarch>/** into the app's resource
# directory, so the bundled app carries a helper of its own (found through
# FindHelper).
#
# Usage: scripts/build-helper.sh [macos-output-path]
set -euo pipefail

cd "$(dirname "$0")/.."
out="${1:-app/resources/darwin/bin/farrier-helper}"
mkdir -p "$(dirname "$out")"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

for arch in arm64 amd64; do
    CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" go build -trimpath \
        -ldflags "-s -w" -o "$work/farrier-helper-$arch" ./cmd/farrier-helper
    mkdir -p "app/resources/linux-$arch/bin"
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath \
        -ldflags "-s -w" -o "app/resources/linux-$arch/bin/farrier-helper" ./cmd/farrier-helper
    chmod 755 "app/resources/linux-$arch/bin/farrier-helper"
    mkdir -p "app/resources/windows-$arch/bin"
    CGO_ENABLED=0 GOOS=windows GOARCH="$arch" go build -trimpath \
        -ldflags "-s -w" -o "app/resources/windows-$arch/bin/farrier-helper.exe" ./cmd/farrier-helper
done

lipo -create -output "$out" "$work/farrier-helper-arm64" "$work/farrier-helper-amd64"
chmod 755 "$out"
lipo -archs "$out"
file app/resources/linux-arm64/bin/farrier-helper app/resources/linux-amd64/bin/farrier-helper \
    app/resources/windows-arm64/bin/farrier-helper.exe app/resources/windows-amd64/bin/farrier-helper.exe
