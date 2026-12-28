// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package verify

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"os"
	"strings"
	"testing"

	"github.com/gexiaosen/farrier/internal/model"
)

func TestBundleSHA512Digest(t *testing.T) {
	t.Run("base64 sha512 passes and satisfies ad-hoc identity", func(t *testing.T) {
		staged, archive, _ := newStaged(t)
		data, err := os.ReadFile(archive)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha512.Sum512(data)
		r := Bundle(BundleOptions{
			Installed: installedDemo(),
			Candidate: model.UpdateCandidate{
				Version: "20", Source: model.SourceElectron,
				SHA512: base64.StdEncoding.EncodeToString(sum[:]),
			},
			StagedPath: staged, ArchivePath: archive, OSVersion: "27.4",
		})
		if !r.OK {
			t.Fatalf("report not OK: %+v", r.Checks)
		}
		wantStatus(t, r, "digest", StatusPass)
		if c := wantStatus(t, r, "identity", StatusPass); !strings.Contains(c.Detail, "digest") {
			t.Errorf("identity detail = %q", c.Detail)
		}
	})

	t.Run("wrong sha512 fails even when identity confirmation is allowed", func(t *testing.T) {
		staged, archive, _ := newStaged(t)
		r := Bundle(BundleOptions{
			Installed: installedDemo(),
			Candidate: model.UpdateCandidate{
				Version: "20", Source: model.SourceElectron,
				SHA512: base64.StdEncoding.EncodeToString(make([]byte, sha512.Size)),
			},
			StagedPath: staged, ArchivePath: archive, OSVersion: "27.4",
			AllowUnverifiedIdentity: true,
		})
		if r.OK {
			t.Fatal("wrong sha512 accepted")
		}
		wantStatus(t, r, "digest", StatusFail)
	})

	t.Run("tampered archive fails sha512", func(t *testing.T) {
		staged, archive, _ := newStaged(t)
		data, _ := os.ReadFile(archive)
		sum := sha512.Sum512(data)
		if err := os.WriteFile(archive, append(data, '!'), 0o644); err != nil {
			t.Fatal(err)
		}
		r := Bundle(BundleOptions{
			Installed: installedDemo(),
			Candidate: model.UpdateCandidate{
				Version: "20", Source: model.SourceElectron,
				SHA512: base64.StdEncoding.EncodeToString(sum[:]),
			},
			StagedPath: staged, ArchivePath: archive, OSVersion: "27.4",
			AllowUnverifiedIdentity: true,
		})
		if r.OK {
			t.Fatal("tampered archive accepted")
		}
		wantStatus(t, r, "digest", StatusFail)
	})
}

func TestBundleSourceEd25519Signature(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	t.Run("valid source signature passes for an ad-hoc app", func(t *testing.T) {
		staged, archive, _ := newStaged(t)
		data, _ := os.ReadFile(archive)
		sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, data))
		r := Bundle(BundleOptions{
			Installed: installedDemo(),
			Candidate: model.UpdateCandidate{
				Version: "20", Source: model.SourceTauri,
				Ed25519Signature: sig, Ed25519PublicKey: pubB64,
			},
			StagedPath: staged, ArchivePath: archive, OSVersion: "27.4",
		})
		if !r.OK {
			t.Fatalf("report not OK: %+v", r.Checks)
		}
		wantStatus(t, r, "source_signature", StatusPass)
		if c := wantStatus(t, r, "identity", StatusPass); !strings.Contains(c.Detail, "Ed25519") {
			t.Errorf("identity detail = %q", c.Detail)
		}
	})

	t.Run("wrong signature fails", func(t *testing.T) {
		staged, archive, _ := newStaged(t)
		r := Bundle(BundleOptions{
			Installed: installedDemo(),
			Candidate: model.UpdateCandidate{
				Version: "20", Source: model.SourceJSON,
				Ed25519Signature: base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize)),
				Ed25519PublicKey: pubB64,
			},
			StagedPath: staged, ArchivePath: archive, OSVersion: "27.4",
			AllowUnverifiedIdentity: true,
		})
		if r.OK {
			t.Fatal("bad signature accepted")
		}
		wantStatus(t, r, "source_signature", StatusFail)
	})

	t.Run("key configured but signature missing fails", func(t *testing.T) {
		staged, archive, _ := newStaged(t)
		r := Bundle(BundleOptions{
			Installed: installedDemo(),
			Candidate: model.UpdateCandidate{
				Version: "20", Source: model.SourceTauri, Ed25519PublicKey: pubB64,
			},
			StagedPath: staged, ArchivePath: archive, OSVersion: "27.4",
		})
		if r.OK {
			t.Fatal("missing signature accepted with a configured key")
		}
		wantStatus(t, r, "source_signature", StatusFail)
	})

	t.Run("no key configured skips signature and still requires identity", func(t *testing.T) {
		staged, archive, _ := newStaged(t)
		r := Bundle(BundleOptions{
			Installed:  installedDemo(),
			Candidate:  model.UpdateCandidate{Version: "20", Source: model.SourceTauri},
			StagedPath: staged, ArchivePath: archive, OSVersion: "27.4",
		})
		if r.OK {
			t.Fatal("ad-hoc app without digest or signature accepted")
		}
		wantStatus(t, r, "source_signature", StatusSkip)
		wantStatus(t, r, "identity", StatusFail)
	})
}
