// SPDX-License-Identifier: GPL-3.0-or-later

// Package update prepares an update for installation: it downloads the
// archive, unpacks it into a staging directory and runs the verification
// chain. Installing the staged app is internal/install's job (M4).
package update

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/download"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/unpack"
	"github.com/gexiaosen/farrier/internal/verify"
)

// ErrVerificationFailed is returned (wrapped in nothing else) when the
// staged app did not pass the verification chain; the Prepared value
// carries the report.
var ErrVerificationFailed = errors.New("verification failed")

// Options controls Prepare.
type Options struct {
	Dir       string           // cache root; "" means config.CacheDir()
	OSVersion string           // for the min_os check; "" skips it
	Client    *http.Client     // nil means download.NewHTTPClient()
	Download  download.Options // retries, size limit, retry delay

	// AllowUnverifiedIdentity lets the ad-hoc identity refusal pass as a
	// warning after the user explicitly confirmed installing this update.
	AllowUnverifiedIdentity bool
}

// Prepared is an update that has been downloaded and unpacked. When
// Report.OK is true the staged app is ready to be installed.
type Prepared struct {
	Candidate     model.UpdateCandidate `json:"candidate"`
	ArchivePath   string                `json:"archive_path"`
	ArchiveSize   int64                 `json:"archive_size"`
	ArchiveSHA256 string                `json:"archive_sha256"`
	StagedPath    string                `json:"staged_path"` // the new .app
	Report        *verify.Report        `json:"report"`

	downloadDir string // per-app/per-version download folder
	stageDir    string // per-app/per-version staging folder
}

// Cleanup removes this preparation's download and staging folders, along
// with their per-app parent when it is left empty. It is safe to call on a
// failed Prepare result and more than once.
func (p *Prepared) Cleanup() {
	if p == nil {
		return
	}
	for _, dir := range []string{p.stageDir, p.downloadDir} {
		if dir == "" {
			continue
		}
		_ = os.RemoveAll(dir)
		_ = os.Remove(filepath.Dir(dir)) // per-app parent, only if empty
	}
}

// Reverify runs the verification chain again against the already unpacked
// staging copy. It is used when the user explicitly continues an ad-hoc app
// installation after the identity refusal, so the retained download does not
// need to be fetched a second time.
func (p *Prepared) Reverify(installed model.InstalledApp, osVersion string, allowUnverifiedIdentity bool) *verify.Report {
	if p == nil {
		return nil
	}
	p.Report = verify.Bundle(verify.BundleOptions{
		Installed:               installed,
		Candidate:               p.Candidate,
		StagedPath:              p.StagedPath,
		ArchivePath:             p.ArchivePath,
		ArchiveSHA256:           p.ArchiveSHA256,
		OSVersion:               osVersion,
		AllowUnverifiedIdentity: allowUnverifiedIdentity,
	})
	return p.Report
}

// Prepare downloads the candidate, unpacks it and runs the verification
// chain. The Prepared value is returned even when verification fails, so the
// caller can show the report; err is non-nil whenever anything went wrong.
func Prepare(ctx context.Context, app model.InstalledApp, cand model.UpdateCandidate, opts Options) (*Prepared, error) {
	root := opts.Dir
	if root == "" {
		root = config.CacheDir()
	}

	dlDir := filepath.Join(root, "downloads", safeName(app.BundleID), safeName(cand.Version))
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		return nil, fmt.Errorf("create download dir: %w", err)
	}
	// Keep a paused .part file (and its .meta) so this attempt resumes with
	// a Range request; clear anything else that a previous attempt left.
	if entries, rerr := os.ReadDir(dlDir); rerr == nil {
		for _, e := range entries {
			name := e.Name()
			if strings.HasSuffix(name, ".part") || strings.HasSuffix(name, ".part.meta") {
				continue
			}
			if rerr := os.RemoveAll(filepath.Join(dlDir, name)); rerr != nil {
				return nil, fmt.Errorf("clear download dir: %w", rerr)
			}
		}
	}
	res, err := download.File(ctx, opts.Client, cand.DownloadURL, dlDir, opts.Download)
	if err != nil {
		if errors.Is(err, download.ErrPaused) {
			// Paused: keep the partial download for the resume attempt.
			return nil, fmt.Errorf("download: %w", err)
		}
		_ = os.RemoveAll(dlDir)
		_ = os.Remove(filepath.Dir(dlDir))
		return nil, fmt.Errorf("download: %w", err)
	}

	stageDir := filepath.Join(root, "staging", safeName(app.BundleID), safeName(cand.Version))
	if err := os.RemoveAll(stageDir); err != nil {
		return nil, fmt.Errorf("clear staging dir: %w", err)
	}
	appPath, err := unpack.ExtractForApp(app, res.Path, stageDir)
	if err != nil {
		_ = os.RemoveAll(stageDir)
		_ = os.Remove(filepath.Dir(stageDir))
		_ = os.RemoveAll(dlDir)
		_ = os.Remove(filepath.Dir(dlDir))
		return nil, fmt.Errorf("unpack %s: %w", filepath.Base(res.Path), err)
	}

	p := &Prepared{
		Candidate:     cand,
		ArchivePath:   res.Path,
		ArchiveSize:   res.Size,
		ArchiveSHA256: res.SHA256,
		StagedPath:    appPath,
		downloadDir:   dlDir,
		stageDir:      stageDir,
	}
	p.Report = verify.Bundle(verify.BundleOptions{
		Installed:     app,
		Candidate:     cand,
		StagedPath:    appPath,
		ArchivePath:   res.Path,
		ArchiveSHA256: res.SHA256,
		OSVersion:     opts.OSVersion,

		AllowUnverifiedIdentity: opts.AllowUnverifiedIdentity,
	})
	if !p.Report.OK {
		return p, ErrVerificationFailed
	}
	return p, nil
}

// AppCacheDirs returns the per-app download and staging directories under
// root, used to clear one app's cached downloads when a paused update is
// cancelled.
func AppCacheDirs(root, bundleID string) (downloads, staging string) {
	key := safeName(bundleID)
	return filepath.Join(root, "downloads", key), filepath.Join(root, "staging", key)
}

// AppCacheVersionDirs returns the per-version download and staging folders.
func AppCacheVersionDirs(root, bundleID, version string) (downloads, staging string) {
	d, s := AppCacheDirs(root, bundleID)
	return filepath.Join(d, safeName(version)), filepath.Join(s, safeName(version))
}

// safeName turns a bundle id or version into one safe path component.
func safeName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || s == "." || s == ".." {
		return "_"
	}
	s = strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', 0:
			return '_'
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 80 {
		s = string(r[:80])
	}
	return s
}
