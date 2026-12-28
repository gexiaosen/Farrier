// SPDX-License-Identifier: GPL-3.0-or-later

package verify

import (
	"fmt"
	"os"
	"strings"

	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/scan"
	"github.com/gexiaosen/farrier/internal/version"
)

// Status is the outcome of one check in the verification chain.
type Status string

const (
	StatusPass Status = "pass"
	StatusFail Status = "fail"
	StatusWarn Status = "warn" // worth knowing, does not block
	StatusSkip Status = "skip" // nothing to check
)

// Check is one step of the chain.
type Check struct {
	Name   string `json:"name"`
	Status Status `json:"status"`
	Detail string `json:"detail"`
}

// Report is the outcome of the verification chain. OK is true only when no
// check failed.
type Report struct {
	OK     bool    `json:"ok"`
	Checks []Check `json:"checks"`
}

// BundleOptions is everything the verification chain inspects.
type BundleOptions struct {
	Installed     model.InstalledApp    // the app on disk now
	Candidate     model.UpdateCandidate // what the update source offered
	StagedPath    string                // the unpacked new .app
	ArchivePath   string                // the downloaded archive; "" skips reading it
	ArchiveSHA256 string                // hex sha256 of ArchivePath; "" skips the digest check
	OSVersion     string                // "" skips the minimum system version check

	// AllowUnverifiedIdentity downgrades the ad-hoc identity refusal to a
	// warning. It is only set after the user explicitly confirmed installing
	// an ad-hoc app whose update carries no verifiable source signature.
	AllowUnverifiedIdentity bool
}

// adhocIdentityRefusal is the detail of the identity gate that refuses an
// ad-hoc app without an EdDSA signature or sha256 digest. Its wording is
// matched by AdHocIdentityRefusal so the UI and CLI can offer an explicit
// override for this single case.
const adhocIdentityRefusal = "ad-hoc app (no team id) without a verifiable source signature (EdDSA or sha256): refusing automatic install"

// Package variables are seams so tests can swap out macOS tools.
var (
	inspectBundle  = scan.InspectBundle
	verifyCodesign = codesignVerify
	notarized      = isNotarized
)

