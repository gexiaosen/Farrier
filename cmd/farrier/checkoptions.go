// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"path/filepath"

	"github.com/gexiaosen/farrier/internal/check"
	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/host"
	"github.com/gexiaosen/farrier/internal/settings"
	"github.com/gexiaosen/farrier/internal/source"
	"github.com/gexiaosen/farrier/internal/store"
)

// cliCheckOptions builds the same source resolution options Engine uses:
// user overrides plus the Homebrew cask catalog fallback under the active
// cache directory.
func cliCheckOptions(st *store.Store) (check.Options, error) {
	overrides, err := st.Overrides()
	if err != nil {
		return check.Options{}, err
	}
	cacheDir := config.CacheDir()
	if prefs, err := settings.Load(); err == nil && prefs.EffectiveCacheDir() != "" {
		cacheDir = prefs.EffectiveCacheDir()
	}
	return check.Options{
		OSVersion:        host.OSVersion(),
		Overrides:        overrides,
		HomebrewURL:      source.DefaultCaskCatalogURL,
		HomebrewCacheDir: filepath.Join(cacheDir, "homebrew"),
	}, nil
}
