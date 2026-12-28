// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package scan

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/gexiaosen/farrier/internal/model"
)

func writeFile(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
}

func TestParseAppImageFilename(t *testing.T) {
	cases := []struct {
		base, name, version string
	}{
		{"Demo-2.3.1-x86_64.AppImage", "Demo", "2.3.1"},
		{"My App v1.2.3.AppImage", "My App", "1.2.3"},
		{"Tool_4.0.0-beta.1_arm64.AppImage", "Tool", "4.0.0"},
		{"Plain.AppImage", "Plain", ""},
	}
	for _, tc := range cases {
		name, ver := parseAppImageFilename(tc.base)
		if name != tc.name || ver != tc.version {
			t.Errorf("parseAppImageFilename(%q) = (%q, %q), want (%q, %q)", tc.base, name, ver, tc.name, tc.version)
		}
	}
}

func TestScanLinuxDesktopAndAppImages(t *testing.T) {
	root := t.TempDir()
	appImage := filepath.Join(root, "apps", "Demo-1.0.0-x86_64.AppImage")
	writeFile(t, appImage, []byte("fake appimage"), 0o755)
	icon := filepath.Join(root, "demo.png")
	writeFile(t, icon, []byte("png"), 0o644)
	desktop := filepath.Join(root, "applications", "demo.desktop")
	writeFile(t, desktop, []byte(fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=Demo App
Exec=env DEMO=1 "%s" %%U
Icon=%s
`, appImage, icon)), 0o644)
	other := filepath.Join(root, "more", "Other-2.3.4-arm64.AppImage")
	writeFile(t, other, []byte("fake other"), 0o755)
	// NoDisplay entries are skipped.
	writeFile(t, filepath.Join(root, "applications", "hidden.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=Hidden\nExec=/bin/true\nNoDisplay=true\n"), 0o644)

	apps, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]model.InstalledApp{}
	for _, a := range apps {
		byID[a.BundleID] = a
	}
	if len(apps) != 2 {
		t.Fatalf("Scan returned %d apps: %+v", len(apps), apps)
	}
	demo, ok := byID["demo"]
	if !ok {
		t.Fatalf("desktop app not found: %+v", apps)
	}
	if demo.Format != model.FormatAppImage || demo.Name != "Demo App" || demo.ShortVersion != "1.0.0" ||
		demo.Path != appImage || demo.IconPath != icon {
		t.Errorf("desktop AppImage = %+v", demo)
	}
	standalone, ok := byID["appimage.other"]
	if !ok {
		t.Fatalf("standalone AppImage not found: %+v", apps)
	}
	if standalone.Format != model.FormatAppImage || standalone.Name != "Other" ||
		standalone.ShortVersion != "2.3.4" || standalone.Path != other {
		t.Errorf("standalone AppImage = %+v", standalone)
	}
}

func TestScanLinuxManagedDesktopEntries(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "applications", "flat.desktop"), []byte(`[Desktop Entry]
Type=Application
Name=Flat Demo
Exec=/usr/bin/flatpak run org.example.Flat
X-Flatpak=org.example.Flat
`), 0o644)
	snapDesktop := filepath.Join(root, "snapd", "desktop", "applications", "snap-demo_demo.desktop")
	writeFile(t, snapDesktop, []byte(`[Desktop Entry]
Type=Application
Name=Snap Demo
Exec=/snap/demo/current/demo
`), 0o644)

	apps, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]model.InstalledApp{}
	for _, a := range apps {
		byID[a.BundleID] = a
	}
	if a := byID["flat"]; a.ManagedBy != "Flatpak" {
		t.Errorf("flatpak entry = %+v", a)
	}
	if a := byID["snap-demo_demo"]; a.ManagedBy != "Snap" {
		t.Errorf("snap entry = %+v", a)
	}

	if _, err := exec.LookPath("dpkg-query"); err != nil {
		t.Skip("dpkg-query not installed; skipping APT ownership check")
	}
	if _, err := os.Stat("/usr/bin/true"); err != nil {
		t.Skip("/usr/bin/true not present; skipping APT ownership check")
	}
	aptRoot := t.TempDir()
	writeFile(t, filepath.Join(aptRoot, "applications", "true.desktop"), []byte(`[Desktop Entry]
Type=Application
Name=True Tool
Exec=/usr/bin/true
`), 0o644)
	apps, err = Scan(aptRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || apps[0].ManagedBy != "APT" || apps[0].ShortVersion == "" {
		t.Errorf("APT-owned desktop entry = %+v", apps)
	}
}

func TestRecordAppImageVersionSidecar(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Demo-1.0.0.AppImage")
	writeFile(t, path, []byte("new binary contents"), 0o755)
	if err := RecordAppImageVersion(path, "demo", "2.0.0"); err != nil {
		t.Fatal(err)
	}
	app, ok := InspectBundle(path)
	if !ok || app.ShortVersion != "2.0.0" {
		t.Fatalf("InspectBundle after sidecar = %+v, %v", app, ok)
	}
	if _, err := os.Stat(sidecarPath(path)); err != nil {
		t.Errorf("sidecar file missing: %v", err)
	}
	// A different binary size invalidates the stale sidecar.
	writeFile(t, path, []byte("different size of binary contents here"), 0o755)
	app, ok = InspectBundle(path)
	if !ok || app.ShortVersion != "1.0.0" {
		t.Errorf("stale sidecar should fall back to filename version: %+v, %v", app, ok)
	}
}

func TestResolveIconXDG(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_DATA_HOME", home)
	iconPath := filepath.Join(home, "icons", "hicolor", "256x256", "apps", "demo.png")
	writeFile(t, iconPath, []byte("png"), 0o644)
	if got := resolveIcon("demo"); got != iconPath {
		t.Errorf("resolveIcon(demo) = %q, want %q", got, iconPath)
	}
	if got := resolveIcon("missing"); got != "" {
		t.Errorf("resolveIcon(missing) = %q, want empty", got)
	}
}
