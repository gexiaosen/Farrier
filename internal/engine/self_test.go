// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gexiaosen/farrier/internal/install"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/source"
	"github.com/gexiaosen/farrier/internal/store"
	"github.com/gexiaosen/farrier/internal/update"
	"github.com/gexiaosen/farrier/internal/verify"
)

func TestSelfAssetName(t *testing.T) {
	cases := []struct {
		goos, goarch, want string
	}{
		{"darwin", "arm64", "farrier-0.0.3-macos-arm64.dmg"},
		{"darwin", "amd64", "farrier-0.0.3-macos-x86_64.dmg"},
		{"windows", "arm64", "farrier-0.0.3-windows-arm64.exe"},
		{"windows", "amd64", "farrier-0.0.3-windows-x86_64.exe"},
		{"linux", "arm64", "farrier-0.0.3-linux-arm64.AppImage"},
		{"linux", "amd64", "farrier-0.0.3-linux-x86_64.AppImage"},
	}
	for _, c := range cases {
		got, err := selfAssetName(c.goos, c.goarch, "0.0.3")
		if err != nil {
			t.Fatalf("%s/%s: %v", c.goos, c.goarch, err)
		}
		if got != c.want {
			t.Errorf("%s/%s = %q, want %q", c.goos, c.goarch, got, c.want)
		}
	}
	if _, err := selfAssetName("plan9", "amd64", "0.0.3"); err == nil {
		t.Error("unsupported OS should fail")
	}
	if _, err := selfAssetName("linux", "386", "0.0.3"); err == nil {
		t.Error("unsupported architecture should fail")
	}
}

func selfReleaseServer(t *testing.T, tag string, assets []map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/"+SelfRepo+"/releases/latest" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name":     tag,
			"name":         tag,
			"body":         "notes for " + tag,
			"html_url":     "https://github.com/" + SelfRepo + "/releases/tag/" + tag,
			"published_at": "2026-12-29T00:00:00Z",
			"assets":       assets,
		})
	}))
}

func selfAssetsFor(t *testing.T, version string) []map[string]any {
	t.Helper()
	return []map[string]any{
		{"name": "farrier-" + version + "-macos-arm64.dmg", "size": 1234, "digest": "sha256:" + strings.Repeat("ab", 32), "browser_download_url": "https://example.com/macos-arm64.dmg"},
		{"name": "farrier-" + version + "-macos-x86_64.dmg", "size": 1234, "digest": "sha256:" + strings.Repeat("ab", 32), "browser_download_url": "https://example.com/macos-x86_64.dmg"},
		{"name": "farrier-" + version + "-windows-arm64.exe", "size": 1234, "digest": "sha256:" + strings.Repeat("ab", 32), "browser_download_url": "https://example.com/windows-arm64.exe"},
		{"name": "farrier-" + version + "-windows-x86_64.exe", "size": 1234, "digest": "sha256:" + strings.Repeat("ab", 32), "browser_download_url": "https://example.com/windows-x86_64.exe"},
		{"name": "farrier-" + version + "-linux-arm64.AppImage", "size": 1234, "digest": "sha256:" + strings.Repeat("ab", 32), "browser_download_url": "https://example.com/linux-arm64.AppImage"},
		{"name": "farrier-" + version + "-linux-x86_64.AppImage", "size": 1234, "digest": "sha256:" + strings.Repeat("ab", 32), "browser_download_url": "https://example.com/linux-x86_64.AppImage"},
	}
}

func newSelfTestEngine(t *testing.T, ts *httptest.Server) *Engine {
	t.Helper()
	return &Engine{
		GitHub:    source.GitHubOptions{Client: ts.Client(), APIBase: ts.URL, CacheDir: t.TempDir()},
		Client:    ts.Client(),
		CacheDir:  t.TempDir(),
		OSVersion: "26.0",
		Now:       func() time.Time { return time.Unix(1_800_000_000, 0) },
	}
}

