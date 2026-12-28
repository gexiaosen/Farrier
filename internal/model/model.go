// SPDX-License-Identifier: GPL-3.0-or-later

// Package model defines the data types shared by scanning, update sources,
// verification, installation and storage.
package model

// SourceKind names where an update candidate came from.
type SourceKind string

const (
	// SourceSparkle is an app's own Sparkle appcast feed (SUFeedURL).
	SourceSparkle SourceKind = "sparkle"
	// SourceGitHub is a GitHub Releases repository mapped by a recipe or an
	// override.
	SourceGitHub SourceKind = "github"
	// SourceElectron is an electron-updater latest-mac.yml feed, either
	// configured by a recipe, discovered from app-update.yml or overridden.
	SourceElectron SourceKind = "electron"
	// SourceTauri is a Tauri updater JSON feed configured by a recipe.
	SourceTauri SourceKind = "tauri"
	// SourceJSON is a generic JSON update feed configured by a recipe or
	// override with configurable field paths.
	SourceJSON SourceKind = "json"
	// SourceAppStore is an app installed from the Mac App Store. Updates are
	// checked through iTunes lookup and handed off to the App Store.
	SourceAppStore SourceKind = "appstore"
	// SourceHomebrew is a Homebrew Cask matched through the cask catalog.
	SourceHomebrew SourceKind = "homebrew"
	// SourceRecipe is a generic recipe-driven source.
	SourceRecipe SourceKind = "recipe"
	// SourceWinget is a Windows Package Manager upgrade match. Farrier shows
	// the available version but leaves installation to winget / the vendor.
	SourceWinget SourceKind = "winget"
)

// Label is the short human-readable name of a source kind.
func (k SourceKind) Label() string {
	switch k {
	case SourceSparkle:
		return "Sparkle"
	case SourceGitHub:
		return "GitHub"
	case SourceElectron:
		return "Electron"
	case SourceTauri:
		return "Tauri"
	case SourceJSON:
		return "JSON"
	case SourceAppStore:
		return "App Store"
	case SourceHomebrew:
		return "Homebrew"
	case SourceRecipe:
		return "Recipe"
	case SourceWinget:
		return "winget"
	default:
		return string(k)
	}
}

// SourceOverride is a user-supplied update source for one app. It takes
// precedence over every automatic source and is kept in the store.
type SourceOverride struct {
	BundleID  string     `json:"bundle_id"`
	Kind      SourceKind `json:"kind"`                 // sparkle, github, electron, tauri, json, appstore, homebrew
	Value     string     `json:"value,omitempty"`      // feed URL, owner/repo, or empty for appstore
	Asset     string     `json:"asset,omitempty"`      // optional regexp for asset picking
	PublicKey string     `json:"public_key,omitempty"` // Ed25519 public key for tauri/json
}

// FormatAppImage marks a single-file Linux AppImage application. Empty
// Format is a macOS .app bundle.
const FormatAppImage = "appimage"

// FormatExe marks a portable single-file Windows .exe application.
const FormatExe = "exe"

// FormatWin32 marks an application installed through a Windows installer
// (registry Uninstall entry); Farrier lists it but leaves updates to the
// external installer unless a dedicated integration lands.
const FormatWin32 = "win32"

// Windows installer kinds Farrier can drive silently itself.
const (
	InstallKindMSI  = "msi"
	InstallKindNSIS = "nsis"
	InstallKindInno = "inno"
)

// InstalledApp is an application bundle found on disk, with the signature
// facts verification needs later.
type InstalledApp struct {
	BundleID      string `json:"bundle_id"`
	Name          string `json:"name"`
	Path          string `json:"path"`
	Format        string `json:"format,omitempty"`    // "" = macOS .app bundle, "appimage" = Linux AppImage
	IconPath      string `json:"icon_path,omitempty"` // resolved icon path on Linux desktop entries
	ShortVersion  string `json:"short_version,omitempty"`
	BuildVersion  string `json:"build_version,omitempty"`
	TeamID        string `json:"team_id,omitempty"`
	SigningID     string `json:"signing_id,omitempty"`
	SparkleFeed   string `json:"sparkle_feed,omitempty"`
	SparklePubKey string `json:"sparkle_pubkey,omitempty"`
	MinOS         string `json:"min_os,omitempty"`
	// AppStore is true when the bundle carries a Mac App Store receipt or
	// iPad-on-Mac iTunesMetadata.plist.
	AppStore bool `json:"app_store,omitempty"`
	// ManagedBy names an external updater that owns the app (Setapp,
	// Microsoft AutoUpdate, Adobe Creative Cloud, ...).
	ManagedBy string `json:"managed_by,omitempty"`
	// InstallKind identifies a Windows installer Farrier can run silently
	// ("msi" or "nsis"); "inno" and "" are listed but not auto-installed.
	InstallKind string `json:"install_kind,omitempty"`
	// InstallLocation is the Windows install directory from the Uninstall
	// registry key, when present.
	InstallLocation string `json:"install_location,omitempty"`
	// UninstallCommand is the Windows UninstallString kept for diagnostics.
	UninstallCommand string `json:"uninstall_command,omitempty"`
	// SkippedVersion is the update version the user chose to skip (user
	// state kept in the store, not read from the bundle).
	SkippedVersion string `json:"skipped_version,omitempty"`
}

// UpdateCandidate is a newer version of an installed app discovered from a
// source, before any verification or download.
type UpdateCandidate struct {
	App          InstalledApp `json:"app"`
	Version      string       `json:"version"`                 // build version, compared against the installed build
	ShortVersion string       `json:"short_version,omitempty"` // marketing version shown to people
	DownloadURL  string       `json:"download_url"`
	Size         int64        `json:"size,omitempty"`
	SHA256       string       `json:"sha256,omitempty"`
	SHA512       string       `json:"sha512,omitempty"` // hex or base64 (electron-updater feed)
	EdSignature  string       `json:"ed_signature,omitempty"`
	// Ed25519Signature / Ed25519PublicKey carry Tauri / generic JSON
	// Ed25519 signatures (base64, over the archive bytes) and the trusted
	// public key configured by the recipe or override.
	Ed25519Signature string     `json:"ed25519_signature,omitempty"`
	Ed25519PublicKey string     `json:"ed25519_public_key,omitempty"`
	ReleaseNotes     string     `json:"release_notes,omitempty"`
	Source           SourceKind `json:"source"`
	// WingetID is the matched Windows Package Manager package identifier
	// for winget-backed updates.
	WingetID string `json:"winget_id,omitempty"`
}
