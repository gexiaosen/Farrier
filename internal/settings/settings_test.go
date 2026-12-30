// SPDX-License-Identifier: GPL-3.0-or-later

package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadMissingFileYieldsDefaults(t *testing.T) {
	s, err := LoadFile(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if s != Default() {
		t.Fatalf("got %+v, want defaults %+v", s, Default())
	}
	if !s.AutoCheckOnLaunch || !s.RelaunchAfterUpgrade || !s.UseSystemProxy {
		t.Fatalf("default toggles should be on: %+v", s)
	}
	if s.Appearance != AppearanceSystem {
		t.Fatalf("default appearance = %q, want system", s.Appearance)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "settings.json")
	want := Settings{AutoCheckOnLaunch: false, RelaunchAfterUpgrade: false, CacheDir: filepath.Join(t.TempDir(), "farrier-cache"), Appearance: AppearanceDark, UseSystemProxy: false}
	if err := SaveFile(path, want); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	got, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("temp file should be gone after rename, stat err = %v", err)
	}
}

func TestLoadCorruptFileFallsBackToDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := LoadFile(path)
	if err == nil {
		t.Fatal("expected a parse error")
	}
	if got != Default() {
		t.Fatalf("corrupt file should yield defaults, got %+v", got)
	}
}

func TestNormalizedDropsRelativeCacheDir(t *testing.T) {
	for _, in := range []string{"relative/dir", "./cache", "  ../x  "} {
		s := Settings{AutoCheckOnLaunch: true, CacheDir: in}.Normalized()
		if s.CacheDir != "" {
			t.Fatalf("relative %q should be dropped, got %q", in, s.CacheDir)
		}
	}
	base := t.TempDir()
	sep := string(os.PathSeparator)
	raw := "  " + base + sep + "farrier" + sep + ".." + sep + "cache  "
	s := Settings{CacheDir: raw}.Normalized()
	if want := filepath.Join(base, "cache"); s.CacheDir != want {
		t.Fatalf("absolute path should be cleaned, got %q want %q", s.CacheDir, want)
	}
}

func TestEffectiveCacheDir(t *testing.T) {
	t.Setenv("FARRIER_HOME", t.TempDir())
	if got, want := (Settings{}).EffectiveCacheDir(), filepath.Join(os.Getenv("FARRIER_HOME"), "cache"); got != want {
		t.Fatalf("default effective dir = %q, want %q", got, want)
	}
	if got := (Settings{CacheDir: "/tmp/custom"}).EffectiveCacheDir(); got != "/tmp/custom" {
		t.Fatalf("custom effective dir = %q", got)
	}
}

func TestValidateCacheDir(t *testing.T) {
	if err := ValidateCacheDir(""); err != nil {
		t.Fatalf("empty dir should be valid: %v", err)
	}
	if err := ValidateCacheDir("relative/dir"); err == nil {
		t.Fatal("relative dir should be rejected")
	}
	dir := filepath.Join(t.TempDir(), "downloads")
	if err := ValidateCacheDir(dir); err != nil {
		t.Fatalf("absolute dir should be valid: %v", err)
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Fatalf("dir should have been created: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("probe file should be removed, found %d entries", len(entries))
	}
	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ValidateCacheDir(file); err == nil {
		t.Fatal("a file path should be rejected")
	}
}

func TestOldSettingsFileKeepsNewDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"auto_check_on_launch":false,"relaunch_after_upgrade":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.AutoCheckOnLaunch {
		t.Error("saved auto check preference was lost")
	}
	if !got.UseSystemProxy {
		t.Error("missing use_system_proxy should default to on")
	}
	if got.Appearance != AppearanceSystem {
		t.Errorf("missing appearance = %q, want system", got.Appearance)
	}
}

func TestNormalizedFixesUnknownAppearance(t *testing.T) {
	if got := (Settings{Appearance: "sepia"}).Normalized().Appearance; got != AppearanceSystem {
		t.Fatalf("appearance = %q, want system", got)
	}
	if got := (Settings{Appearance: AppearanceLight}).Normalized().Appearance; got != AppearanceLight {
		t.Fatalf("appearance = %q, want light", got)
	}
}

func TestDownloadConnectionsSnapToOfferedThreads(t *testing.T) {
	if got := DownloadThreadOptions; len(got) != 7 || got[0] != 1 || got[6] != 64 {
		t.Fatalf("DownloadThreadOptions = %v, want 1 2 4 8 16 32 64", got)
	}
	cases := map[int]int{0: DefaultDownloadConnections, 1: 1, 2: 2, 4: 4, 8: 8, 16: 16, 32: 32, 64: 64, 3: 2, 10: 8, 100: 64}
	for in, want := range cases {
		if got := (Settings{DownloadConnections: in}).DownloadThreads(); got != want {
			t.Errorf("DownloadThreads(%d) = %d, want %d", in, got, want)
		}
	}
	for in, want := range map[int]int{0: 0, 1: 1, 64: 64, 10: 8, 3: 2, -1: 0, 65: 0} {
		if got := (Settings{DownloadConnections: in}).Normalized().DownloadConnections; got != want {
			t.Errorf("Normalized(%d).DownloadConnections = %d, want %d", in, got, want)
		}
	}
}
