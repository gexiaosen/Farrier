// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// icnsBundle writes a minimal .app whose ICNS holds the given PNG payload.
func icnsBundle(t *testing.T, png []byte) string {
	t.Helper()
	app := filepath.Join(t.TempDir(), "Demo.app")
	res := filepath.Join(app, "Contents", "Resources")
	if err := os.MkdirAll(res, 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIconFile</key><string>Demo</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	var icns []byte
	icns = append(icns, "icns"...)
	icns = binary.BigEndian.AppendUint32(icns, uint32(8+8+len(png)))
	icns = append(icns, "ic07"...)
	icns = binary.BigEndian.AppendUint32(icns, uint32(8+len(png)))
	icns = append(icns, png...)
	if err := os.WriteFile(filepath.Join(res, "Demo.icns"), icns, 0o644); err != nil {
		t.Fatal(err)
	}
	return app
}

func TestAppIconFromBundleWithFallback(t *testing.T) {
	png, err := os.ReadFile("resources/icon.png")
	if err != nil {
		t.Fatal(err)
	}
	bundle := icnsBundle(t, png)
	a := newApp(fixture())

	if ic := a.appIcon(row{Path: bundle}); ic == nil {
		t.Fatal("appIcon returned nil for a bundle with a valid .icns")
	}
	// Cached: the second lookup returns the same bitmap.
	r := row{Path: bundle}
	if a.appIcon(r) != a.appIcon(r) {
		t.Fatal("appIcon did not reuse the cached bitmap")
	}
	// Missing / empty paths keep the monogram fallback.
	missing := filepath.Join(t.TempDir(), "Missing.app")
	if ic := a.appIcon(row{Path: missing}); ic != nil {
		t.Fatal("appIcon returned an icon for a missing bundle")
	}
	if ic := a.appIcon(row{Path: ""}); ic != nil {
		t.Fatal("appIcon returned an icon for an empty path")
	}
}

func TestBuildRowsCarriesBundlePath(t *testing.T) {
	apps := fixture().apps
	rows := buildRows(apps, nil, nil, nil, nil)
	if len(rows) != len(apps) {
		t.Fatalf("got %d rows, want %d", len(rows), len(apps))
	}
	for i, r := range rows {
		if r.Path != apps[i].Path {
			t.Fatalf("row %d path = %q, want %q", i, r.Path, apps[i].Path)
		}
	}
}