func TestCheckSelfPicksCurrentPlatformAsset(t *testing.T) {
	ts := selfReleaseServer(t, "v0.0.3", selfAssetsFor(t, "0.0.3"))
	defer ts.Close()
	e := newSelfTestEngine(t, ts)

	info, err := e.CheckSelf(context.Background(), "0.0.2")
	if err != nil {
		t.Fatalf("CheckSelf: %v", err)
	}
	if !info.Available || info.Latest != "0.0.3" || info.Current != "0.0.2" {
		t.Fatalf("info = %+v, want available 0.0.2 -> 0.0.3", info)
	}
	want, err := selfAssetName(runtime.GOOS, runtime.GOARCH, "0.0.3")
	if err != nil {
		t.Fatal(err)
	}
	if info.AssetName != want || info.AssetSize != 1234 {
		t.Errorf("asset = %q (%d), want %q (1234)", info.AssetName, info.AssetSize, want)
	}

	// Same version is up to date even though the release has an asset.
	info, err = e.CheckSelf(context.Background(), "0.0.3")
	if err != nil {
		t.Fatalf("CheckSelf up to date: %v", err)
	}
	if info.Available || info.Latest != "0.0.3" {
		t.Errorf("up-to-date info = %+v", info)
	}
}

func TestCheckSelfRequiresPlatformAsset(t *testing.T) {
	ts := selfReleaseServer(t, "v0.0.3", []map[string]any{{
		"name": "farrier-0.0.3-linux-mips64.AppImage", "browser_download_url": "https://example.com/linux-mips64.AppImage",
	}})
	defer ts.Close()
	e := newSelfTestEngine(t, ts)

	_, err := e.CheckSelf(context.Background(), "0.0.2")
	if err == nil {
		t.Fatal("missing current-platform asset should fail the check")
	}
	want, _ := selfAssetName(runtime.GOOS, runtime.GOARCH, "0.0.3")
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want mention of %q", err, want)
	}
}

func TestUpgradeSelfUsesGitHubAssetAndHelper(t *testing.T) {
	ts := selfReleaseServer(t, "v0.0.3", selfAssetsFor(t, "0.0.3"))
	defer ts.Close()
	e := newSelfTestEngine(t, ts)

	oldApp, oldHelper, oldPrepare, oldInstall := selfInstalledAppFn, upgradeFindHelper, upgradePrepare, upgradeInstall
	t.Cleanup(func() {
		selfInstalledAppFn, upgradeFindHelper, upgradePrepare, upgradeInstall = oldApp, oldHelper, oldPrepare, oldInstall
	})

	fakeApp := model.InstalledApp{
		BundleID: SelfBundleID, Name: "Farrier", Path: "/tmp/Farrier.AppImage",
		Format: model.FormatAppImage, ShortVersion: "0.0.2",
	}
	selfInstalledAppFn = func(string) (model.InstalledApp, error) { return fakeApp, nil }
	upgradeFindHelper = func() (string, error) { return "/tmp/farrier-helper", nil }

	var gotCandidate model.UpdateCandidate
	var gotOpts update.Options
	upgradePrepare = func(_ context.Context, _ model.InstalledApp, cand model.UpdateCandidate, opts update.Options) (*update.Prepared, error) {
		gotCandidate, gotOpts = cand, opts
		return &update.Prepared{
			Candidate:  cand,
			StagedPath: "/tmp/staged.AppImage",
			Report:     &verify.Report{OK: true},
		}, nil
	}

	var helperStarted bool
	var gotReq install.Request
	upgradeInstall = func(_ context.Context, req install.Request) (*install.Outcome, error) {
		gotReq = req
		if req.OnStarted != nil {
			req.OnStarted()
		}
		return &install.Outcome{
			Job:    model.Job{JobID: "job-1"},
			Result: model.JobResult{JobID: "job-1", Status: model.JobOK},
		}, nil
	}

	var stages []Stage
	res, err := e.UpgradeSelf(context.Background(), "0.0.2", UpgradeOptions{
		Relaunch:        true,
		Wait:            30 * time.Second,
		Progress:        func(p Progress) { stages = append(stages, p.Stage) },
		OnHelperStarted: func() { helperStarted = true },
	})
	if err != nil {
		t.Fatalf("UpgradeSelf: %v", err)
	}
	if res.From != "0.0.2" || res.To != "0.0.3" || res.UpToDate {
		t.Errorf("result = %+v", res)
	}
	if gotCandidate.Version != "0.0.3" || gotCandidate.ShortVersion != "0.0.3" ||
		gotCandidate.Source != model.SourceGitHub || gotCandidate.Size != 1234 ||
		!strings.HasPrefix(gotCandidate.DownloadURL, "https://example.com/") ||
		!strings.HasPrefix(gotCandidate.SHA256, "sha256:") {
		t.Errorf("candidate = %+v", gotCandidate)
	}
	if gotCandidate.App.BundleID != SelfBundleID || gotOpts.Dir == "" {
		t.Errorf("candidate app = %+v opts.Dir=%q", gotCandidate.App, gotOpts.Dir)
	}
	if !helperStarted || gotReq.OnStarted == nil {
		t.Error("helper start callback was not wired to install.Request")
	}
	if gotReq.TargetPath != fakeApp.Path || !gotReq.Relaunch || gotReq.BundleID != SelfBundleID {
		t.Errorf("install request = %+v", gotReq)
	}
	if gotReq.WaitPID != os.Getpid() {
		t.Errorf("WaitPID = %d, want current self pid %d", gotReq.WaitPID, os.Getpid())
	}
	wantStages := []Stage{StageDownload, StageVerified, StageInstalling, StageDone}
	if len(stages) != len(wantStages) {
		t.Fatalf("stages = %v, want %v", stages, wantStages)
	}
	for i, want := range wantStages {
		if stages[i] != want {
			t.Errorf("stage[%d] = %q, want %q (all: %v)", i, stages[i], want, stages)
		}
	}
}

