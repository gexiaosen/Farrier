// SPDX-License-Identifier: GPL-3.0-or-later

// Package config resolves the directories Farrier writes to.
package config

import (
	"os"
	"path/filepath"
	"runtime"
)

// HomeEnv overrides every directory: data, cache and logs go under $FARRIER_HOME.
// It is meant for tests and for a portable install.
const HomeEnv = "FARRIER_HOME"

// DataDir holds the SQLite database and staged installs.
func DataDir() string { return dir("data") }

// CacheDir holds downloaded archives and unpacked updates.
func CacheDir() string { return dir("cache") }

// LogDir holds farrier and farrier-helper logs.
func LogDir() string { return dir("logs") }

// DBPath is the SQLite database file.
func DBPath() string { return filepath.Join(DataDir(), "farrier.db") }

func dir(kind string) string {
	if h := os.Getenv(HomeEnv); h != "" {
		return filepath.Join(h, kind)
	}
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "darwin":
		switch kind {
		case "data":
			return filepath.Join(home, "Library", "Application Support", "Farrier")
		case "cache":
			return filepath.Join(home, "Library", "Caches", "Farrier")
		default:
			return filepath.Join(home, "Library", "Logs", "Farrier")
		}
	case "windows":
		local := os.Getenv("LOCALAPPDATA")
		if kind == "data" {
			return filepath.Join(os.Getenv("APPDATA"), "Farrier")
		}
		if local == "" {
			local = home
		}
		if kind == "cache" {
			return filepath.Join(local, "Farrier", "cache")
		}
		return filepath.Join(local, "Farrier", "logs")
	default: // linux and other unixes
		switch kind {
		case "data":
			if d := os.Getenv("XDG_DATA_HOME"); d != "" {
				return filepath.Join(d, "farrier")
			}
			return filepath.Join(home, ".local", "share", "farrier")
		case "cache":
			if d := os.Getenv("XDG_CACHE_HOME"); d != "" {
				return filepath.Join(d, "farrier")
			}
			return filepath.Join(home, ".cache", "farrier")
		default:
			if d := os.Getenv("XDG_STATE_HOME"); d != "" {
				return filepath.Join(d, "farrier")
			}
			return filepath.Join(home, ".local", "state", "farrier")
		}
	}
}
