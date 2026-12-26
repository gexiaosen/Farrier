// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package unpack

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// makeApp builds a minimal app bundle at dir/name.app.
func makeApp(t *testing.T, dir, name string) string {
	t.Helper()
	app := filepath.Join(dir, name+".app")
	contents := filepath.Join(app, "Contents")
	if err := os.MkdirAll(contents, 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
	<key>CFBundleIdentifier</key><string>com.example.` + name + `</string>
	<key>CFBundleName</key><string>` + name + `</string>
	<key>CFBundleShortVersionString</key><string>1.0</string>
	<key>CFBundleVersion</key><string>10</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contents, name), []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	return app
}

func run(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v: %s", name, args, err, out)
	}
}

func TestExtractZip(t *testing.T) {
	src := t.TempDir()
	app := makeApp(t, src, "Demo")
	zipPath := filepath.Join(t.TempDir(), "Demo.zip")
	run(t, "ditto", "-c", "-k", "--keepParent", app, zipPath)

	dest := t.TempDir()
	got, err := ExtractApp(zipPath, dest)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dest, "Demo.app"); got != want {
		t.Errorf("ExtractApp = %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(got, "Contents", "Info.plist")); err != nil {
		t.Errorf("extracted app is incomplete: %v", err)
	}
}

func TestExtractZipInFolder(t *testing.T) {
	src := t.TempDir()
	folder := filepath.Join(src, "Install")
	makeApp(t, folder, "Demo")
	zipPath := filepath.Join(t.TempDir(), "Demo.zip")
	run(t, "ditto", "-c", "-k", "--keepParent", folder, zipPath)

	dest := t.TempDir()
	got, err := ExtractApp(zipPath, dest)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dest, "Install", "Demo.app"); got != want {
		t.Errorf("ExtractApp = %q, want %q", got, want)
	}
}

func TestExtractZipWithoutApp(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "readme.txt"), []byte("no app here"), 0o644); err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(t.TempDir(), "Plain.zip")
	run(t, "ditto", "-c", "-k", src, zipPath)

	if _, err := ExtractApp(zipPath, t.TempDir()); err == nil {
		t.Error("zip without an app was accepted")
	}
}

func TestExtractDMG(t *testing.T) {
	src := t.TempDir()
	makeApp(t, src, "Demo")
	dmg := filepath.Join(t.TempDir(), "Demo.dmg")
	run(t, "hdiutil", "create", "-volname", "FarrierUnpackTest", "-srcfolder", src, "-ov", "-format", "UDZO", dmg)

	dest := t.TempDir()
	got, err := ExtractApp(dmg, dest)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dest, "Demo.app"); got != want {
		t.Errorf("ExtractApp = %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(got, "Contents", "Info.plist")); err != nil {
		t.Errorf("extracted app is incomplete: %v", err)
	}
}

func TestExtractTarXZ(t *testing.T) {
	src := t.TempDir()
	makeApp(t, src, "Demo")
	archive := filepath.Join(t.TempDir(), "Demo.tar.xz")
	run(t, "tar", "-cJf", archive, "-C", src, "Demo.app")

	dest := t.TempDir()
	got, err := ExtractApp(archive, dest)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dest, "Demo.app"); got != want {
		t.Errorf("ExtractApp = %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(got, "Contents", "Info.plist")); err != nil {
		t.Errorf("extracted app is incomplete: %v", err)
	}
}

func TestExtractTarGzInFolder(t *testing.T) {
	src := t.TempDir()
	folder := filepath.Join(src, "Install")
	makeApp(t, folder, "Demo")
	archive := filepath.Join(t.TempDir(), "Demo.tgz")
	run(t, "tar", "-czf", archive, "-C", src, "Install")

	dest := t.TempDir()
	got, err := ExtractApp(archive, dest)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dest, "Install", "Demo.app"); got != want {
		t.Errorf("ExtractApp = %q, want %q", got, want)
	}
}

func TestExtractAppRejectsUnknown(t *testing.T) {
	if _, err := ExtractApp("Install.pkg", t.TempDir()); err == nil {
		t.Error(".pkg was accepted")
	}
	if _, err := ExtractApp("broken.zip", t.TempDir()); err == nil {
		t.Error("a file that is not a zip was accepted")
	}
}