// Bundle runs the verification chain of docs/architecture.md §8 against a
// staged app bundle and reports every check it ran.
//
// Hard gates: the bundle id matches the installed app, the staged version is
// strictly newer, its minimum system version fits this system, its code
// signature is valid for every architecture, and source-side integrity
// (EdDSA signature, sha256 digest) is verified whenever the source offers
// one. Identity continuity then follows the installed app's signing form: a
// team id must stay the same, a notarized app must stay notarized, and an
// ad-hoc app (no team id) needs a verified source signature or the install
// is refused.
func Bundle(o BundleOptions) *Report {
	r := &Report{OK: true}
	add := func(name string, status Status, detail string) {
		if status == StatusFail {
			r.OK = false
		}
		r.Checks = append(r.Checks, Check{Name: name, Status: status, Detail: detail})
	}

	staged, ok := inspectBundle(o.StagedPath)
	if !ok {
		add("bundle_id", StatusFail, fmt.Sprintf("cannot read the bundle id of %s", o.StagedPath))
		return r
	}

	// 1. bundle id
	if staged.BundleID == o.Installed.BundleID {
		add("bundle_id", StatusPass, staged.BundleID)
	} else {
		add("bundle_id", StatusFail, fmt.Sprintf("staged %q, installed %q", staged.BundleID, o.Installed.BundleID))
	}

	// 2. the staged version must be strictly newer (no downgrades). Sparkle
	// compares CFBundleVersion when both builds exist and differ; many
	// Electron/Tauri/GitHub apps leave CFBundleVersion fixed (often "1") and
	// only bump CFBundleShortVersionString, so equal builds fall back to the
	// marketing version instead of rejecting every update.
	installedV, stagedV := comparableVersions(o.Installed, staged)
	switch {
	case installedV == "" || stagedV == "":
		add("version", StatusFail, fmt.Sprintf("missing version: installed %q, staged %q", installedV, stagedV))
	case version.IsNewer(stagedV, installedV):
		add("version", StatusPass, fmt.Sprintf("%s → %s", installedV, stagedV))
	default:
		add("version", StatusFail, fmt.Sprintf("staged %s is not newer than installed %s", stagedV, installedV))
	}
	// The feed's version should match the staged app's build or marketing
	// version. A mismatch is suspicious but not a gate: integrity is covered
	// by the signature.
	feedV := strings.TrimSpace(o.Candidate.Version)
	if feedV != "" && staged.BuildVersion != "" && feedV != staged.BuildVersion && feedV != staged.ShortVersion {
		add("feed_version", StatusWarn, fmt.Sprintf("update feed said %s, staged app is %s (%s)", feedV, staged.ShortVersion, staged.BuildVersion))
	}

	// 3. minimum system version
	switch {
	case o.OSVersion == "":
		add("min_os", StatusSkip, "running OS version unknown")
	case staged.MinOS == "":
		add("min_os", StatusPass, "staged app states no LSMinimumSystemVersion")
	case version.Compare(o.OSVersion, staged.MinOS) >= 0:
		add("min_os", StatusPass, fmt.Sprintf("staged requires %s, running %s", staged.MinOS, o.OSVersion))
	default:
		add("min_os", StatusFail, fmt.Sprintf("staged requires macOS %s, running %s", staged.MinOS, o.OSVersion))
	}

	// 4. code signature valid for every architecture
	if err := verifyCodesign(o.StagedPath); err != nil {
		add("code_signature", StatusFail, err.Error())
	} else {
		add("code_signature", StatusPass, "codesign --verify --deep --strict --all-architectures")
	}

	// 5a. Sparkle EdDSA signature (SUPublicEDKey). Only Sparkle feeds sign
	// updates this way: an app that publishes SUPublicEDKey may also be
	// updated through Homebrew or GitHub, where a sha256 digest is the
	// source-side integrity proof instead.
	sparkleSource := o.Candidate.Source == "" || o.Candidate.Source == model.SourceSparkle
	edOK := false
	switch {
	case o.Candidate.EdSignature == "" && !sparkleSource:
		add("ed_signature", StatusSkip, "update source is not Sparkle; no EdDSA signature required")
	case o.Installed.SparklePubKey != "" && o.Candidate.EdSignature == "":
		add("ed_signature", StatusFail, "the app publishes SUPublicEDKey but the update carries no edSignature")
	case o.Installed.SparklePubKey == "" && o.Candidate.EdSignature != "":
		add("ed_signature", StatusSkip, "the update carries an edSignature but the app publishes no SUPublicEDKey")
	case o.Installed.SparklePubKey == "":
		add("ed_signature", StatusSkip, "the app publishes no SUPublicEDKey")
	case o.ArchivePath == "":
		add("ed_signature", StatusFail, "the update carries an edSignature but the archive is not on disk")
	default:
		data, err := os.ReadFile(o.ArchivePath)
		if err != nil {
			add("ed_signature", StatusFail, "cannot read archive: "+err.Error())
			break
		}
		if err := VerifyEd25519(o.Installed.SparklePubKey, o.Candidate.EdSignature, data); err != nil {
			add("ed_signature", StatusFail, err.Error())
			break
		}
		edOK = true
		add("ed_signature", StatusPass, "EdDSA signature matches SUPublicEDKey")
	}

	// 5b. sha256 digest (GitHub releases, recipes)
	digestOK := false
	switch want := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(o.Candidate.SHA256), "sha256:")); {
	case want == "":
		add("digest", StatusSkip, "the update source gives no sha256 digest")
	case o.ArchiveSHA256 == "":
		add("digest", StatusFail, "a digest is given but the archive was not hashed")
	case strings.ToLower(o.ArchiveSHA256) == want:
		digestOK = true
		add("digest", StatusPass, "sha256 "+want)
	default:
		add("digest", StatusFail, fmt.Sprintf("archive sha256 %s, update source says %s", o.ArchiveSHA256, want))
	}

	// 6. identity continuity, following the installed app's signing form
	if o.Installed.TeamID != "" {
		installedNotarized := notarized(o.Installed.Path)
		switch {
		case staged.TeamID != o.Installed.TeamID:
			add("identity", StatusFail, fmt.Sprintf("team id changed: installed %s, staged %s", o.Installed.TeamID, teamOrNone(staged.TeamID)))
		case installedNotarized && !notarized(o.StagedPath):
			add("identity", StatusFail, fmt.Sprintf("team id %s matches, but the installed app is notarized and the staged app is not", o.Installed.TeamID))
		case installedNotarized:
			add("identity", StatusPass, fmt.Sprintf("team id %s matches; both apps notarized", o.Installed.TeamID))
		default:
			add("identity", StatusPass, fmt.Sprintf("team id %s matches (notarization not required: the installed app is not notarized)", o.Installed.TeamID))
		}
	} else {
		// Ad-hoc or unsigned: there is no signing identity to continue, so
		// only a verified source signature can authorize the swap.
		switch {
		case edOK:
			add("identity", StatusPass, "ad-hoc app: EdDSA source signature verified")
		case digestOK:
			add("identity", StatusPass, "ad-hoc app: sha256 digest verified")
		case o.AllowUnverifiedIdentity:
			add("identity", StatusWarn, "ad-hoc app (no team id) without a verifiable source signature (EdDSA or sha256): allowed by explicit user confirmation")
		default:
			add("identity", StatusFail, adhocIdentityRefusal)
		}
	}

	return r
}

// AdHocIdentityRefusal reports whether the report's only failure is the
// identity gate refusing an ad-hoc app with no verifiable source signature.
// Only in that case may the caller ask the user whether to continue anyway;
// any other failed check keeps the report blocked.
func (r *Report) AdHocIdentityRefusal() bool {
	if r == nil || r.OK {
		return false
	}
	fails := 0
	refusal := false
	for _, c := range r.Checks {
		if c.Status != StatusFail {
			continue
		}
		fails++
		if c.Name == "identity" && c.Detail == adhocIdentityRefusal {
			refusal = true
		}
	}
	return fails == 1 && refusal
}

// comparableVersions returns the installed and staged strings to compare:
// the build version when both apps publish one and they differ, otherwise the
// marketing (short) version when both publish one, falling back to whichever
// field exists.
func comparableVersions(installed, staged model.InstalledApp) (string, string) {
	ib, sb := strings.TrimSpace(installed.BuildVersion), strings.TrimSpace(staged.BuildVersion)
	if ib != "" && sb != "" && ib != sb {
		return ib, sb
	}
	is, ss := strings.TrimSpace(installed.ShortVersion), strings.TrimSpace(staged.ShortVersion)
	if is != "" && ss != "" {
		return is, ss
	}
	return installedVersion(installed), installedVersion(staged)
}

// installedVersion is the fallback version when one side lacks a field: the
// build version when present, the marketing version otherwise.
func installedVersion(a model.InstalledApp) string {
	if a.BuildVersion != "" {
		return a.BuildVersion
	}
	return a.ShortVersion
}

func teamOrNone(teamID string) string {
	if teamID == "" {
		return "none (unsigned or ad-hoc)"
	}
	return teamID
}
