// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/gexiaosen/farrier/internal/download"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/scan"
	"github.com/gexiaosen/farrier/internal/source"
	"github.com/gexiaosen/farrier/internal/update"
	"github.com/gexiaosen/farrier/internal/verify"
	"github.com/gexiaosen/farrier/internal/version"
)

const (
	// SelfBundleID is Farrier's own bundle identifier. Farrier updates
	// itself through the Settings page instead of the managed-app list, so
	// its scan results and history are kept out of the ordinary rows.
	SelfBundleID = "app.farrier.desktop"
	// SelfRepo is the public GitHub repository whose releases carry
	// Farrier's own update packages.
	SelfRepo = "gexiaosen/Farrier"
)

// SelfUpdateInfo describes Farrier's own newest release as compared with
// the version that is currently running.
type SelfUpdateInfo struct {
	Current    string `json:"current"`
	Latest     string `json:"latest,omitempty"`
	Available  bool   `json:"available"`
	ReleaseURL string `json:"release_url,omitempty"`
	AssetName  string `json:"asset_name,omitempty"`
	AssetSize  int64  `json:"asset_size,omitempty"`
	Notes      string `json:"notes,omitempty"`
}

// selfInstalledAppFn is a seam for tests; production reads the running
// executable's bundle/AppImage.
var selfInstalledAppFn = selfInstalledApp

func isSelfBundleID(id string) bool {
	return strings.EqualFold(strings.TrimSpace(id), SelfBundleID)
}

func filterSelfApps(apps []model.InstalledApp) []model.InstalledApp {
	out := make([]model.InstalledApp, 0, len(apps))
	for _, app := range apps {
		if !isSelfBundleID(app.BundleID) {
			out = append(out, app)
		}
	}
	return out
}

// selfAssetName maps the running OS/architecture to one of the six
// single-file release assets: farrier-<version>-<os>-<arch>.<ext>.
func selfAssetName(goos, goarch, version string) (string, error) {
	var osName, ext string
	switch goos {
	case "darwin":
		osName, ext = "macos", ".dmg"
	case "windows":
		osName, ext = "windows", ".exe"
	case "linux":
		osName, ext = "linux", ".AppImage"
	default:
		return "", fmt.Errorf("self-update: unsupported platform %s/%s", goos, goarch)
	}
	arch := goarch
	switch goarch {
	case "arm64":
	case "amd64":
		arch = "x86_64"
	default:
		return "", fmt.Errorf("self-update: unsupported platform %s/%s", goos, goarch)
	}
	version = strings.TrimSpace(version)
	if version == "" {
		return "", errors.New("self-update: release version is empty")
	}
	return fmt.Sprintf("farrier-%s-%s-%s%s", version, osName, arch, ext), nil
}

func selfReleaseAsset(rel *source.GitHubRelease, goos, goarch string) (source.GitHubAsset, error) {
	latest := source.NormalizeTag(rel.TagName)
	name, err := selfAssetName(goos, goarch, latest)
	if err != nil {
		return source.GitHubAsset{}, err
	}
	for _, asset := range rel.Assets {
		if asset.Name == name {
			if strings.TrimSpace(asset.BrowserDownloadURL) == "" {
				return source.GitHubAsset{}, fmt.Errorf("release %s asset %s has no download URL", rel.TagName, name)
			}
			return asset, nil
		}
	}
	return source.GitHubAsset{}, fmt.Errorf("release %s does not include %s", rel.TagName, name)
}

// selfRelease fetches the latest release and resolves the package for this
// machine. GitHubReleaseAsset.Digest is carried into the update candidate
// so the download is verified during installation.
func (e *Engine) selfRelease(ctx context.Context, current string) (SelfUpdateInfo, source.GitHubAsset, error) {
	current = strings.TrimSpace(current)
	out := SelfUpdateInfo{Current: current}
	if current == "" {
		return out, source.GitHubAsset{}, errors.New("self-update: current version is empty")
	}
	gh, _, _ := e.sourceSnapshot()
	rel, _, err := source.FetchGitHubRelease(ctx, SelfRepo, gh)
	if err != nil {
		return out, source.GitHubAsset{}, err
	}
	out.Latest = source.NormalizeTag(rel.TagName)
	out.ReleaseURL = rel.HTMLURL
	out.Notes = rel.Body
	if !version.IsNewer(out.Latest, current) {
		return out, source.GitHubAsset{}, nil
	}
	asset, err := selfReleaseAsset(rel, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return out, source.GitHubAsset{}, err
	}
	out.Available = true
	out.AssetName = asset.Name
	out.AssetSize = asset.Size
	return out, asset, nil
}

// CheckSelf asks GitHub for Farrier's newest release and chooses the
// single-file package for the running OS and architecture.
func (e *Engine) CheckSelf(ctx context.Context, current string) (SelfUpdateInfo, error) {
	info, _, err := e.selfRelease(ctx, current)
	return info, err
}

