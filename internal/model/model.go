// SPDX-License-Identifier: GPL-3.0-or-later

// Package model defines the data types shared by scanning, update sources,
// verification, installation and storage.
package model

// SourceKind names where an update candidate came from.
type SourceKind string

const (
	// SourceSparkle is an app's own Sparkle appcast feed (SUFeedURL).
	SourceSparkle SourceKind = "sparkle"
	// SourceGitHub is a GitHub Releases repository mapped by a recipe.
	SourceGitHub SourceKind = "github"
	// SourceRecipe is any other recipe-driven source (direct URL, Homebrew
	// cask API, ...).
	SourceRecipe SourceKind = "recipe"
)

// InstalledApp is an application bundle found on disk, with the signature
// facts verification needs later.
type InstalledApp struct {
	BundleID      string `json:"bundle_id"`
	Name          string `json:"name"`
	Path          string `json:"path"`
	ShortVersion  string `json:"short_version,omitempty"`
	BuildVersion  string `json:"build_version,omitempty"`
	TeamID        string `json:"team_id,omitempty"`
	SigningID     string `json:"signing_id,omitempty"`
	SparkleFeed   string `json:"sparkle_feed,omitempty"`
	SparklePubKey string `json:"sparkle_pubkey,omitempty"`
	MinOS         string `json:"min_os,omitempty"`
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
	EdSignature  string       `json:"ed_signature,omitempty"`
	ReleaseNotes string       `json:"release_notes,omitempty"`
	Source       SourceKind   `json:"source"`
}
