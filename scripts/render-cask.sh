#!/bin/bash
# Prints a Homebrew cask for the given disk image with its sha256 filled in.
# The cask lives in a tap repository (e.g. gexiaosen/homebrew-tap, Casks/farrier.rb).
#
# Usage: scripts/render-cask.sh <version> <dmg-path>
set -euo pipefail

version="${1:?usage: render-cask.sh <version> <dmg-path>}"
dmg="${2:?usage: render-cask.sh <version> <dmg-path>}"
[ -f "$dmg" ] || { echo "no such dmg: $dmg" >&2; exit 1; }
sha="$(shasum -a 256 "$dmg" | awk '{print $1}')"

cat <<RUBY
# SPDX-License-Identifier: GPL-3.0-or-later
cask "farrier" do
  version "${version}"
  sha256 "${sha}"

  url "https://github.com/gexiaosen/Farrier/releases/download/v#{version}/farrier-#{version}.dmg"
  name "Farrier"
  desc "Keeps every app on your Mac up to date from its own update feed (Sparkle, GitHub Releases)"
  homepage "https://github.com/gexiaosen/Farrier"

  app "Farrier.app"

  caveats <<~EOS
    未公证（免费 Apple Development 证书签名）：首次打开请在「应用程序」里右键 Farrier → 打开。
    Farrier 需要「App 管理」权限才能替换其他 App：系统设置 → 隐私与安全性 → App 管理。
  EOS
end
RUBY