// UpgradeSelf downloads, verifies and installs Farrier's newest release
// through the same staging and helper pipeline used for every other app.
// The helper replaces the running Farrier bundle/AppImage/installer and
// relaunches it after Farrier exits.
func (e *Engine) UpgradeSelf(ctx context.Context, current string, opts UpgradeOptions) (UpgradeResult, error) {
	current = strings.TrimSpace(current)
	out := UpgradeResult{BundleID: SelfBundleID, Name: "Farrier", From: current}
	emit := func(p Progress) {
		if opts.Progress != nil {
			opts.Progress(p)
		}
	}
	info, asset, err := e.selfRelease(ctx, current)
	if err != nil {
		out.Error = err.Error()
		emit(Progress{Stage: StageCheckFailed, From: current, Error: err.Error()})
		return out, err
	}
	out.To = info.Latest
	if !info.Available {
		out.UpToDate = true
		emit(Progress{Stage: StageUpToDate, From: current, To: info.Latest})
		return out, nil
	}
	app, err := selfInstalledAppFn(current)
	if err != nil {
		out.Error = err.Error()
		emit(Progress{Stage: StageFailed, From: current, To: info.Latest, Error: err.Error()})
		return out, err
	}
	cand := model.UpdateCandidate{
		App:          app,
		Version:      info.Latest,
		ShortVersion: info.Latest,
		DownloadURL:  asset.BrowserDownloadURL,
		Size:         asset.Size,
		SHA256:       asset.Digest,
		ReleaseNotes: info.Notes,
		Source:       model.SourceGitHub,
	}
	helper, err := upgradeFindHelper()
	if err != nil {
		out.Error = err.Error()
		emit(Progress{Stage: StageFailed, From: current, To: info.Latest, Error: err.Error()})
		return out, err
	}
	emit(Progress{Stage: StageDownload, From: current, To: info.Latest, Message: cand.DownloadURL, Total: cand.Size})
	dlOpts := download.Options{Connections: e.Settings().DownloadThreads()}
	if opts.Progress != nil {
		dlOpts.Progress = func(done, total int64) {
			emit(Progress{Stage: StageDownload, From: current, To: info.Latest, Message: cand.DownloadURL, Done: done, Total: total})
		}
	}
	_, _, downloadClient := e.sourceSnapshot()
	prepared, perr := upgradePrepare(ctx, app, cand, update.Options{
		Dir:                     e.cacheRoot(),
		OSVersion:               e.OSVersion,
		Client:                  downloadClient,
		Download:                dlOpts,
		AllowUnverifiedIdentity: opts.AllowUnverifiedIdentity,
	})
	if perr != nil {
		if errors.Is(perr, ErrPaused) {
			emit(Progress{Stage: StagePaused, From: current, To: info.Latest})
			return out, fmt.Errorf("%w", ErrPaused)
		}
		if stage, cause, ok := upgradeInterrupted(ctx); ok {
			if prepared != nil {
				prepared.Cleanup()
			} else {
				cleanupDownloadDir(e.cacheRoot(), app.BundleID, cand.Version)
			}
			emit(Progress{Stage: stage, From: current, To: info.Latest})
			return out, cause
		}
		msg := perr.Error()
		var report *verify.Report
		if prepared != nil {
			report = prepared.Report
		}
		if report != nil && !report.OK {
			msg = "verification failed: " + failedChecks(report)
		}
		if prepared != nil {
			prepared.Cleanup()
		} else {
			cleanupDownloadDir(e.cacheRoot(), app.BundleID, cand.Version)
		}
		out.Checks = report
		out.Error = msg
		emit(Progress{Stage: StagePrepareFailed, From: current, To: info.Latest, Prepared: prepared, Error: msg})
		return out, fmt.Errorf("%s", msg)
	}
	return e.installPrepared(ctx, app, prepared, helper, opts, out, emit)
}

func selfInstalledApp(current string) (model.InstalledApp, error) {
	exe, err := os.Executable()
	if err != nil {
		return model.InstalledApp{}, fmt.Errorf("self-update: locate running executable: %w", err)
	}
	return selfInstalledAppFrom(exe, runtime.GOOS, current, os.Getenv("APPIMAGE"))
}

// selfInstalledAppFrom builds the InstalledApp the update pipeline would
// see for the currently running Farrier, without relying on the store row
// (Farrier is intentionally excluded from the managed-app scan).
func selfInstalledAppFrom(exe, goos, current, appImage string) (model.InstalledApp, error) {
	current = strings.TrimSpace(current)
	if current == "" {
		return model.InstalledApp{}, errors.New("self-update: current version is empty")
	}
	switch goos {
	case "darwin":
		bundle := darwinBundlePath(exe)
		if bundle == "" {
			return model.InstalledApp{}, errors.New("self-update: Farrier must run from a .app bundle")
		}
		app, ok := scan.InspectBundle(bundle)
		if !ok {
			return model.InstalledApp{}, fmt.Errorf("self-update: cannot inspect %s", bundle)
		}
		app.BundleID = SelfBundleID
		if app.Name == "" {
			app.Name = "Farrier"
		}
		if app.ShortVersion == "" {
			app.ShortVersion = current
		}
		return app, nil
	case "windows":
		if exe == "" {
			return model.InstalledApp{}, errors.New("self-update: cannot locate Farrier.exe")
		}
		return model.InstalledApp{
			BundleID:     SelfBundleID,
			Name:         "Farrier",
			Path:         exe,
			Format:       model.FormatWin32,
			ShortVersion: current,
			InstallKind:  model.InstallKindNSIS,
		}, nil
	case "linux":
		path := strings.TrimSpace(appImage)
		if path == "" && strings.EqualFold(filepath.Ext(exe), ".AppImage") {
			path = exe
		}
		if path == "" {
			return model.InstalledApp{}, errors.New("self-update: Farrier must run from an AppImage")
		}
		return model.InstalledApp{
			BundleID:     SelfBundleID,
			Name:         "Farrier",
			Path:         path,
			Format:       model.FormatAppImage,
			ShortVersion: current,
		}, nil
	default:
		return model.InstalledApp{}, fmt.Errorf("self-update: unsupported platform %s", goos)
	}
}

// darwinBundlePath walks up from a Mach-O executable path to the enclosing
// .app directory (Contents/MacOS/Farrier -> .../Farrier.app).
func darwinBundlePath(exe string) string {
	dir := path.Dir(path.Clean(exe))
	for {
		if strings.HasSuffix(dir, ".app") {
			return dir
		}
		parent := path.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
