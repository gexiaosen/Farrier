// SPDX-License-Identifier: GPL-3.0-or-later

// Package settings stores Farrier's user preferences in a small JSON file
// next to the database. Missing files yield defaults; a corrupt file is
// reported to the caller so it can fall back without losing the file.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/gexiaosen/farrier/internal/config"
)

// Appearance is the window's light/dark preference. "" normalizes to system.
type Appearance string

const (
	AppearanceSystem Appearance = "system"
	AppearanceLight  Appearance = "light"
	AppearanceDark   Appearance = "dark"
)

// Settings is the persisted preference set shown on the settings page.
type Settings struct {
	// AutoCheckOnLaunch runs one update check when the app opens.
	AutoCheckOnLaunch bool `json:"auto_check_on_launch"`
	// RelaunchAfterUpgrade opens the updated app again after a successful
	// install.
	RelaunchAfterUpgrade bool `json:"relaunch_after_upgrade"`
	// CacheDir overrides the default temp directory for downloads and
	// staging. Empty means config.CacheDir().
	CacheDir string `json:"cache_dir,omitempty"`
	// KeepBackups keeps the previous version backup after a successful
	// upgrade (one per app). Off by default: the backup is removed once the
	// new version is in place so Farrier does not accumulate old copies.
	KeepBackups bool `json:"keep_backups"`
	// Appearance selects the light or dark theme, or follows the OS.
	Appearance Appearance `json:"appearance,omitempty"`
	// UseSystemProxy routes source checks and downloads through the OS
	// proxy settings instead of connecting directly.
	UseSystemProxy bool `json:"use_system_proxy"`
	// DownloadConcurrency is how many apps download at the same time.
	// Zero means DefaultDownloadConcurrency.
	DownloadConcurrency int `json:"download_concurrency,omitempty"`
	// DownloadConnections is the total number of parallel download
	// connections (threads) shared by every download running at the same
	// time. Zero means DefaultDownloadConnections; one disables the
	// chunked downloader.
	DownloadConnections int `json:"download_connections,omitempty"`
}

// Bounds, defaults and choices for the download settings.
const (
	DefaultDownloadConcurrency = 3
	MaxDownloadConcurrency     = 5
	DefaultDownloadConnections = 4
	MaxDownloadConnections     = 64
)

// DownloadThreadOptions are the total thread counts offered in settings:
// the cap shared by every download running at once, not a per-task count.
var DownloadThreadOptions = []int{1, 2, 4, 8, 16, 32, 64}

// Default returns the out-of-the-box preferences.
func Default() Settings {
	return Settings{
		AutoCheckOnLaunch:    true,
		RelaunchAfterUpgrade: true,
		Appearance:           AppearanceSystem,
		UseSystemProxy:       true,
	}
}

// ConcurrentDownloads is the effective number of apps downloading at once.
func (s Settings) ConcurrentDownloads() int {
	if s.DownloadConcurrency <= 0 {
		return DefaultDownloadConcurrency
	}
	if s.DownloadConcurrency > MaxDownloadConcurrency {
		return MaxDownloadConcurrency
	}
	return s.DownloadConcurrency
}

// DownloadThreads is the effective total number of parallel download
// connections shared by all downloads running at the same time, always one
// of DownloadThreadOptions.
func (s Settings) DownloadThreads() int {
	if s.DownloadConnections <= 0 {
		return DefaultDownloadConnections
	}
	if s.DownloadConnections > MaxDownloadConnections {
		return MaxDownloadConnections
	}
	return NearestDownloadThreads(s.DownloadConnections)
}

// NearestDownloadThreads rounds n down to the closest offered thread count
// (never below 1).
func NearestDownloadThreads(n int) int {
	best := DownloadThreadOptions[0]
	for _, opt := range DownloadThreadOptions {
		if opt <= n {
			best = opt
		}
	}
	return best
}

// Path returns the settings file location under the data directory.
func Path() string {
	return filepath.Join(config.DataDir(), "settings.json")
}

// Load reads Path(); a missing file yields Default and no error.
func Load() (Settings, error) {
	return LoadFile(Path())
}

// LoadFile reads one settings file. A malformed file returns the defaults
// together with the parse error.
func LoadFile(path string) (Settings, error) {
	s := Default()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return Default(), fmt.Errorf("parse %s: %w", path, err)
	}
	return s.Normalized(), nil
}

// Normalized trims fields and drops relative cache directories, which would
// otherwise resolve against whatever working directory Farrier was started
// from.
func (s Settings) Normalized() Settings {
	switch s.Appearance {
	case AppearanceLight, AppearanceDark, AppearanceSystem:
	default:
		s.Appearance = AppearanceSystem
	}
	s.CacheDir = strings.TrimSpace(s.CacheDir)
	if s.CacheDir != "" {
		if filepath.IsAbs(s.CacheDir) {
			s.CacheDir = filepath.Clean(s.CacheDir)
		} else {
			s.CacheDir = ""
		}
	}
	if s.DownloadConcurrency < 0 || s.DownloadConcurrency > MaxDownloadConcurrency {
		s.DownloadConcurrency = 0
	}
	if s.DownloadConnections < 0 || s.DownloadConnections > MaxDownloadConnections {
		s.DownloadConnections = 0
	} else if s.DownloadConnections != 0 {
		// Snap a hand-edited or legacy value to the choices the UI offers.
		s.DownloadConnections = NearestDownloadThreads(s.DownloadConnections)
	}
	return s
}

// EffectiveCacheDir is the directory downloads and staging actually use.
func (s Settings) EffectiveCacheDir() string {
	if s.CacheDir != "" {
		return s.CacheDir
	}
	return config.CacheDir()
}

// ValidateCacheDir checks that dir is an absolute path Farrier can create
// and write to. An empty dir is valid and means the default location.
func ValidateCacheDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil
	}
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("临时文件目录必须是绝对路径：%s", dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("无法创建临时文件目录：%w", err)
	}
	probe, err := os.CreateTemp(dir, ".farrier-write-test-*")
	if err != nil {
		return fmt.Errorf("临时文件目录不可写：%w", err)
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return nil
}

// Save writes s to Path atomically.
func Save(s Settings) error {
	return SaveFile(Path(), s)
}

// SaveFile writes s to path via a temporary file and rename so a crash
// never leaves a half-written settings file.
func SaveFile(path string, s Settings) error {
	s = s.Normalized()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
