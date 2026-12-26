// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"net/http"
	"path/filepath"

	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/settings"
	"github.com/gexiaosen/farrier/internal/source"
)

// Settings returns a copy of the active preferences. An engine built as a
// struct literal without prefs reports the defaults.
func (e *Engine) Settings() settings.Settings {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.prefs == nil {
		return settings.Default()
	}
	return *e.prefs
}

// SaveSettings validates and persists prefs, then switches the engine's
// cache root and GitHub ETag cache to the new effective directory.
func (e *Engine) SaveSettings(prefs settings.Settings) error {
	if err := settings.ValidateCacheDir(prefs.CacheDir); err != nil {
		return err
	}
	prefs = prefs.Normalized()
	if err := settings.Save(prefs); err != nil {
		return err
	}
	cacheDir := prefs.EffectiveCacheDir()
	e.mu.Lock()
	e.prefs = &prefs
	e.CacheDir = cacheDir
	e.GitHub.CacheDir = filepath.Join(cacheDir, "github")
	e.mu.Unlock()
	return nil
}

// sourceSnapshot reads the GitHub options and HTTP client under the lock so
// a concurrent SaveSettings cannot race with Check or Upgrade.
func (e *Engine) sourceSnapshot() (source.GitHubOptions, *http.Client) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.GitHub, e.Client
}

// cacheRoot is the directory downloads and staging use right now.
func (e *Engine) cacheRoot() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.CacheDir != "" {
		return e.CacheDir
	}
	if e.prefs != nil {
		if dir := e.prefs.EffectiveCacheDir(); dir != "" {
			return dir
		}
	}
	return config.CacheDir()
}
