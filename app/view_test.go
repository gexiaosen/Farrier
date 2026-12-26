// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/gexiaosen/farrier/internal/check"
	"github.com/gexiaosen/farrier/internal/engine"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/store"
	"github.com/gexiaosen/farrier/recipes"
)

// fakeBackend is an in-memory backend for view tests.
type fakeBackend struct {
	apps    []model.InstalledApp
	states  map[string]store.AppState
	recipes []recipes.Recipe
	doctor  []engine.DoctorCheck

	// Check replaces states with newStates and returns checkResults.
	newStates    map[string]store.AppState
	checkResults []check.Result
	checkErr     error

	// Upgrade runs upgradeFn when set.
	upgradeFn func(ctx context.Context, app model.InstalledApp, opts engine.UpgradeOptions) (engine.UpgradeResult, error)

	scanned  int
	checks   int
	skipped  []string
	cleared  []string
	upgrades []string
}

func (f *fakeBackend) Apps() ([]model.InstalledApp, error) { return f.apps, nil }

func (f *fakeBackend) States() (map[string]store.AppState, error) {
	out := make(map[string]store.AppState, len(f.states))
	for k, v := range f.states {
		out[k] = v
	}
	return out, nil
}

func (f *fakeBackend) Scan() (int, error) { f.scanned++; return len(f.apps), nil }

func (f *fakeBackend) Check(context.Context) ([]check.Result, error) {
	f.checks++
	if f.checkErr != nil {
		return nil, f.checkErr
	}
	if f.newStates != nil {
		f.states = f.newStates
	}
	return f.checkResults, nil
}

func (f *fakeBackend) Upgrade(ctx context.Context, app model.InstalledApp, opts engine.UpgradeOptions) (engine.UpgradeResult, error) {
	f.upgrades = append(f.upgrades, app.BundleID)
	if f.upgradeFn != nil {
		return f.upgradeFn(ctx, app, opts)
	}
	return engine.UpgradeResult{BundleID: app.BundleID, Name: app.Name, UpToDate: true}, nil
}

func (f *fakeBackend) Skip(bundleID string) (string, error) {
	f.skipped = append(f.skipped, bundleID)
	st := f.states[bundleID]
	st.SkippedVersion = st.LatestVersion
	f.states[bundleID] = st
	return st.LatestVersion, nil
}

func (f *fakeBackend) ClearSkip(bundleID string) error {
	f.cleared = append(f.cleared, bundleID)
	st := f.states[bundleID]
	st.SkippedVersion = ""
	f.states[bundleID] = st
	return nil
}

func (f *fakeBackend) RecipeList() []recipes.Recipe { return f.recipes }

func (f *fakeBackend) Doctor() []engine.DoctorCheck { return f.doctor }

const testCheckedAt = int64(1_800_000_000)

// fixture is four apps: two GitHub-recipe updates, one up-to-date Sparkle
// app and one with no source at all.
func fixture() *fakeBackend {
	return &fakeBackend{
		apps: []model.InstalledApp{
			{BundleID: "io.github.tancheng33.tingo", Name: "Tingo", Path: "/Applications/Tingo.app", ShortVersion: "0.6.1"},
			{BundleID: "com.follow.clash", Name: "FlClash", Path: "/Applications/FlClash.app", ShortVersion: "0.9.6"},
			{BundleID: "com.colliderli.iina", Name: "IINA", Path: "/Applications/IINA.app", ShortVersion: "1.5.2", SparkleFeed: "https://example.com/iina.xml"},
			{BundleID: "com.example.plain", Name: "Plain", Path: "/Applications/Plain.app", ShortVersion: "1.0"},
		},
		recipes: []recipes.Recipe{
			{ID: "tingo", Name: "Tingo", BundleID: "io.github.tancheng33.tingo", Source: "github", Repo: "tancheng33/tingo", Asset: `_aarch64\.dmg$`},
			{ID: "flclash", Name: "FlClash", BundleID: "com.follow.clash", Source: "github", Repo: "concord-net/FlClash", Asset: `-macos-arm64\.dmg$`},
		},
		states: map[string]store.AppState{
			"io.github.tancheng33.tingo": {LatestVersion: "0.8.1", LatestNotes: "## 更新\n\n- 修复了若干问题", LatestSize: 14_600_000, Source: "github", LastCheckedAt: testCheckedAt},
			"com.follow.clash":           {LatestVersion: "0.9.7", LatestSize: 46_000_000, Source: "github", LastCheckedAt: testCheckedAt},
			"com.colliderli.iina":        {Source: "sparkle", LastCheckedAt: testCheckedAt},
		},
		doctor: []engine.DoctorCheck{
			{Name: engine.AppManagementCheck, Status: engine.CheckOK, Detail: "/Applications is writable"},
			{Name: engine.HelperCheck, Status: engine.CheckOK, Detail: "/usr/local/bin/farrier-helper"},
		},
	}
}

