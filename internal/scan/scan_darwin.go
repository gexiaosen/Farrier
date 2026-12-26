// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package scan

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"howett.net/plist"

	"github.com/gexiaosen/farrier/internal/model"
)

func defaultRoots() []string {
	candidates := []string{"/Applications"}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, "Applications"))
	}
	var roots []string
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			roots = append(roots, c)
		}
	}
	return roots
}

// infoPlist is the subset of Contents/Info.plist Farrier reads.
type infoPlist struct {
	BundleID      string `plist:"CFBundleIdentifier"`
	Name          string `plist:"CFBundleName"`
	DisplayName   string `plist:"CFBundleDisplayName"`
	ShortVersion  string `plist:"CFBundleShortVersionString"`
	BuildVersion  string `plist:"CFBundleVersion"`
	MinOS         string `plist:"LSMinimumSystemVersion"`
	SparkleFeed   string `plist:"SUFeedURL"`
	SparklePubKey string `plist:"SUPublicEDKey"`
}

// inspectApp reads one bundle and drops Apple's own apps (com.apple.*):
// they are not updatable by anyone but Software Update.
func inspectApp(path string) (model.InstalledApp, bool) {
	app, ok := readBundle(path)
	if !ok || strings.HasPrefix(app.BundleID, "com.apple.") {
		return model.InstalledApp{}, false
	}
	return app, true
}

// readBundle reads the Info.plist and the code signature of one bundle
// without judging what it is.
func readBundle(path string) (model.InstalledApp, bool) {
	data, err := os.ReadFile(filepath.Join(path, "Contents", "Info.plist"))
	if err != nil {
		return model.InstalledApp{}, false
	}
	var info infoPlist
	if _, err := plist.Unmarshal(data, &info); err != nil {
		return model.InstalledApp{}, false
	}
	if info.BundleID == "" {
		return model.InstalledApp{}, false
	}
	name := info.Name
	if info.DisplayName != "" {
		name = info.DisplayName
	}
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(path), ".app")
	}
	id, team := signingInfo(path)
	appStore := hasAppStoreMarker(path)
	managed := ""
	if !appStore {
		// A Mac App Store receipt means the store owns the update even for
		// vendors that also ship Microsoft AutoUpdate / Creative Cloud.
		managed = managedBy(path, info.BundleID)
	}
	return model.InstalledApp{
		BundleID:      info.BundleID,
		Name:          name,
		Path:          path,
		ShortVersion:  strings.TrimSpace(info.ShortVersion),
		BuildVersion:  strings.TrimSpace(info.BuildVersion),
		TeamID:        team,
		SigningID:     id,
		SparkleFeed:   strings.TrimSpace(info.SparkleFeed),
		SparklePubKey: strings.TrimSpace(info.SparklePubKey),
		MinOS:         strings.TrimSpace(info.MinOS),
		AppStore:      appStore,
		ManagedBy:     managed,
	}, true
}

// hasAppStoreMarker reports whether the bundle came from the Mac App Store.
// Mac apps carry Contents/_MASReceipt; iOS/iPad apps running on Apple
// silicon wrap the receipt in Wrapper/iTunesMetadata.plist instead.
func hasAppStoreMarker(path string) bool {
	if st, err := os.Stat(filepath.Join(path, "Contents", "_MASReceipt")); err == nil && (st.IsDir() || st.Size() > 0) {
		return true
	}
	if st, err := os.Stat(filepath.Join(path, "Wrapper", "iTunesMetadata.plist")); err == nil && st.Size() > 0 {
		return true
	}
	return false
}

// managedBy names an external updater that owns the app, if any. Those apps
// are checked by their own manager and must not be replaced directly.
func managedBy(path, bundleID string) string {
	slashPath := filepath.ToSlash(path)
	if strings.Contains(slashPath, "/Setapp/") {
		return "Setapp"
	}
	if strings.HasPrefix(bundleID, "com.adobe.") || strings.Contains(slashPath, "/Adobe ") {
		return "Adobe Creative Cloud"
	}
	switch bundleID {
	case "com.microsoft.Word", "com.microsoft.Excel", "com.microsoft.Powerpoint",
		"com.microsoft.Outlook", "com.microsoft.onenote.mac", "com.microsoft.teams2",
		"com.microsoft.autoupdate2":
		return "Microsoft AutoUpdate"
	}
	return ""
}

// signingInfo reads the bundle's code signature with codesign(1). A bundle
// that is unsigned or whose signature cannot be read still gets reported,
// with empty strings: the user should see the app, and verification later
// decides what may be installed over it.
func signingInfo(path string) (identifier, teamID string) {
	out, err := exec.Command("codesign", "-dv", "--verbose=4", path).CombinedOutput()
	if err != nil && len(out) == 0 {
		return "", ""
	}
	return parseCodesign(string(out))
}

// parseCodesign pulls Identifier= and TeamIdentifier= out of the output of
// `codesign -dv --verbose=4` (which codesign writes to stderr).
func parseCodesign(out string) (identifier, teamID string) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "Identifier="); ok {
			identifier = v
		}
		if v, ok := strings.CutPrefix(line, "TeamIdentifier="); ok && v != "not set" {
			teamID = v
		}
	}
	return identifier, teamID
}
