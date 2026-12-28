#!/bin/bash
# Builds farrier-helper for the platforms Farrier ships:
#   - darwin:  arm64 + amd64 merged into one universal binary at
#              app/resources/darwin/bin/farrier-helper
#   - linux:   app/resources/linux-<arch>/bin/farrier-helper
#   - windows: app/resources/windows-<arch>/bin/farrier-helper.exe
#
# mygo build copies resources/<goos>-<goarch>/** into the app's resource
# directory, so the bundled app carries a helper of its own (found through
# FindHelper).
#
# Usage: scripts/build-helper.sh [darwin] [linux] [windows]
# With no arguments builds every platform (darwin needs macOS for lipo).
set -euo pipefail

cd "$(dirname "$0")/.."
targets=("$@")
if [ ${#targets[@]} -eq 0 ]; then
    targets=(darwin linux windows)
fi

build_one() { # <goos> <goarch> <output>
    CGO_ENABLED=0 GOOS="$1" GOARCH="$2" go build -trimpath \
        -ldflags "-s -w" -o "$3" ./cmd/farrier-helper
}

for target in "${targets[@]}"; do
    case "$target" in
    darwin)
        work="$(mktemp -d)"
        trap 'rm -rf "$work"' EXIT
        for arch in arm64 amd64; do
            build_one darwin "$arch" "$work/farrier-helper-$arch"
        done
        out="app/resources/darwin/bin/farrier-helper"
        mkdir -p "$(dirname "$out")"
        lipo -create -output "$out" "$work/farrier-helper-arm64" "$work/farrier-helper-amd64"
        chmod 755 "$out"
        echo "darwin helper: $(lipo -archs "$out")"
        ;;
    linux)
        for arch in arm64 amd64; do
            out="app/resources/linux-$arch/bin/farrier-helper"
            mkdir -p "$(dirname "$out")"
            build_one linux "$arch" "$out"
            chmod 755 "$out"
            echo "built $out"
        done
        ;;
    windows)
        for arch in arm64 amd64; do
            out="app/resources/windows-$arch/bin/farrier-helper.exe"
            mkdir -p "$(dirname "$out")"
            build_one windows "$arch" "$out"
            echo "built $out"
        done
        ;;
    *)
        echo "usage: $0 [darwin] [linux] [windows]" >&2
        exit 2
        ;;
    esac
done
