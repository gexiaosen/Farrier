// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gexiaosen/farrier/internal/download"
	"github.com/gexiaosen/farrier/internal/model"
)

func makeApp(t *testing.T, dir, name, bundleID, shortVer, buildVer string) string {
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
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
	<key>CFBundleIdentifier</key><string>` + bundleID + `</string>
	<key>CFBundleName</key><string>` + name + `</string>
	<key>CFBundleExecutable</key><string>` + name + `</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleShortVersionString</key><string>` + shortVer + `</string>
	<key>CFBundleVersion</key><string>` + buildVer + `</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	return app
}

func run(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v: %s", name, args, err, out)
	}
}

func TestPrepare(t *testing.T) {
	// A signed new-version app bundle, zipped like an update archive.
	src := t.TempDir()
	app := makeApp(t, src, "Demo", "com.example.demo", "2.0", "20")
	run(t, "codesign", "--force", "--sign", "-", app)
	zipPath := filepath.Join(t.TempDir(), "Demo-2.0.zip")
	run(t, "ditto", "-c", "-k", "--keepParent", app, zipPath)
	zipData, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(zipData)
	sha := hex.EncodeToString(sum[:])

	plain := filepath.Join(t.TempDir(), "Plain.zip")
	plainDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(plainDir, "readme.txt"), []byte("no app"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, "ditto", "-c", "-k", plainDir, plain)
	plainData, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Demo-2.0.zip":
			w.Write(zipData)
		case "/Plain.zip":
			w.Write(plainData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	client := download.NewHTTPClient()
	client.Transport = ts.Client().Transport

	installed := model.InstalledApp{
		BundleID: "com.example.demo", Name: "Demo", Path: "/Applications/Demo.app",
		ShortVersion: "1.0", BuildVersion: "10",
	}
	cand := model.UpdateCandidate{
		App: installed, Version: "20", ShortVersion: "2.0",
		DownloadURL: ts.URL + "/Demo-2.0.zip", SHA256: "sha256:" + sha,
		Source: model.SourceGitHub,
	}
	cacheRoot := t.TempDir()
	opts := Options{Dir: cacheRoot, OSVersion: "27.4", Client: client, Download: download.Options{Retries: -1}}

	p, err := Prepare(context.Background(), installed, cand, opts)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if !p.Report.OK {
		t.Fatalf("report not OK: %+v", p.Report.Checks)
	}
	if p.ArchiveSHA256 != sha || p.ArchiveSize != int64(len(zipData)) {
		t.Errorf("archive = %s (%d bytes), want %s (%d bytes)", p.ArchiveSHA256, p.ArchiveSize, sha, len(zipData))
	}
	if filepath.Base(p.StagedPath) != "Demo.app" {
		t.Errorf("staged path = %q", p.StagedPath)
	}
	if _, err := os.Stat(filepath.Join(p.StagedPath, "Contents", "Info.plist")); err != nil {
		t.Errorf("staged app is incomplete: %v", err)
	}
	// Cleanup drops both the download folder and the staging folder.
	p.Cleanup()
	for _, sub := range []string{filepath.Join("downloads", "com.example.demo"), filepath.Join("staging", "com.example.demo")} {
		if _, err := os.Stat(filepath.Join(cacheRoot, sub)); !os.IsNotExist(err) {
			t.Errorf("%s still present after Cleanup: %v", sub, err)
		}
	}

	// Wrong digest: verification fails, the report still comes back.
	bad := cand
	bad.SHA256 = "sha256:" + strings.Repeat("0", 64)
	p, err = Prepare(context.Background(), installed, bad, opts)
	if !errors.Is(err, ErrVerificationFailed) {
		t.Fatalf("wrong digest: err = %v, want ErrVerificationFailed", err)
	}
	if p == nil || p.Report.OK {
		t.Fatalf("wrong digest: prepared = %+v", p)
	}

	// Archive without an app: nothing gets staged.
	noApp := cand
	noApp.DownloadURL = ts.URL + "/Plain.zip"
	noApp.SHA256 = ""
	if p, err := Prepare(context.Background(), installed, noApp, opts); err == nil || p != nil {
		t.Errorf("zip without an app: prepared = %+v, err = %v", p, err)
	}
	for _, sub := range []string{filepath.Join("downloads", "com.example.demo"), filepath.Join("staging", "com.example.demo")} {
		if _, err := os.Stat(filepath.Join(cacheRoot, sub)); !os.IsNotExist(err) {
			t.Errorf("%s left behind after a failed unpack: %v", sub, err)
		}
	}

	// HTTP download URL: refused.
	insecure := cand
	insecure.DownloadURL = "http://example.com/Demo.zip"
	if _, err := Prepare(context.Background(), installed, insecure, opts); !errors.Is(err, download.ErrInsecureURL) {
		t.Errorf("http URL: err = %v, want download.ErrInsecureURL", err)
	}
}