// waitFor frames the tester until cond holds or a deadline passes.
func waitFor(t *testing.T, tt *ui.Tester, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		tt.Frame()
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s; texts: %q", what, tt.Texts())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func mustClick(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("Click(%q): %v", label, err)
	}
}

func TestViewShowsUpdates(t *testing.T) {
	a := newApp(fixture())
	tt := ui.NewTester(a.view, 900, 600)
	for _, want := range []string{"Farrier", "Tingo", "FlClash", "0.6.1 → 0.8.1", "0.9.6 → 0.9.7", "2 个更新可用", "全部更新 (2)", "GitHub Releases", "14.6 MB", "修复了若干问题"} {
		if !tt.HasText(want) {
			t.Errorf("window does not show %q: %q", want, tt.Texts())
		}
	}
	if tt.HasText("Plain") {
		t.Error("the updates tab lists an app with no update")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
}

func TestSelectSkipAndClear(t *testing.T) {
	fb := fixture()
	a := newApp(fb)
	tt := ui.NewTester(a.view, 900, 600)

	mustClick(t, tt, "FlClash")
	if a.selected.Peek() != "com.follow.clash" {
		t.Fatalf("selected = %q", a.selected.Peek())
	}
	if !tt.HasText("这个版本没有附带更新说明。") {
		t.Errorf("details of an update without notes: %q", tt.Texts())
	}

	mustClick(t, tt, "跳过此版本")
	if !slices.Equal(fb.skipped, []string{"com.follow.clash"}) {
		t.Fatalf("skipped = %v", fb.skipped)
	}
	for _, r := range a.visibleRows() {
		if r.BundleID == "com.follow.clash" {
			t.Errorf("a skipped app is still in the updates tab: %v", a.visibleRows())
		}
	}
	if !tt.HasText("1 个更新可用") || !tt.HasText("1 个已跳过") {
		t.Errorf("summary after skip: %q", tt.Texts())
	}

	mustClick(t, tt, "已跳过")
	if !tt.HasText("FlClash") || !tt.HasText("取消跳过") {
		t.Errorf("skipped tab: %q", tt.Texts())
	}
	mustClick(t, tt, "取消跳过")
	if !slices.Equal(fb.cleared, []string{"com.follow.clash"}) {
		t.Fatalf("cleared = %v", fb.cleared)
	}
	if !tt.HasText("没有跳过的更新。") {
		t.Errorf("an emptied skipped tab: %q", tt.Texts())
	}
	mustClick(t, tt, "可更新")
	if !tt.HasText("2 个更新可用") || !tt.HasText("FlClash") {
		t.Errorf("updates tab after clearing the skip: %q", tt.Texts())
	}
}

func TestUpgradeOneWithProgress(t *testing.T) {
	fb := fixture()
	started := make(chan struct{})
	release := make(chan struct{})
	fb.upgradeFn = func(_ context.Context, app model.InstalledApp, opts engine.UpgradeOptions) (engine.UpgradeResult, error) {
		opts.Progress(engine.Progress{Stage: engine.StageDownload, From: "0.6.1", To: "0.8.1", Message: "https://example.com/Tingo.dmg", Total: 1000})
		opts.Progress(engine.Progress{Stage: engine.StageDownload, From: "0.6.1", To: "0.8.1", Done: 500, Total: 1000})
		started <- struct{}{}
		<-release
		opts.Progress(engine.Progress{Stage: engine.StageInstalling, From: "0.6.1", To: "0.8.1"})
		opts.Progress(engine.Progress{Stage: engine.StageDone, From: "0.6.1", To: "0.8.1", Job: &model.JobResult{Status: model.JobOK}})
		fb.apps[0].ShortVersion = "0.8.1"
		fb.states["io.github.tancheng33.tingo"] = store.AppState{Source: "github", LastCheckedAt: testCheckedAt}
		return engine.UpgradeResult{BundleID: app.BundleID, Name: app.Name, From: "0.6.1", To: "0.8.1"}, nil
	}
	a := newApp(fb)
	tt := ui.NewTester(a.view, 900, 600)

	mustClick(t, tt, "更新到 0.8.1")
	<-started
	waitFor(t, tt, "download progress", func() bool { return tt.HasText("50%") })
	if !tt.HasText("正在下载…") {
		t.Errorf("downloading text missing: %q", tt.Texts())
	}
	close(release)
	waitFor(t, tt, "upgrade to finish", func() bool { return a.pendingCount() == 1 && !a.busy.Peek() })
	if !tt.HasText("1 个更新可用") || !tt.HasText("0.8.1") {
		t.Errorf("after upgrade: %q", tt.Texts())
	}
	if !slices.Equal(fb.upgrades, []string{"io.github.tancheng33.tingo"}) {
		t.Errorf("upgrades = %v", fb.upgrades)
	}
}

func TestUpgradeAllOneFails(t *testing.T) {
	fb := fixture()
	fb.upgradeFn = func(_ context.Context, app model.InstalledApp, opts engine.UpgradeOptions) (engine.UpgradeResult, error) {
		opts.Progress(engine.Progress{Stage: engine.StageDownload, From: "old", To: "new", Total: 100})
		if app.BundleID == "com.follow.clash" {
			msg := "helper exited with status 1"
			opts.Progress(engine.Progress{Stage: engine.StageInstallFailed, Error: msg})
			return engine.UpgradeResult{BundleID: app.BundleID, Name: app.Name, Error: msg}, errors.New(msg)
		}
		opts.Progress(engine.Progress{Stage: engine.StageDone, From: "0.6.1", To: "0.8.1", Job: &model.JobResult{Status: model.JobOK}})
		for i := range fb.apps {
			if fb.apps[i].BundleID == app.BundleID {
				fb.apps[i].ShortVersion = "0.8.1"
			}
		}
		fb.states[app.BundleID] = store.AppState{Source: "github", LastCheckedAt: testCheckedAt}
		return engine.UpgradeResult{BundleID: app.BundleID, Name: app.Name, From: "0.6.1", To: "0.8.1"}, nil
	}
	a := newApp(fb)
	tt := ui.NewTester(a.view, 900, 600)

	mustClick(t, tt, "全部更新 (2)")
	waitFor(t, tt, "upgrade all to finish", func() bool {
		return len(fb.upgrades) == 2 && !a.busy.Peek() && a.pendingCount() == 1
	})
	if fb.upgrades[0] != "io.github.tancheng33.tingo" || fb.upgrades[1] != "com.follow.clash" {
		t.Errorf("upgrade order = %v", fb.upgrades)
	}
	// FlClash is the only update left and is selected, showing its error.
	if a.selected.Peek() != "com.follow.clash" {
		t.Errorf("selected = %q", a.selected.Peek())
	}
	if !tt.HasText("更新失败") || !tt.HasText("helper exited with status 1") {
		t.Errorf("failure not shown: %q", tt.Texts())
	}
	if !tt.HasText("1 个更新可用") {
		t.Errorf("summary: %q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
}

func TestCheckUpdates(t *testing.T) {
	fb := fixture()
	fb.states = map[string]store.AppState{}
	fb.newStates = map[string]store.AppState{
		"io.github.tancheng33.tingo": {LatestVersion: "0.8.1", LatestSize: 14_600_000, Source: "github", LastCheckedAt: testCheckedAt + 60},
		"com.colliderli.iina":        {Source: "sparkle", LastCheckedAt: testCheckedAt + 60},
	}
	fb.checkResults = []check.Result{
		{App: fb.apps[0], Status: check.StatusUpdateAvailable, Latest: "0.8.1"},
		{App: fb.apps[1], Status: check.StatusError, Error: "GitHub API rate limit exceeded"},
		{App: fb.apps[2], Status: check.StatusUpToDate},
	}
	a := newApp(fb)
	tt := ui.NewTester(a.view, 900, 600)

	if !tt.HasText("还没有检查过更新") {
		t.Errorf("empty state before a check: %q", tt.Texts())
	}
	mustClick(t, tt, "检查更新")
	waitFor(t, tt, "check to finish", func() bool { return fb.checks == 1 && !a.checking.Peek() && a.pendingCount() == 1 })
	if fb.scanned != 1 {
		t.Errorf("scan called %d times, want 1", fb.scanned)
	}
	if !tt.HasText("1 个更新可用") || !tt.HasText("1 个检查失败，见「全部」") {
		t.Errorf("summary after check: %q", tt.Texts())
	}
	mustClick(t, tt, "全部")
	mustClick(t, tt, "FlClash")
	if !tt.HasText("GitHub API rate limit exceeded") {
		t.Errorf("check error not shown: %q", tt.Texts())
	}
	if !tt.HasText("已是最新") || !tt.HasText("没有更新源") {
		t.Errorf("all tab does not explain statuses: %q", tt.Texts())
	}
}

func TestPermissionPage(t *testing.T) {
	fb := fixture()
	fb.doctor[0] = engine.DoctorCheck{Name: engine.AppManagementCheck, Status: engine.CheckFail, Detail: "cannot modify /Applications: permission denied"}
	a := newApp(fb)
	tt := ui.NewTester(a.view, 900, 600)

	if !tt.HasText("权限与自检") || !tt.HasText("需要处理") || !tt.HasText("permission denied") {
		t.Fatalf("permission page not shown first: %q", tt.Texts())
	}
	mustClick(t, tt, "打开系统设置")
	if urls := tt.OpenedURLs(); len(urls) != 1 || urls[0] != appSettingsURL {
		t.Errorf("opened URLs = %v", urls)
	}

	// Still missing: the page stays.
	mustClick(t, tt, "重新检查")
	if a.page.Peek() != pagePermission {
		t.Error("left the permission page while the permission is still missing")
	}

	fb.doctor[0] = engine.DoctorCheck{Name: engine.AppManagementCheck, Status: engine.CheckOK, Detail: "/Applications is writable"}
	mustClick(t, tt, "重新检查")
	if a.page.Peek() != pageMain {
		t.Fatal("permission granted but the page did not return to the main view")
	}
	if !tt.HasText("全部更新 (2)") {
		t.Errorf("main view after permission: %q", tt.Texts())
	}

	// The 权限 button opens the page again and 返回 goes back.
	mustClick(t, tt, "权限")
	if !tt.HasText("权限与自检") || !tt.HasText("已就绪") {
		t.Errorf("permission page from the header: %q", tt.Texts())
	}
	mustClick(t, tt, "返回")
	if !tt.HasText("全部更新 (2)") {
		t.Errorf("back from the permission page: %q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
}
