// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package verify

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/scan"
)

// makeAppBundle builds a minimal app bundle (a real Mach-O executable so
// codesign has something to seal). The bundle is unsigned until signAdhoc.
func makeAppBundle(t *testing.T, dir, name, bundleID, shortVer, buildVer, minOS string) string {
	t.Helper()
	app := filepath.Join(dir, name+".app")
	contents := filepath.Join(app, "Contents")
	if err := os.MkdirAll(filepath.Join(contents, "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	exe, err := os.ReadFile("/bin/echo")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contents, "MacOS", name), exe, 0o755); err != nil {
		t.Fatal(err)
	}
	minOSKey := ""
	if minOS != "" {
		minOSKey = "\n\t<key>LSMinimumSystemVersion</key><string>" + minOS + "</string>"
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
	<key>CFBundleIdentifier</key><string>` + bundleID + `</string>
	<key>CFBundleName</key><string>` + name + `</string>
	<key>CFBundleExecutable</key><string>` + name + `</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleShortVersionString</key><string>` + shortVer + `</string>
	<key>CFBundleVersion</key><string>` + buildVer + `</string>` + minOSKey + `
</dict></plist>`
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	return app
}

func signAdhoc(t *testing.T, app string) {
	t.Helper()
	if out, err := exec.Command("codesign", "--force", "--sign", "-", app).CombinedOutput(); err != nil {
		t.Fatalf("codesign --sign -: %v: %s", err, out)
	}
}

// newStaged returns an ad-hoc signed Demo 2.0 (build 20) bundle and a fake
// archive with its sha256.
func newStaged(t *testing.T) (stagedPath, archivePath, archiveSHA string) {
	t.Helper()
	stagedPath = makeAppBundle(t, t.TempDir(), "Demo", "com.example.demo", "2.0", "20", "13.0")
	signAdhoc(t, stagedPath)
	data := []byte("pretend this is the downloaded archive")
	archivePath = filepath.Join(t.TempDir(), "Demo-2.0.zip")
	if err := os.WriteFile(archivePath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return stagedPath, archivePath, hex.EncodeToString(sum[:])
}

func installedDemo() model.InstalledApp {
	return model.InstalledApp{
		BundleID: "com.example.demo", Name: "Demo", Path: "/Applications/Demo.app",
		ShortVersion: "1.0", BuildVersion: "10",
	}
}

func checkOf(t *testing.T, r *Report, name string) Check {
	t.Helper()
	for _, c := range r.Checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no %q check in report: %+v", name, r.Checks)
	return Check{}
}

func wantStatus(t *testing.T, r *Report, name string, want Status) Check {
	t.Helper()
	c := checkOf(t, r, name)
	if c.Status != want {
		t.Errorf("%s = %s (%s), want %s", name, c.Status, c.Detail, want)
	}
	return c
}

func swapInspect(t *testing.T, f func(string) (model.InstalledApp, bool)) {
	t.Helper()
	old := inspectBundle
	inspectBundle = f
	t.Cleanup(func() { inspectBundle = old })
}

func swapNotarized(t *testing.T, f func(string) bool) {
	t.Helper()
	old := notarized
	notarized = f
	t.Cleanup(func() { notarized = old })
}

// The happy path for an ad-hoc app whose archive digest is given by the
// source (the Selected case: no team id, verified source signature).
func TestBundlePassesAdhocWithDigest(t *testing.T) {
	staged, archive, sha := newStaged(t)
	r := Bundle(BundleOptions{
		Installed:  installedDemo(),
		Candidate:  model.UpdateCandidate{Version: "20", ShortVersion: "2.0", SHA256: "sha256:" + sha},
		StagedPath: staged, ArchivePath: archive, ArchiveSHA256: sha, OSVersion: "27.4",
	})
	if !r.OK {
		t.Fatalf("report not OK: %+v", r.Checks)
	}
	for name, want := range map[string]Status{
		"bundle_id": StatusPass, "version": StatusPass, "min_os": StatusPass,
		"code_signature": StatusPass, "ed_signature": StatusSkip, "digest": StatusPass, "identity": StatusPass,
	} {
		wantStatus(t, r, name, want)
	}
	if c := checkOf(t, r, "version"); c.Detail != "10 → 20" {
		t.Errorf("version detail = %q", c.Detail)
	}
}

func TestBundleRefusesAdhocWithoutSourceSignature(t *testing.T) {
	staged, _, _ := newStaged(t)
	r := Bundle(BundleOptions{
		Installed:  installedDemo(),
		Candidate:  model.UpdateCandidate{Version: "20", ShortVersion: "2.0"},
		StagedPath: staged, OSVersion: "27.4",
	})
	if r.OK {
		t.Fatal("ad-hoc app without EdDSA or digest was accepted")
	}
	c := wantStatus(t, r, "identity", StatusFail)
	if !strings.Contains(c.Detail, "ad-hoc") || !strings.Contains(c.Detail, "refusing") {
		t.Errorf("identity detail = %q", c.Detail)
	}
}

func TestBundleAllowsConfirmedAdhocWithoutSourceSignature(t *testing.T) {
	staged, _, _ := newStaged(t)
	r := Bundle(BundleOptions{
		Installed:  installedDemo(),
		Candidate:  model.UpdateCandidate{Version: "20", ShortVersion: "2.0"},
		StagedPath: staged, OSVersion: "27.4",
	})
	if !r.AdHocIdentityRefusal() {
		t.Fatalf("plain ad-hoc refusal should be overridable: %+v", r.Checks)
	}

	allowed := Bundle(BundleOptions{
		Installed:  installedDemo(),
		Candidate:  model.UpdateCandidate{Version: "20", ShortVersion: "2.0"},
		StagedPath: staged, OSVersion: "27.4",
		AllowUnverifiedIdentity: true,
	})
	if !allowed.OK {
		t.Fatalf("confirmed ad-hoc install should pass with a warning: %+v", allowed.Checks)
	}
	c := wantStatus(t, allowed, "identity", StatusWarn)
	if !strings.Contains(c.Detail, "explicit user confirmation") {
		t.Errorf("identity detail = %q", c.Detail)
	}
	if allowed.AdHocIdentityRefusal() {
		t.Error("a passing report must not offer the override")
	}
}

func TestBundleOverrideDoesNotBypassOtherFailures(t *testing.T) {
	staged, archive, sha := newStaged(t)
	r := Bundle(BundleOptions{
		Installed:  installedDemo(),
		Candidate:  model.UpdateCandidate{Version: "20", SHA256: strings.Repeat("0", 64)},
		StagedPath: staged, ArchivePath: archive, ArchiveSHA256: sha, OSVersion: "27.4",
		AllowUnverifiedIdentity: true,
	})
	if r.OK {
		t.Fatal("digest mismatch must stay fatal even with AllowUnverifiedIdentity")
	}
	wantStatus(t, r, "digest", StatusFail)
	if r.AdHocIdentityRefusal() {
		t.Error("reports with other failures must not offer the identity override")
	}
}

func TestBundleRefusesDigestMismatch(t *testing.T) {
	staged, archive, sha := newStaged(t)
	r := Bundle(BundleOptions{
		Installed:  installedDemo(),
		Candidate:  model.UpdateCandidate{Version: "20", SHA256: strings.Repeat("0", 64)},
		StagedPath: staged, ArchivePath: archive, ArchiveSHA256: sha, OSVersion: "27.4",
	})
	if r.OK {
		t.Fatal("digest mismatch was accepted")
	}
	wantStatus(t, r, "digest", StatusFail)
	wantStatus(t, r, "identity", StatusFail)
}

// A bundle modified after signing fails the code signature gate.
func TestBundleRejectsTamperedBundle(t *testing.T) {
	staged, archive, sha := newStaged(t)
	res := filepath.Join(staged, "Contents", "Resources")
	if err := os.MkdirAll(res, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(res, "evil.txt"), []byte("smuggled in"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := Bundle(BundleOptions{
		Installed:  installedDemo(),
		Candidate:  model.UpdateCandidate{Version: "20", SHA256: sha},
		StagedPath: staged, ArchivePath: archive, ArchiveSHA256: sha, OSVersion: "27.4",
	})
	if r.OK {
		t.Fatal("tampered bundle was accepted")
	}
	wantStatus(t, r, "code_signature", StatusFail)
}

func TestBundleRejectsUnsignedBundle(t *testing.T) {
	staged := makeAppBundle(t, t.TempDir(), "Demo", "com.example.demo", "2.0", "20", "13.0") // not signed
	r := Bundle(BundleOptions{
		Installed:  installedDemo(),
		Candidate:  model.UpdateCandidate{Version: "20"},
		StagedPath: staged, OSVersion: "27.4",
	})
	if r.OK {
		t.Fatal("unsigned bundle was accepted")
	}
	wantStatus(t, r, "code_signature", StatusFail)
}

func TestBundleRejectsWrongBundleID(t *testing.T) {
	staged := makeAppBundle(t, t.TempDir(), "Demo", "com.evil.demo", "2.0", "20", "13.0")
	signAdhoc(t, staged)
	r := Bundle(BundleOptions{
		Installed:  installedDemo(),
		Candidate:  model.UpdateCandidate{Version: "20"},
		StagedPath: staged, OSVersion: "27.4",
	})
	if r.OK {
		t.Fatal("bundle id mismatch was accepted")
	}
	wantStatus(t, r, "bundle_id", StatusFail)
}

func TestBundleRejectsDowngrade(t *testing.T) {
	for _, build := range []string{"10", "9"} { // equal and older
		t.Run("staged build "+build, func(t *testing.T) {
			staged := makeAppBundle(t, t.TempDir(), "Demo", "com.example.demo", "1.0", build, "13.0")
			signAdhoc(t, staged)
			r := Bundle(BundleOptions{
				Installed:  installedDemo(),
				Candidate:  model.UpdateCandidate{Version: build},
				StagedPath: staged, OSVersion: "27.4",
			})
			if r.OK {
				t.Fatalf("staged build %s over installed build 10 was accepted", build)
			}
			if c := wantStatus(t, r, "version", StatusFail); !strings.Contains(c.Detail, "not newer") {
				t.Errorf("version detail = %q", c.Detail)
			}
		})
	}
}

func TestBundleAcceptsFixedBuildWithNewerShortVersion(t *testing.T) {
	// PasteMemo and several GitHub apps keep CFBundleVersion at "1" and
	// only bump CFBundleShortVersionString.
	installed := installedDemo()
	installed.ShortVersion = "1.20.2"
	installed.BuildVersion = "1"
	staged, archive, sha := newStaged(t)
	// newStaged builds 2.0 (build 20); remake with build 1 and 1.21.0.
	staged = makeAppBundle(t, t.TempDir(), "Demo", "com.example.demo", "1.21.0", "1", "13.0")
	signAdhoc(t, staged)
	r := Bundle(BundleOptions{
		Installed:  installed,
		Candidate:  model.UpdateCandidate{Version: "1.21.0", ShortVersion: "1.21.0", SHA256: "sha256:" + sha},
		StagedPath: staged, ArchivePath: archive, ArchiveSHA256: sha, OSVersion: "27.4",
	})
	if !r.OK {
		t.Fatalf("fixed build number with newer short version rejected: %+v", r.Checks)
	}
	if c := wantStatus(t, r, "version", StatusPass); c.Detail != "1.20.2 → 1.21.0" {
		t.Errorf("version detail = %q", c.Detail)
	}
	for _, c := range r.Checks {
		if c.Name == "feed_version" {
			t.Errorf("feed_version should not warn when feed matches short version: %+v", c)
		}
	}
}

func TestBundleRejectsFixedBuildWithOlderShortVersion(t *testing.T) {
	installed := installedDemo()
	installed.ShortVersion = "1.20.2"
	installed.BuildVersion = "1"
	staged := makeAppBundle(t, t.TempDir(), "Demo", "com.example.demo", "1.20.1", "1", "13.0")
	signAdhoc(t, staged)
	r := Bundle(BundleOptions{
		Installed:  installed,
		Candidate:  model.UpdateCandidate{Version: "1.20.1", ShortVersion: "1.20.1"},
		StagedPath: staged, OSVersion: "27.4",
		AllowUnverifiedIdentity: true,
	})
	if r.OK {
		t.Fatal("older short version with unchanged build was accepted")
	}
	wantStatus(t, r, "version", StatusFail)
}

func TestBundleRejectsIncompatibleSystem(t *testing.T) {
	staged := makeAppBundle(t, t.TempDir(), "Demo", "com.example.demo", "2.0", "20", "99.0")
	signAdhoc(t, staged)
	r := Bundle(BundleOptions{
		Installed:  installedDemo(),
		Candidate:  model.UpdateCandidate{Version: "20"},
		StagedPath: staged, OSVersion: "27.4",
	})
	if r.OK {
		t.Fatal("app requiring macOS 99.0 was accepted on 27.4")
	}
	if c := wantStatus(t, r, "min_os", StatusFail); !strings.Contains(c.Detail, "99.0") {
		t.Errorf("min_os detail = %q", c.Detail)
	}
}

func TestBundleEdDSA(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	t.Run("valid signature passes, even for an ad-hoc app", func(t *testing.T) {
		staged, archive, _ := newStaged(t)
		data, err := os.ReadFile(archive)
		if err != nil {
			t.Fatal(err)
		}
		sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, data))
		installed := installedDemo()
		installed.SparklePubKey = pubB64
		r := Bundle(BundleOptions{
			Installed:  installed,
			Candidate:  model.UpdateCandidate{Version: "20", EdSignature: sig},
			StagedPath: staged, ArchivePath: archive, OSVersion: "27.4",
		})
		if !r.OK {
			t.Fatalf("report not OK: %+v", r.Checks)
		}
		wantStatus(t, r, "ed_signature", StatusPass)
		wantStatus(t, r, "digest", StatusSkip)
		if c := wantStatus(t, r, "identity", StatusPass); !strings.Contains(c.Detail, "EdDSA") {
			t.Errorf("identity detail = %q", c.Detail)
		}
	})

	t.Run("archive replaced after signing fails", func(t *testing.T) {
		staged, archive, _ := newStaged(t)
		data, _ := os.ReadFile(archive)
		sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, data))
		if err := os.WriteFile(archive, append(data, '!'), 0o644); err != nil {
			t.Fatal(err)
		}
		installed := installedDemo()
		installed.SparklePubKey = pubB64
		r := Bundle(BundleOptions{
			Installed:  installed,
			Candidate:  model.UpdateCandidate{Version: "20", EdSignature: sig},
			StagedPath: staged, ArchivePath: archive, OSVersion: "27.4",
		})
		if r.OK {
			t.Fatal("archive changed after signing was accepted")
		}
		wantStatus(t, r, "ed_signature", StatusFail)
		wantStatus(t, r, "identity", StatusFail) // ad-hoc app lost its only source signature
	})

	t.Run("public key published but no signature given", func(t *testing.T) {
		staged, archive, _ := newStaged(t)
		installed := installedDemo()
		installed.SparklePubKey = pubB64
		r := Bundle(BundleOptions{
			Installed:  installed,
			Candidate:  model.UpdateCandidate{Version: "20"},
			StagedPath: staged, ArchivePath: archive, OSVersion: "27.4",
		})
		if r.OK {
			t.Fatal("missing EdDSA signature was accepted although SUPublicEDKey is published")
		}
		wantStatus(t, r, "ed_signature", StatusFail)
	})
}

func TestBundleNonSparkleSourceIgnoresSparkleKey(t *testing.T) {
	// OrbStack / WeChat publish SUPublicEDKey for their Sparkle feed, but
	// their Homebrew Cask updates are authenticated by the cask sha256.
	// A missing EdDSA signature must not reject that update.
	staged, archive, sha := newStaged(t)
	installed := installedDemo()
	installed.SparklePubKey = "cHVibGljIGtleQ=="
	r := Bundle(BundleOptions{
		Installed: installed,
		Candidate: model.UpdateCandidate{
			Version: "20", Source: model.SourceHomebrew, SHA256: sha,
		},
		StagedPath: staged, ArchivePath: archive, ArchiveSHA256: sha, OSVersion: "27.4",
	})
	if !r.OK {
		t.Fatalf("homebrew update with digest rejected: %+v", r.Checks)
	}
	wantStatus(t, r, "ed_signature", StatusSkip)
	wantStatus(t, r, "digest", StatusPass)
}

func TestBundleFeedVersionMismatchWarns(t *testing.T) {
	staged, archive, sha := newStaged(t)
	r := Bundle(BundleOptions{
		Installed:  installedDemo(),
		Candidate:  model.UpdateCandidate{Version: "21", SHA256: sha}, // feed said 21, bundle is 20
		StagedPath: staged, ArchivePath: archive, ArchiveSHA256: sha, OSVersion: "27.4",
	})
	if !r.OK {
		t.Fatalf("a feed version mismatch must not block: %+v", r.Checks)
	}
	wantStatus(t, r, "feed_version", StatusWarn)
}

func TestBundleTeamIdentity(t *testing.T) {
	staged, archive, sha := newStaged(t)
	installed := installedDemo()
	installed.TeamID = "TEAM1"
	cand := model.UpdateCandidate{Version: "20", SHA256: sha}
	base := BundleOptions{
		Installed: installed, Candidate: cand,
		StagedPath: staged, ArchivePath: archive, ArchiveSHA256: sha, OSVersion: "27.4",
	}

	inspectWithTeam := func(team string) func(string) (model.InstalledApp, bool) {
		return func(path string) (model.InstalledApp, bool) {
			app, ok := scan.InspectBundle(path)
			if ok {
				app.TeamID = team
			}
			return app, ok
		}
	}

	t.Run("team id changed", func(t *testing.T) {
		swapInspect(t, inspectWithTeam("TEAM2"))
		r := Bundle(base)
		c := wantStatus(t, r, "identity", StatusFail)
		if !strings.Contains(c.Detail, "team id changed") || r.OK {
			t.Errorf("identity = %+v, OK = %v", c, r.OK)
		}
	})

	t.Run("same team id, not notarized", func(t *testing.T) {
		swapInspect(t, inspectWithTeam("TEAM1"))
		swapNotarized(t, func(string) bool { return false })
		r := Bundle(base)
		if !r.OK {
			t.Fatalf("report not OK: %+v", r.Checks)
		}
		if c := wantStatus(t, r, "identity", StatusPass); !strings.Contains(c.Detail, "notarization not required") {
			t.Errorf("identity detail = %q", c.Detail)
		}
	})

	t.Run("installed notarized, staged not", func(t *testing.T) {
		swapInspect(t, inspectWithTeam("TEAM1"))
		swapNotarized(t, func(path string) bool { return path == installed.Path })
		r := Bundle(base)
		wantStatus(t, r, "identity", StatusFail)
		if r.OK {
			t.Error("notarized app replaced by an unnotarized one was accepted")
		}
	})

	t.Run("both notarized", func(t *testing.T) {
		swapInspect(t, inspectWithTeam("TEAM1"))
		swapNotarized(t, func(string) bool { return true })
		r := Bundle(base)
		if !r.OK {
			t.Fatalf("report not OK: %+v", r.Checks)
		}
		if c := wantStatus(t, r, "identity", StatusPass); !strings.Contains(c.Detail, "both apps notarized") {
			t.Errorf("identity detail = %q", c.Detail)
		}
	})
}
