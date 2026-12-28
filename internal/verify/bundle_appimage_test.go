// SPDX-License-Identifier: GPL-3.0-or-later

package verify

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gexiaosen/farrier/internal/model"
)

func appImageFixture(t *testing.T) (installed model.InstalledApp, staged, archive, sha string) {
	t.Helper()
	dir := t.TempDir()
	data := []byte("\x7fELF fake appimage payload v2")
	archive = filepath.Join(dir, "download")
	if err := os.WriteFile(archive, data, 0o644); err != nil {
		t.Fatal(err)
	}
	staged = filepath.Join(dir, "Demo-2.0.0.AppImage")
	if err := os.WriteFile(staged, data, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	sha = hex.EncodeToString(sum[:])
	installed = model.InstalledApp{
		BundleID: "demo", Name: "Demo", Path: filepath.Join(dir, "Demo-1.0.0.AppImage"),
		Format: model.FormatAppImage, ShortVersion: "1.0.0",
	}
	return installed, staged, archive, sha
}

func TestBundleAppImageDigestPass(t *testing.T) {
	installed, staged, archive, sha := appImageFixture(t)
	r := Bundle(BundleOptions{
		Installed: installed,
		Candidate: model.UpdateCandidate{
			Source: model.SourceGitHub, Version: "2.0.0", ShortVersion: "2.0.0",
			DownloadURL: "https://example.com/Demo.AppImage", SHA256: "sha256:" + sha,
		},
		StagedPath: staged, ArchivePath: archive, ArchiveSHA256: sha, OSVersion: "24.10",
	})
	if !r.OK {
		t.Fatalf("AppImage with verified digest should pass: %+v", r.Checks)
	}
	wantStatus(t, r, "version", StatusPass)
	wantStatus(t, r, "code_signature", StatusSkip)
	wantStatus(t, r, "min_os", StatusSkip)
	wantStatus(t, r, "digest", StatusPass)
	if c := checkOf(t, r, "identity"); c.Status != StatusPass || !strings.Contains(c.Detail, "digest") {
		t.Errorf("identity = %+v, want digest pass", c)
	}
}

func TestBundleAppImageIdentityRefusalAndOverride(t *testing.T) {
	installed, staged, archive, _ := appImageFixture(t)
	cand := model.UpdateCandidate{
		Source: model.SourceGitHub, Version: "2.0.0", ShortVersion: "2.0.0",
		DownloadURL: "https://example.com/Demo.AppImage",
	}
	r := Bundle(BundleOptions{Installed: installed, Candidate: cand, StagedPath: staged, ArchivePath: archive, OSVersion: "24.10"})
	if r.OK {
		t.Fatalf("AppImage without signature or digest should be refused")
	}
	if !r.AdHocIdentityRefusal() {
		t.Errorf("identity-only refusal should be overridable: %+v", r.Checks)
	}
	if c := checkOf(t, r, "identity"); c.Status != StatusFail || c.Detail != appImageIdentityRefusal {
		t.Errorf("identity = %+v, want appImageIdentityRefusal", c)
	}

	r = Bundle(BundleOptions{
		Installed: installed, Candidate: cand, StagedPath: staged, ArchivePath: archive,
		OSVersion: "24.10", AllowUnverifiedIdentity: true,
	})
	if !r.OK {
		t.Fatalf("explicit confirmation should allow AppImage without digest: %+v", r.Checks)
	}
	wantStatus(t, r, "identity", StatusWarn)
}

func TestBundleAppImageRejectsDowngrade(t *testing.T) {
	installed, staged, archive, sha := appImageFixture(t)
	r := Bundle(BundleOptions{
		Installed: installed,
		Candidate: model.UpdateCandidate{
			Source: model.SourceGitHub, Version: "0.9.0", ShortVersion: "0.9.0",
			DownloadURL: "https://example.com/Demo.AppImage", SHA256: "sha256:" + sha,
		},
		StagedPath: staged, ArchivePath: archive, ArchiveSHA256: sha, OSVersion: "24.10",
	})
	if r.OK {
		t.Fatalf("AppImage downgrade must be rejected")
	}
	wantStatus(t, r, "version", StatusFail)
	if r.AdHocIdentityRefusal() {
		t.Errorf("version failure must not be offered as an overridable identity refusal")
	}
}
