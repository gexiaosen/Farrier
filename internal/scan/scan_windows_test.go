// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package scan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gexiaosen/farrier/internal/model"
)

func TestParseExeFilename(t *testing.T) {
	cases := []struct {
		base, name, version string
	}{
		{"Demo Tool-2.3.1-x64.exe", "Demo Tool", "2.3.1"},
		{"Demo_2.0.0.exe", "Demo", "2.0.0"},
		{"Plain.exe", "Plain", ""},
	}
	for _, tc := range cases {
		name, ver := parseExeFilename(tc.base)
		if name != tc.name || ver != tc.version {
			t.Errorf("parseExeFilename(%q) = (%q, %q), want (%q, %q)", tc.base, name, ver, tc.name, tc.version)
		}
	}
	if got := trimVersionZeros("2.0.0.0"); got != "2.0" && got != "2.0.0" {
		// 2.0.0.0 trims to 2.0; the key property is no trailing .0 beyond two parts.
		t.Errorf("trimVersionZeros = %q", got)
	}
	if trimVersionZeros("2.0.0.0") != "2.0" {
		t.Errorf("trimVersionZeros(2.0.0.0) = %q, want 2.0", trimVersionZeros("2.0.0.0"))
	}
}

func TestScanPortableExe(t *testing.T) {
	root := t.TempDir()
	exe := filepath.Join(root, "Demo Tool-1.2.3.exe")
	if err := os.WriteFile(exe, []byte("MZ\x90\x00fake"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Helpers and uninstallers are ignored, and subdirectories are not scanned
	// as flat portable apps.
	for _, skip := range []string{"farrier-helper.exe", "unins000.exe", "update.exe"} {
		if err := os.WriteFile(filepath.Join(root, skip), []byte("MZskip"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "nested", "Hidden-1.0.0.exe"), []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	apps, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 {
		t.Fatalf("Scan returned %d apps: %+v", len(apps), apps)
	}
	a := apps[0]
	if a.BundleID != "exe.demo-tool" || a.Format != model.FormatExe || a.ShortVersion != "1.2.3" || a.Path != exe {
		t.Errorf("portable app = %+v", a)
	}
	if a.Name != "Demo Tool" {
		t.Errorf("name = %q", a.Name)
	}
}

func TestRecordExeVersionSidecar(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "Demo-1.0.0.exe")
	if err := os.WriteFile(target, []byte("MZold"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := RecordExeVersion(target, "exe.demo", "2.0.0"); err != nil {
		t.Fatal(err)
	}
	got, ok := InspectBundle(target)
	if !ok || got.ShortVersion != "2.0.0" || got.BundleID != "exe.demo" {
		t.Fatalf("InspectBundle after sidecar = %+v, %v", got, ok)
	}
	// A stale sidecar (different file size) must not override the renamed
	// executable's own facts.
	if err := os.WriteFile(target, []byte("MZold-but-longer"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, ok = InspectBundle(target)
	if !ok || got.ShortVersion == "2.0.0" {
		t.Errorf("stale sidecar should be ignored: %+v", got)
	}
}

// TestFileVersionInfoWindowsExecutable guards against truncating UTF-16
// version strings (VerQueryValue reports string lengths in characters).
func TestFileVersionInfoWindowsExecutable(t *testing.T) {
	path := `C:\Windows\System32\notepad.exe`
	if _, err := os.Stat(path); err != nil {
		t.Skipf("notepad.exe not found: %v", err)
	}
	vi := fileVersionInfo(path)
	if !strings.Contains(strings.ToLower(vi.CompanyName), "microsoft") || len(vi.CompanyName) < 15 {
		t.Errorf("CompanyName = %q, want full Microsoft Corporation", vi.CompanyName)
	}
	if vi.ProductVersion == "" || strings.Count(vi.ProductVersion, ".") < 2 {
		t.Errorf("ProductVersion = %q, want full dotted version", vi.ProductVersion)
	}
	if vi.FileVersion == "" || strings.Count(vi.FileVersion, ".") < 2 {
		t.Errorf("FileVersion = %q, want full dotted version", vi.FileVersion)
	}
}
