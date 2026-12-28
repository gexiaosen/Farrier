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

func exeFixture(t *testing.T) (installed model.InstalledApp, staged, archive, sha string) {
	t.Helper()
	dir := t.TempDir()
	data := []byte("MZ\x90\x00 fake portable exe payload v2")
	archive = filepath.Join(dir, "download")
	if err := os.WriteFile(archive, data, 0o644); err != nil {
		t.Fatal(err)
	}
	staged = filepath.Join(dir, "Demo-2.0.0.exe")
	if err := os.WriteFile(staged, data, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	sha = hex.EncodeToString(sum[:])
	installed = model.InstalledApp{
		BundleID: "exe.demo", Name: "Demo", Path: filepath.Join(dir, "Demo-1.0.0.exe"),
		Format: model.FormatExe, ShortVersion: "1.0.0",
	}
	return installed, staged, archive, sha
}

func TestBundleExeDigestPass(t *testing.T) {
	installed, staged, archive, sha := exeFixture(t)
	r := Bundle(BundleOptions{
		Installed: installed,
		Candidate: model.UpdateCandidate{
			Source: model.SourceGitHub, Version: "2.0.0", ShortVersion: "2.0.0",
			DownloadURL: "https://example.com/Demo.exe", SHA256: "sha256:" + sha,
		},
		StagedPath: staged, ArchivePath: archive, ArchiveSHA256: sha, OSVersion: "11 (26100)",
	})
	if !r.OK {
		t.Fatalf("EXE with verified digest should pass: %+v", r.Checks)
	}
	wantStatus(t, r, "version", StatusPass)
	wantStatus(t, r, "min_os", StatusSkip)
	wantStatus(t, r, "digest", StatusPass)
	if c := checkOf(t, r, "identity"); c.Status != StatusPass || !strings.Contains(c.Detail, "digest") {
		t.Errorf("identity = %+v, want digest pass", c)
	}
	if c := checkOf(t, r, "code_signature"); c.Status == StatusFail {
		t.Errorf("fake test executable should not fail code_signature: %+v", c)
	}
}

func TestBundleExeIdentityRefusalAndOverride(t *testing.T) {
	installed, staged, archive, _ := exeFixture(t)
	cand := model.UpdateCandidate{
		Source: model.SourceGitHub, Version: "2.0.0", ShortVersion: "2.0.0",
		DownloadURL: "https://example.com/Demo.exe",
	}
	r := Bundle(BundleOptions{Installed: installed, Candidate: cand, StagedPath: staged, ArchivePath: archive})
	if r.OK {
		t.Fatalf("EXE without signature or digest should be refused")
	}
	if !r.AdHocIdentityRefusal() {
		t.Errorf("identity-only refusal should be overridable: %+v", r.Checks)
	}
	if c := checkOf(t, r, "identity"); c.Status != StatusFail || c.Detail != exeIdentityRefusal {
		t.Errorf("identity = %+v, want exeIdentityRefusal", c)
	}
	r = Bundle(BundleOptions{
		Installed: installed, Candidate: cand, StagedPath: staged, ArchivePath: archive,
		AllowUnverifiedIdentity: true,
	})
	if !r.OK {
		t.Fatalf("explicit confirmation should allow EXE without digest: %+v", r.Checks)
	}
	wantStatus(t, r, "identity", StatusWarn)
}

func TestBundleExeRejectsDowngrade(t *testing.T) {
	installed, staged, archive, sha := exeFixture(t)
	r := Bundle(BundleOptions{
		Installed: installed,
		Candidate: model.UpdateCandidate{
			Source: model.SourceGitHub, Version: "1.0.0", ShortVersion: "1.0.0",
			DownloadURL: "https://example.com/Demo.exe", SHA256: "sha256:" + sha,
		},
		StagedPath: staged, ArchivePath: archive, ArchiveSHA256: sha,
	})
	if r.OK {
		t.Fatalf("downgrade should fail")
	}
	wantStatus(t, r, "version", StatusFail)
}
