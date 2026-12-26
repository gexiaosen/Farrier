// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gexiaosen/farrier/internal/settings"
)

func TestLiteralEngineReportsDefaultSettings(t *testing.T) {
	e := &Engine{}
	if got := e.Settings(); got != settings.Default() {
		t.Fatalf("Settings() = %+v, want defaults", got)
	}
}

func TestSaveSettingsPersistsAndMovesCache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FARRIER_HOME", home)
	e := &Engine{CacheDir: filepath.Join(home, "cache")}
	e.GitHub.CacheDir = filepath.Join(home, "cache", "github")

	custom := filepath.Join(home, "custom-cache")
	want := settings.Settings{AutoCheckOnLaunch: false, RelaunchAfterUpgrade: true, CacheDir: custom, KeepBackups: true, Appearance: settings.AppearanceDark, UseSystemProxy: true}
	if err := e.SaveSettings(want); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if got := e.Settings(); got != want {
		t.Fatalf("Settings() = %+v, want %+v", got, want)
	}
	if e.CacheDir != custom {
		t.Errorf("CacheDir = %q, want %q", e.CacheDir, custom)
	}
	if wantGH := filepath.Join(custom, "github"); e.GitHub.CacheDir != wantGH {
		t.Errorf("GitHub.CacheDir = %q, want %q", e.GitHub.CacheDir, wantGH)
	}
	loaded, err := settings.Load()
	if err != nil {
		t.Fatalf("settings.Load: %v", err)
	}
	if loaded != want {
		t.Errorf("persisted settings = %+v, want %+v", loaded, want)
	}

	// Resetting the cache directory returns to the default under FARRIER_HOME.
	want.CacheDir = ""
	if err := e.SaveSettings(want); err != nil {
		t.Fatalf("SaveSettings reset: %v", err)
	}
	if e.CacheDir != filepath.Join(home, "cache") {
		t.Errorf("reset CacheDir = %q", e.CacheDir)
	}
}

func TestSaveSettingsRejectsUnusableCacheDir(t *testing.T) {
	t.Setenv("FARRIER_HOME", t.TempDir())
	e := &Engine{}
	if err := e.SaveSettings(settings.Settings{AutoCheckOnLaunch: true, CacheDir: "relative/dir"}); err == nil {
		t.Fatal("relative cache dir should be rejected")
	}
	if got := e.Settings(); got != settings.Default() {
		t.Fatalf("failed save must not change settings, got %+v", got)
	}
}

func TestCacheUsageAndClean(t *testing.T) {
	root := t.TempDir()
	e := &Engine{CacheDir: root}
	for _, f := range []struct {
		path string
		size int
	}{
		{filepath.Join(root, "downloads", "a", "v1", "pkg.zip"), 120},
		{filepath.Join(root, "staging", "a", "v1", "App", "bin"), 30},
	} {
		if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f.path, []byte(strings.Repeat("x", f.size)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	keep := filepath.Join(root, "github", "etag.json")
	if err := os.MkdirAll(filepath.Dir(keep), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keep, []byte("etag"), 0o644); err != nil {
		t.Fatal(err)
	}

	usage, err := e.CacheUsage()
	if err != nil {
		t.Fatalf("CacheUsage: %v", err)
	}
	if usage != 150 {
		t.Fatalf("CacheUsage = %d, want 150", usage)
	}
	freed, err := e.CleanCache()
	if err != nil {
		t.Fatalf("CleanCache: %v", err)
	}
	if freed != 150 {
		t.Fatalf("CleanCache freed %d, want 150", freed)
	}
	if usage, _ := e.CacheUsage(); usage != 0 {
		t.Fatalf("usage after clean = %d, want 0", usage)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("github cache must be kept: %v", err)
	}
}

func TestDoctorAtUsesGivenCacheDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FARRIER_HOME", home)
	custom := filepath.Join(home, "custom-cache")
	checks := DoctorAt(custom)
	found := false
	for _, c := range checks {
		if c.Name == "cache dir" {
			found = true
			if c.Detail != custom {
				t.Errorf("cache dir check detail = %q, want %q", c.Detail, custom)
			}
		}
	}
	if !found {
		t.Fatal("doctor report has no cache dir check")
	}
}

func TestBackupUsageAndClean(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FARRIER_HOME", home)
	root := filepath.Join(home, "data", "backups")
	for _, f := range []struct {
		rel  string
		size int
	}{
		{filepath.Join("com.a", "1.0", "A.app", "bin"), 100},
		{filepath.Join("com.b", "2.0", "B.app", "bin"), 40},
	} {
		path := filepath.Join(root, f.rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(strings.Repeat("x", f.size)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e := &Engine{}
	count, bytes := e.BackupUsage()
	if count != 2 || bytes != 140 {
		t.Fatalf("BackupUsage = (%d, %d), want (2, 140)", count, bytes)
	}

	// removeBackup only accepts backups/<bundle>/<version>/<app>.
	if err := removeBackup(filepath.Join(root, "..", "escape", "1.0", "X.app")); err == nil {
		t.Error("path outside backups root should be rejected")
	}
	if err := removeBackup(filepath.Join(root, "com.a", "1.0", "A.app")); err != nil {
		t.Fatalf("removeBackup: %v", err)
	}
	if count, bytes = e.BackupUsage(); count != 1 || bytes != 40 {
		t.Fatalf("after removeBackup: (%d, %d), want (1, 40)", count, bytes)
	}

	freed, err := e.CleanBackups()
	if err != nil {
		t.Fatalf("CleanBackups: %v", err)
	}
	if freed != 40 {
		t.Fatalf("CleanBackups freed %d, want 40", freed)
	}
	if count, bytes = e.BackupUsage(); count != 0 || bytes != 0 {
		t.Fatalf("after clean: (%d, %d), want (0, 0)", count, bytes)
	}
}

func TestSourceSnapshotBuildsClientsFromProxyPreference(t *testing.T) {
	t.Setenv("FARRIER_HOME", t.TempDir())
	e := &Engine{}

	prefs := settings.Default()
	prefs.UseSystemProxy = false
	if err := e.SaveSettings(prefs); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	_, src, dl := e.sourceSnapshot()
	if src.Timeout != 15*time.Second || dl.Timeout != 0 {
		t.Errorf("timeouts: source=%v download=%v", src.Timeout, dl.Timeout)
	}
	for name, c := range map[string]*http.Client{"source": src, "download": dl} {
		tr, ok := c.Transport.(*http.Transport)
		if !ok || tr.Proxy != nil {
			t.Errorf("%s client should connect directly when proxy is off: %#v", name, c.Transport)
		}
	}

	prefs.UseSystemProxy = true
	if err := e.SaveSettings(prefs); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	_, src, dl = e.sourceSnapshot()
	for name, c := range map[string]*http.Client{"source": src, "download": dl} {
		tr, ok := c.Transport.(*http.Transport)
		if !ok || tr.Proxy == nil {
			t.Errorf("%s client should consult the system proxy when on", name)
		}
	}

	injected := &http.Client{}
	e.Client = injected
	_, src, dl = e.sourceSnapshot()
	if src != injected || dl != injected {
		t.Error("an injected Client must be used as-is")
	}
}
