// SPDX-License-Identifier: GPL-3.0-or-later

// Package update prepares an update for installation: it downloads the
// archive, unpacks it into a staging directory and runs the verification
// chain. Installing the staged app is internal/install's job (M4).
//
// The work is split in two steps so a queue can download several apps at
// once and install them one at a time: Download fetches the archive,
// Verify unpacks and checks it. Prepare runs both in order.
package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

// Options controls Prepare, Download and Verify.
type Options struct {
	Dir       string           // cache root; "" means config.CacheDir()
	OSVersion string           // for the min_os check; "" skips it
	Client    *http.Client     // nil means download.NewHTTPClient()
	Download  download.Options // retries, size limit, chunking, retry delay

	// AllowUnverifiedIdentity lets the ad-hoc identity refusal pass as a
	// warning after the user explicitly confirmed installing this update.
	AllowUnverifiedIdentity bool
}

// Downloaded is a fetched archive for one app version, ready to be
// unpacked and verified.
type Downloaded struct {
	Candidate     model.UpdateCandidate `json:"candidate"`
	ArchivePath   string                `json:"archive_path"`
	ArchiveSize   int64                 `json:"archive_size"`
	ArchiveSHA256 string                `json:"archive_sha256"`

	downloadDir string // per-app/per-version download folder
}

// ArchiveStampName is the file recording which completed archive a
// download folder holds, so a later attempt reuses it instead of fetching
// the archive again.
const ArchiveStampName = "archive.json"

// archiveStamp identifies a finished archive in a download folder.
type archiveStamp struct {
	URL    string `json:"url"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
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

// Download fetches the candidate's archive into the per-app download
// folder. A completed archive for the same URL that still matches its
// recorded size and SHA-256 is reused without touching the network. A
// paused or interrupted download keeps its .part file and resume metadata
// so the next call continues from where it stopped.
func Download(ctx context.Context, app model.InstalledApp, cand model.UpdateCandidate, opts Options) (*Downloaded, error) {
	root := opts.Dir
	if root == "" {
		root = config.CacheDir()
	}
	dlDir := filepath.Join(root, "downloads", safeName(app.BundleID), safeName(cand.Version))
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		return nil, fmt.Errorf("create download dir: %w", err)
	}
	stampPath := filepath.Join(dlDir, ArchiveStampName)
	if dl, ok := reuseArchive(stampPath, dlDir, cand); ok {
		return dl, nil
	}
	// Keep a paused/interrupted .part file (and its metadata) so this
	// attempt resumes; clear anything else a previous attempt left,
	// including a stale completed archive.
	if entries, rerr := os.ReadDir(dlDir); rerr == nil {
		for _, e := range entries {
			name := e.Name()
			if isResumeFile(name) {
				continue
			}
			if rerr := os.RemoveAll(filepath.Join(dlDir, name)); rerr != nil {
				return nil, fmt.Errorf("clear download dir: %w", rerr)
			}
		}
	}
	res, err := download.File(ctx, opts.Client, cand.DownloadURL, dlDir, opts.Download)
	if err != nil {
		return nil, fmt.Errorf("download: %w", err)
	}
	st := archiveStamp{URL: cand.DownloadURL, Name: filepath.Base(res.Path), Size: res.Size, SHA256: res.SHA256}
	if werr := writeArchiveStamp(stampPath, st); werr != nil {
		return nil, fmt.Errorf("write archive stamp: %w", werr)
	}
	return &Downloaded{
		Candidate:     cand,
		ArchivePath:   res.Path,
		ArchiveSize:   res.Size,
		ArchiveSHA256: res.SHA256,
		downloadDir:   dlDir,
	}, nil
}

// isResumeFile reports whether a file in the download folder belongs to a
// resumable download and must survive the pre-download cleanup.
func isResumeFile(name string) bool {
	return strings.HasSuffix(name, ".part") || strings.HasSuffix(name, ".part.meta") || strings.HasSuffix(name, ".part.meta.tmp")
}

// reuseArchive returns the archived download recorded by a previous run
// when it is for the same URL and still matches its size and SHA-256.
func reuseArchive(stampPath, dlDir string, cand model.UpdateCandidate) (*Downloaded, bool) {
	data, err := os.ReadFile(stampPath)
	if err != nil {
		return nil, false
	}
	var st archiveStamp
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, false
	}
	if st.URL != cand.DownloadURL || st.Size <= 0 || st.Name == "" || filepath.Base(st.Name) != st.Name {
		return nil, false
	}
	path := filepath.Join(dlDir, st.Name)
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != st.Size {
		return nil, false
	}
	if got, err := fileSHA256(path); err != nil || got != st.SHA256 {
		return nil, false
	}
	return &Downloaded{
		Candidate:     cand,
		ArchivePath:   path,
		ArchiveSize:   st.Size,
		ArchiveSHA256: st.SHA256,
		downloadDir:   dlDir,
	}, true
}

func writeArchiveStamp(path string, st archiveStamp) error {
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Verify unpacks a downloaded archive into the staging folder and runs the
// verification chain. The Prepared value is returned even when
// verification fails, so the caller can show the report; err is non-nil
// whenever anything went wrong.
func Verify(dl *Downloaded, app model.InstalledApp, opts Options) (*Prepared, error) {
	if dl == nil {
		return nil, errors.New("verify: no downloaded archive")
	}
	root := opts.Dir
	if root == "" {
		root = config.CacheDir()
	}
	stageDir := filepath.Join(root, "staging", safeName(app.BundleID), safeName(dl.Candidate.Version))
	if err := os.RemoveAll(stageDir); err != nil {
		return nil, fmt.Errorf("clear staging dir: %w", err)
	}
	appPath, err := unpack.ExtractForApp(app, dl.ArchivePath, stageDir)
	if err != nil {
		_ = os.RemoveAll(stageDir)
		_ = os.Remove(filepath.Dir(stageDir))
		// The archive could not be unpacked: drop it so a retry downloads
		// a fresh copy instead of unpacking the same bad bytes again.
		if dl.downloadDir != "" {
			_ = os.RemoveAll(dl.downloadDir)
			_ = os.Remove(filepath.Dir(dl.downloadDir))
		}
		return nil, fmt.Errorf("unpack %s: %w", filepath.Base(dl.ArchivePath), err)
	}

	p := &Prepared{
		Candidate:     dl.Candidate,
		ArchivePath:   dl.ArchivePath,
		ArchiveSize:   dl.ArchiveSize,
		ArchiveSHA256: dl.ArchiveSHA256,
		StagedPath:    appPath,
		downloadDir:   dl.downloadDir,
		stageDir:      stageDir,
	}
	p.Report = verify.Bundle(verify.BundleOptions{
		Installed:     app,
		Candidate:     dl.Candidate,
		StagedPath:    appPath,
		ArchivePath:   dl.ArchivePath,
		ArchiveSHA256: dl.ArchiveSHA256,
		OSVersion:     opts.OSVersion,

		AllowUnverifiedIdentity: opts.AllowUnverifiedIdentity,
	})
	if !p.Report.OK {
		return p, ErrVerificationFailed
	}
	return p, nil
}

// Prepare downloads the candidate, unpacks it and runs the verification
// chain. The Prepared value is returned even when verification fails, so the
// caller can show the report; err is non-nil whenever anything went wrong.
func Prepare(ctx context.Context, app model.InstalledApp, cand model.UpdateCandidate, opts Options) (*Prepared, error) {
	dl, err := Download(ctx, app, cand, opts)
	if err != nil {
		return nil, err
	}
	return Verify(dl, app, opts)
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
