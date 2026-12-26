// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package scan

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseCodesign(t *testing.T) {
	signed := `Executable=/Applications/Foo.app/Contents/MacOS/Foo
Identifier=com.example.foo
Format=app bundle with Mach-O universal (x86_64 arm64)
CodeDirectory v=20500 size=466 flags=0x10000(runtime) hashes=7+7 location=embedded
Signature size=4385
Authority=Apple Development: Someone (AK52JP2G5T)
Authority=Apple Worldwide Developer Relations Certification Authority
TeamIdentifier=AK52JP2G5T
Sealed Resources version=2 rules=13 files=8
`
	id, team := parseCodesign(signed)
	if id != "com.example.foo" || team != "AK52JP2G5T" {
		t.Errorf("parseCodesign(signed) = %q, %q", id, team)
	}

	adhoc := "Identifier=com.example.bar\nTeamIdentifier=not set\nSignature=adhoc\n"
	id, team = parseCodesign(adhoc)
	if id != "com.example.bar" || team != "" {
		t.Errorf("parseCodesign(adhoc) = %q, %q", id, team)
	}
}

func writeBundle(t *testing.T, root, name, plist string) string {
	t.Helper()
	app := filepath.Join(root, name+".app")
	contents := filepath.Join(app, "Contents")
	if err := os.MkdirAll(contents, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	return app
}

func TestInspectApp(t *testing.T) {
	root := t.TempDir()
	appPath := writeBundle(t, root, "Demo", `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleIdentifier</key><string>com.example.demo</string>
	<key>CFBundleName</key><string>Demo</string>
	<key>CFBundleShortVersionString</key><string>1.2.3</string>
	<key>CFBundleVersion</key><string>456</string>
	<key>LSMinimumSystemVersion</key><string>13.0</string>
	<key>SUFeedURL</key><string>https://example.com/appcast.xml</string>
	<key>SUPublicEDKey</key><string>abc=</string>
</dict>
</plist>`)

	app, ok := inspectApp(appPath)
	if !ok {
		t.Fatal("inspectApp rejected a valid bundle")
	}
	if app.BundleID != "com.example.demo" || app.Name != "Demo" ||
		app.ShortVersion != "1.2.3" || app.BuildVersion != "456" ||
		app.MinOS != "13.0" || app.SparkleFeed != "https://example.com/appcast.xml" ||
		app.SparklePubKey != "abc=" || app.Path != appPath {
		t.Errorf("inspectApp = %+v", app)
	}
	// The fixture is unsigned, so codesign must have left these empty
	// instead of failing the bundle.
	if app.TeamID != "" || app.SigningID != "" {
		t.Errorf("unsigned fixture got signature fields: %+v", app)
	}
}

func TestInspectAppSkipsApple(t *testing.T) {
	root := t.TempDir()
	appPath := writeBundle(t, root, "Safari", `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
	<key>CFBundleIdentifier</key><string>com.apple.Safari</string>
	<key>CFBundleShortVersionString</key><string>18.0</string>
</dict></plist>`)
	if _, ok := inspectApp(appPath); ok {
		t.Error("com.apple.* app should be skipped")
	}
}
