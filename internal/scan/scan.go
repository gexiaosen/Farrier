// SPDX-License-Identifier: GPL-3.0-or-later

// Package scan discovers the applications installed on the local machine.
package scan

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gexiaosen/farrier/internal/model"
)

// DefaultRoots returns the application folders that exist on this machine.
// On macOS these are /Applications and ~/Applications; on Linux they are the
// XDG desktop-entry directories plus the usual AppImage folders.
func DefaultRoots() []string { return defaultRoots() }

// InspectBundle reads one app on disk: on macOS its Info.plist and code
// signature, on Linux its AppImage filename/sidecar facts. It returns false
// when the path cannot be read as an application.
func InspectBundle(path string) (model.InstalledApp, bool) { return readBundle(path) }

// Scan discovers applications under roots (DefaultRoots when none is given)
// and returns them sorted by name. A single broken entry never fails the
// scan.
func Scan(roots ...string) ([]model.InstalledApp, error) {
	apps, err := scanRoots(roots)
	if err != nil {
		return nil, err
	}
	sort.Slice(apps, func(i, j int) bool {
		li, lj := strings.ToLower(apps[i].Name), strings.ToLower(apps[j].Name)
		if li != lj {
			return li < lj
		}
		if apps[i].Name != apps[j].Name {
			return apps[i].Name < apps[j].Name
		}
		return apps[i].BundleID < apps[j].BundleID
	})
	return apps, nil
}

// appImageSidecar is the small hidden metadata file Farrier writes next to
// an AppImage after a successful swap, because the in-place filename often
// still carries the old version number.
type appImageSidecar struct {
	BundleID string `json:"bundle_id"`
	Version  string `json:"version"`
	Size     int64  `json:"size,omitempty"`
}

func sidecarPath(appPath string) string {
	return filepath.Join(filepath.Dir(appPath), "."+filepath.Base(appPath)+".farrier.json")
}

// RecordAppImageVersion remembers the version now installed at appPath so a
// rescan does not fall back to the old version embedded in the filename.
func RecordAppImageVersion(appPath, bundleID, version string) error {
	return recordSingleFileVersion(appPath, bundleID, version)
}

// RecordExeVersion is the Windows portable-EXE counterpart of
// RecordAppImageVersion: the swapped file keeps its old name (and may carry
// no PE version resource), so the version from the update feed is written
// to the hidden sidecar next to it.
func RecordExeVersion(appPath, bundleID, version string) error {
	return recordSingleFileVersion(appPath, bundleID, version)
}

func recordSingleFileVersion(appPath, bundleID, version string) error {
	version = strings.TrimSpace(version)
	if appPath == "" || version == "" {
		return nil
	}
	st, err := os.Stat(appPath)
	if err != nil {
		return err
	}
	data, err := json.Marshal(appImageSidecar{BundleID: bundleID, Version: version, Size: st.Size()})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(appPath), ".farrier-sidecar-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err = tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err = tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err = os.Chmod(name, 0o644); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, sidecarPath(appPath))
}

// readVersionSidecar reads the sidecar written after a single-file update.
func readVersionSidecar(appPath string) (appImageSidecar, bool) {
	data, err := os.ReadFile(sidecarPath(appPath))
	if err != nil {
		return appImageSidecar{}, false
	}
	var sc appImageSidecar
	if err := json.Unmarshal(data, &sc); err != nil || strings.TrimSpace(sc.Version) == "" {
		return appImageSidecar{}, false
	}
	return sc, true
}