func TestSelfInstalledAppFrom(t *testing.T) {
	win, err := selfInstalledAppFrom(`C:\Program Files\Farrier\Farrier.exe`, "windows", "0.0.2", "")
	if err != nil {
		t.Fatalf("windows: %v", err)
	}
	if win.Format != model.FormatWin32 || win.InstallKind != model.InstallKindNSIS || win.ShortVersion != "0.0.2" {
		t.Errorf("windows app = %+v", win)
	}
	if win.BundleID != SelfBundleID {
		t.Errorf("bundle id = %q", win.BundleID)
	}

	lin, err := selfInstalledAppFrom("/tmp/.mount_Farrier/usr/bin/farrier", "linux", "0.0.2", "/opt/Farrier.AppImage")
	if err != nil {
		t.Fatalf("linux: %v", err)
	}
	if lin.Format != model.FormatAppImage || lin.Path != "/opt/Farrier.AppImage" || lin.ShortVersion != "0.0.2" {
		t.Errorf("linux app = %+v", lin)
	}
	if _, err := selfInstalledAppFrom("/usr/local/bin/farrier", "linux", "0.0.2", ""); err == nil {
		t.Error("linux non-AppImage should fail with a clear error")
	}

	if got := darwinBundlePath("/Applications/Farrier.app/Contents/MacOS/Farrier"); got != "/Applications/Farrier.app" {
		t.Errorf("bundle = %q", got)
	}
	if got := darwinBundlePath("/tmp/farrier"); got != "" {
		t.Errorf("non-bundle path = %q, want empty", got)
	}
}

func TestAppsExcludesFarrierItself(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "farrier.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &Engine{Store: st}
	now := time.Unix(1_800_000_000, 0)
	if err := st.SyncApps([]model.InstalledApp{
		{BundleID: SelfBundleID, Name: "Farrier", Path: "/Applications/Farrier.app", ShortVersion: "0.0.2"},
		{BundleID: "com.acme.tool", Name: "Tool", Path: "/Applications/Tool.app", ShortVersion: "1.0"},
	}, now); err != nil {
		t.Fatal(err)
	}
	apps, err := e.Apps()
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || apps[0].BundleID != "com.acme.tool" {
		t.Errorf("apps = %+v, want only Tool", apps)
	}
}
