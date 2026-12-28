// SPDX-License-Identifier: GPL-3.0-or-later

package verify

import (
	"bytes"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
const adhocIdentityRefusal = "ad-hoc app (no team id) without a verifiable source signature (EdDSA, Ed25519 or digest): refusing automatic install"

// appImageIdentityRefusal is the Linux AppImage counterpart: no Apple
// signature exists, so a source digest or Ed25519 signature must authorize
// the swap (or the user must explicitly confirm it).
const appImageIdentityRefusal = "AppImage update has no verifiable source signature (Ed25519) or digest: refusing automatic install"

// exeIdentityRefusal is the Windows portable-EXE counterpart: Authenticode
// is checked separately, and a source digest or Ed25519 signature must
// authorize the swap unless the user explicitly confirms it.
const exeIdentityRefusal = "Windows EXE update has no verifiable source signature (Ed25519) or digest: refusing automatic install"

// installerIdentityRefusal is the MSI/NSIS counterpart: the installer package
// must be authorized by a source digest or Ed25519 signature, or explicitly
// confirmed by the user.
const installerIdentityRefusal = "Windows installer update has no verifiable source signature (Ed25519) or digest: refusing automatic install"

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

	appImage := o.Installed.Format == model.FormatAppImage || isAppImagePath(o.StagedPath)
	windowsInstaller := o.Installed.Format == model.FormatWin32 &&
		(o.Installed.InstallKind == model.InstallKindMSI || o.Installed.InstallKind == model.InstallKindNSIS)
	windowsExe := !appImage && !windowsInstaller && (o.Installed.Format == model.FormatExe || isExePath(o.StagedPath))
	singleFile := appImage || windowsExe || windowsInstaller
	var staged model.InstalledApp
	if singleFile {
		// A single-file AppImage / Windows EXE carries no Info.plist. Its
		// identity is the installed path and feed id, and its new version
		// comes from the feed that selected this asset.
		staged = o.Installed
		staged.ShortVersion = firstNonEmpty(o.Candidate.ShortVersion, o.Candidate.Version)
		staged.BuildVersion = ""
		add("bundle_id", StatusPass, o.Installed.BundleID)
	} else {
		var ok bool
		staged, ok = inspectBundle(o.StagedPath)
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
	if appImage {
		add("feed_version", StatusSkip, "AppImage version comes from the update feed")
	} else if windowsExe {
		add("feed_version", StatusSkip, "Windows EXE version comes from the update feed")
	} else if windowsInstaller {
		add("feed_version", StatusSkip, "Windows installer version comes from the update feed")
	} else if feedV != "" && staged.BuildVersion != "" && feedV != staged.BuildVersion && feedV != staged.ShortVersion {
		add("feed_version", StatusWarn, fmt.Sprintf("update feed said %s, staged app is %s (%s)", feedV, staged.ShortVersion, staged.BuildVersion))
	}

	// 3. minimum system version
	switch {
	case appImage:
		add("min_os", StatusSkip, "not applicable to Linux AppImage")
	case windowsExe:
		add("min_os", StatusSkip, "not applicable to Windows executable")
	case windowsInstaller:
		add("min_os", StatusSkip, "not applicable to Windows installer")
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
	if appImage {
		add("code_signature", StatusSkip, "AppImage files are not code-signed; source digest or Ed25519 signature covers integrity")
	} else if windowsExe || windowsInstaller {
		vc := authenticodeVerify(o.StagedPath)
		add("code_signature", vc.Status, vc.Detail)
	} else if err := verifyCodesign(o.StagedPath); err != nil {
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

	// 5b. archive digests: sha256 (GitHub / Homebrew / JSON) and sha512
	// (electron-updater latest-mac.yml, generic JSON). Verify whichever the
	// source provides; a mismatch is always fatal.
	digestOK := false
	sha256Want := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(o.Candidate.SHA256), "sha256:"))
	sha512Want := strings.TrimSpace(o.Candidate.SHA512)
	if sha256Want != "" {
		switch {
		case o.ArchiveSHA256 == "":
			add("digest", StatusFail, "a sha256 digest is given but the archive was not hashed")
		case strings.ToLower(o.ArchiveSHA256) == sha256Want:
			digestOK = true
			add("digest", StatusPass, "sha256 "+sha256Want)
		default:
			add("digest", StatusFail, fmt.Sprintf("archive sha256 %s, update source says %s", o.ArchiveSHA256, sha256Want))
		}
	}
	if sha512Want != "" {
		name := "digest_sha512"
		if sha256Want == "" {
			name = "digest"
		}
		want, err := decodeSHA512(sha512Want)
		if err != nil {
			add(name, StatusFail, "update source sha512: "+err.Error())
		} else if o.ArchivePath == "" {
			add(name, StatusFail, "a sha512 digest is given but the archive was not hashed")
		} else if got, err := fileSHA512(o.ArchivePath); err != nil {
			add(name, StatusFail, "cannot read archive for sha512: "+err.Error())
		} else if bytes.Equal(got, want) {
			digestOK = true
			add(name, StatusPass, "sha512 "+hex.EncodeToString(want))
		} else {
			add(name, StatusFail, fmt.Sprintf("archive sha512 %s, update source says %s", hex.EncodeToString(got), hex.EncodeToString(want)))
		}
	}
	if sha256Want == "" && sha512Want == "" {
		add("digest", StatusSkip, "the update source gives no sha256/sha512 digest")
	}

	// 5c. Tauri / generic JSON Ed25519 signature over the archive bytes,
	// verified when the recipe or override configures a trusted public key.
	sourceSigOK := false
	if o.Candidate.Source == model.SourceTauri || o.Candidate.Source == model.SourceJSON ||
		o.Candidate.Ed25519Signature != "" || o.Candidate.Ed25519PublicKey != "" {
		switch {
		case o.Candidate.Ed25519PublicKey == "":
			add("source_signature", StatusSkip, "no Ed25519 public key configured for this update source")
		case o.Candidate.Ed25519Signature == "":
			add("source_signature", StatusFail, "the update source publishes an Ed25519 public key but the update carries no signature")
		case o.ArchivePath == "":
			add("source_signature", StatusFail, "the update carries an Ed25519 signature but the archive is not on disk")
		default:
			data, err := os.ReadFile(o.ArchivePath)
			if err != nil {
				add("source_signature", StatusFail, "cannot read archive: "+err.Error())
				break
			}
			if err := VerifyEd25519(o.Candidate.Ed25519PublicKey, o.Candidate.Ed25519Signature, data); err != nil {
				add("source_signature", StatusFail, err.Error())
				break
			}
			sourceSigOK = true
			add("source_signature", StatusPass, "Ed25519 signature matches source public key")
		}
	}

	// 6. identity continuity, following the installed app's signing form
	if appImage {
		switch {
		case sourceSigOK:
			add("identity", StatusPass, "AppImage: Ed25519 source signature verified")
		case edOK:
			add("identity", StatusPass, "AppImage: EdDSA source signature verified")
		case digestOK:
			add("identity", StatusPass, "AppImage: source digest verified")
		case o.AllowUnverifiedIdentity:
			add("identity", StatusWarn, "AppImage update has no verifiable source signature (Ed25519) or digest: allowed by explicit user confirmation")
		default:
			add("identity", StatusFail, appImageIdentityRefusal)
		}
	} else if windowsExe || windowsInstaller {
		label := "Windows EXE"
		refusal := exeIdentityRefusal
		if windowsInstaller {
			label = "Windows installer"
			refusal = installerIdentityRefusal
		}
		switch {
		case sourceSigOK:
			add("identity", StatusPass, label+": Ed25519 source signature verified")
		case edOK:
			add("identity", StatusPass, label+": EdDSA source signature verified")
		case digestOK:
			add("identity", StatusPass, label+": source digest verified")
		case o.AllowUnverifiedIdentity:
			add("identity", StatusWarn, label+" update has no verifiable source signature (Ed25519) or digest: allowed by explicit user confirmation")
		default:
			add("identity", StatusFail, refusal)
		}
	} else if o.Installed.TeamID != "" {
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
		case sourceSigOK:
			add("identity", StatusPass, "ad-hoc app: Ed25519 source signature verified")
		case digestOK:
			add("identity", StatusPass, "ad-hoc app: source digest verified")
		case o.AllowUnverifiedIdentity:
			add("identity", StatusWarn, "ad-hoc app (no team id) without a verifiable source signature (EdDSA, Ed25519 or digest): allowed by explicit user confirmation")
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
		if c.Name == "identity" && (c.Detail == adhocIdentityRefusal || c.Detail == appImageIdentityRefusal || c.Detail == exeIdentityRefusal || c.Detail == installerIdentityRefusal) {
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

func isAppImagePath(p string) bool {
	return strings.EqualFold(filepath.Ext(p), ".AppImage")
}

func isExePath(p string) bool {
	return strings.EqualFold(filepath.Ext(p), ".exe")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func teamOrNone(teamID string) string {
	if teamID == "" {
		return "none (unsigned or ad-hoc)"
	}
	return teamID
}

func decodeSHA512(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	lower := strings.ToLower(s)
	for _, prefix := range []string{"sha512:", "sha512-"} {
		if strings.HasPrefix(lower, prefix) {
			s = s[len(prefix):]
			break
		}
	}
	if len(s) == 128 {
		if b, err := hex.DecodeString(s); err == nil {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil && len(b) == sha512.Size {
			return b, nil
		}
	}
	return nil, fmt.Errorf("want hex or base64 sha512 digest")
}

func fileSHA512(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha512.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}
