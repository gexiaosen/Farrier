// SPDX-License-Identifier: GPL-3.0-or-later

// Package unpack extracts update archives and finds the app bundle inside.
package unpack

import (
	"errors"

	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/gexiaosen/farrier/internal/model"
)

// ExtractApp unpacks archivePath into destDir (created if needed) and
// returns the path of the single .app bundle it contains.
//
// On macOS a .dmg is mounted read-only with hdiutil and the app copied out
// with ditto; a .zip is extracted with ditto -x -k; tar archives (including
// .tar.xz / .tar.gz, which some Sparkle feeds publish) are extracted with
// the system tar. Anything else, or an archive holding no app or several,
// is an error.
func ExtractApp(archivePath, destDir string) (string, error) {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}
	lower := strings.ToLower(archivePath)
	switch {
	case strings.HasSuffix(lower, ".dmg"):
		return extractDMG(archivePath, destDir)
	case strings.HasSuffix(lower, ".zip"):
		return extractZip(archivePath, destDir)
	case strings.HasSuffix(lower, ".tar.xz"), strings.HasSuffix(lower, ".txz"),
		strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"),
		strings.HasSuffix(lower, ".tar"):
		return extractTar(archivePath, destDir)
	default:
		return "", fmt.Errorf("unsupported archive type %q", filepath.Ext(archivePath))
	}
}

func extractDMG(dmg, destDir string) (string, error) {
	mount, err := os.MkdirTemp("", "farrier-dmg-")
	if err != nil {
		return "", err
	}
	defer os.Remove(mount)

	out, err := exec.Command("hdiutil", "attach", "-nobrowse", "-readonly", "-noautoopen", "-mountpoint", mount, dmg).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("hdiutil attach: %v: %s", err, lastLine(out))
	}
	defer exec.Command("hdiutil", "detach", "-force", mount).Run()

	apps, err := findApps(mount, 1)
	if err != nil {
		return "", err
	}
	if len(apps) != 1 {
		return "", fmt.Errorf("dmg contains %d apps, want exactly 1", len(apps))
	}
	dst := filepath.Join(destDir, filepath.Base(apps[0]))
	if out, err := exec.Command("ditto", apps[0], dst).CombinedOutput(); err != nil {
		return "", fmt.Errorf("ditto: %v: %s", err, lastLine(out))
	}
	return dst, nil
}

func extractZip(zipPath, destDir string) (string, error) {
	if out, err := exec.Command("ditto", "-x", "-k", zipPath, destDir).CombinedOutput(); err != nil {
		return "", fmt.Errorf("ditto -x -k: %v: %s", err, lastLine(out))
	}
	apps, err := findApps(destDir, 2)
	if err != nil {
		return "", err
	}
	if len(apps) != 1 {
		return "", fmt.Errorf("zip contains %d apps, want exactly 1", len(apps))
	}
	return apps[0], nil
}

func extractTar(archivePath, destDir string) (string, error) {
	if out, err := exec.Command("tar", "-xf", archivePath, "-C", destDir).CombinedOutput(); err != nil {
		return "", fmt.Errorf("tar -xf: %v: %s", err, lastLine(out))
	}
	apps, err := findApps(destDir, 2)
	if err != nil {
		return "", err
	}
	if len(apps) != 1 {
		return "", fmt.Errorf("archive contains %d apps, want exactly 1", len(apps))
	}
	return apps[0], nil
}

// findApps looks for .app bundles at most maxDepth levels below root. It
// does not descend into bundles, and skips hidden entries and the
// __MACOSX resource-fork folder.
func findApps(root string, maxDepth int) ([]string, error) {
	var apps []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || p == root {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") || name == "__MACOSX" {
			return filepath.SkipDir
		}
		if strings.HasSuffix(strings.ToLower(name), ".app") {
			apps = append(apps, p)
			return filepath.SkipDir
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return filepath.SkipDir
		}
		if strings.Count(rel, string(filepath.Separator))+1 >= maxDepth {
			return filepath.SkipDir
		}
		return nil
	})
	return apps, err
}

func lastLine(out []byte) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// ExtractForApp keeps the macOS/Linux archive strategy; Windows installer
// kinds are handled in unpack_windows.go.
func ExtractForApp(app model.InstalledApp, archivePath, destDir string) (string, error) {
	if app.Format == model.FormatWin32 {
		return "", errors.New("unpack: Windows installers can only be prepared on Windows")
	}
	return ExtractApp(archivePath, destDir)
}
