// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"slices"
	"strings"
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
	history []store.HistoryEntry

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

// History filters the recorded attempts by app, newest first.
func (f *fakeBackend) History(bundleID string, limit int) ([]store.HistoryEntry, error) {
	var out []store.HistoryEntry
	for _, h := range f.history {
		if h.BundleID == bundleID {
			out = append(out, h)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// HistoryAll returns every recorded attempt, newest first.
func (f *fakeBackend) HistoryAll(limit int) ([]store.HistoryEntry, error) {
	out := append([]store.HistoryEntry(nil), f.history...)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

const testCheckedAt = int64(1_800_000_000)

// fixture is four apps: two GitHub-recipe updates, one up-to-date Sparkle
// app and one with no source at all, plus two recorded upgrade attempts.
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
			{Name: engine.OSCheck, Status: engine.CheckOK, Detail: "macOS 15.0 arm64"},
			{Name: engine.DatabaseCheck, Status: engine.CheckOK, Detail: "database is writable"},
			{Name: engine.SourcesCheck, Status: engine.CheckOK, Detail: "2 GitHub recipes, 1 Sparkle feed"},
			{Name: engine.StagingCheck, Status: engine.CheckOK, Detail: "staging directory is ready"},
			{Name: engine.BackupsCheck, Status: engine.CheckWarn, Detail: "1.2 GB free"},
			{Name: "data dir", Status: engine.CheckOK, Detail: "Application Support/Farrier"},
		},
		history: []store.HistoryEntry{
			{ID: 2, BundleID: "com.follow.clash", From: "0.9.5", To: "0.9.6", Status: model.JobFailed, Error: "signature mismatch", At: testCheckedAt - 60},
			{ID: 1, BundleID: "io.github.tancheng33.tingo", From: "0.6.0", To: "0.6.1", Status: model.JobOK, At: testCheckedAt - 3600},
		},
	}
}

func setCheck(fb *fakeBackend, name, status, detail string) {
	for i := range fb.doctor {
		if fb.doctor[i].Name == name {
			fb.doctor[i] = engine.DoctorCheck{Name: name, Status: status, Detail: detail}
			return
		}
	}
	fb.doctor = append(fb.doctor, engine.DoctorCheck{Name: name, Status: status, Detail: detail})
}

// newTestTester opens a Tester window big enough for the two-pane layout.
func newTestTester(a *app) *ui.Tester {
	return ui.NewTester(a.view, 1000, 700)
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
	tt := newTestTester(a)
	for _, want := range []string{"Farrier", "Tingo", "FlClash", "0.6.1 → 0.8.1", "0.9.6 → 0.9.7", "2 个更新可用", "全部更新 (2)", "GitHub Releases", "14.6 MB", "修复了若干问题", "更新说明", "更新记录", "0.6.0 → 0.6.1"} {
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
	tt := newTestTester(a)

	mustClick(t, tt, "FlClash")
	if a.selected.Peek() != "com.follow.clash" {
		t.Fatalf("selected = %q", a.selected.Peek())
	}
	for _, want := range []string{"这个版本没有附带更新说明。", "0.9.5 → 0.9.6", "signature mismatch", "失败"} {
		if !tt.HasText(want) {
			t.Errorf("details of FlClash missing %q: %q", want, tt.Texts())
		}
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
	tt := newTestTester(a)

	mustClick(t, tt, "更新到 0.8.1")
	<-started
	waitFor(t, tt, "download progress", func() bool { return tt.HasText("50%") })
	for _, want := range []string{"正在下载…", "下载", "校验", "安装", "完成"} {
		if !tt.HasText(want) {
			t.Errorf("progress card missing %q: %q", want, tt.Texts())
		}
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
	tt := newTestTester(a)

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
	tt := newTestTester(a)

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

	// A finished check that finds a new version refreshes the history too.
	if !tt.HasText("更新记录") {
		t.Errorf("history card missing: %q", tt.Texts())
	}
}

func TestSearchFiltersList(t *testing.T) {
	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)

	if err := tt.Focus("搜索 App"); err != nil {
		t.Fatalf("Focus search: %v", err)
	}
	tt.Type("flclash")
	waitFor(t, tt, "search to narrow the list", func() bool { return tt.HasText("匹配 1 个") })
	if got := a.selected.Peek(); got != "com.follow.clash" {
		t.Errorf("selection after search = %q, want FlClash", got)
	}
	if tt.HasText("Tingo") {
		t.Errorf("search left Tingo in the list: %q", tt.Texts())
	}

	tt.Type("zzz")
	waitFor(t, tt, "empty search result", func() bool { return tt.HasText("没有匹配「flclashzzz」的 App。") })
	if a.selected.Peek() != "" {
		t.Errorf("selection with no match = %q, want empty", a.selected.Peek())
	}
	if !tt.HasText("没有匹配的 App") || !tt.HasText("换个关键词试试") {
		t.Errorf("empty search detail: %q", tt.Texts())
	}

	a.query.Set("")
	tt.Frame()
	if !tt.HasText("Tingo") || !tt.HasText("FlClash") {
		t.Errorf("clearing the search: %q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
}

func TestSortMenu(t *testing.T) {
	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)

	mustClick(t, tt, "排序")
	mustClick(t, tt, "按更新包体积")
	waitFor(t, tt, "size sort", func() bool { return a.sortBy.Peek() == sortSize })
	vis := a.visibleRows()
	if len(vis) != 2 || vis[0].BundleID != "com.follow.clash" {
		t.Errorf("size sort order = %v", vis)
	}
	if !tt.HasText("按体积") {
		t.Errorf("caption after sort: %q", tt.Texts())
	}

	mustClick(t, tt, "排序")
	mustClick(t, tt, "按名称")
	waitFor(t, tt, "name sort", func() bool { return a.sortBy.Peek() == sortName })
	vis = a.visibleRows()
	if len(vis) != 2 || vis[0].Name != "FlClash" || vis[1].Name != "Tingo" {
		t.Errorf("name sort order = %v", vis)
	}
}

func TestHistoryPage(t *testing.T) {
	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)

	mustClick(t, tt, "更新记录")
	if a.page.Peek() != pageHistory {
		t.Fatalf("page = %v, want history", a.page.Peek())
	}
	for _, want := range []string{"最近 2 条更新尝试", "成功 1", "失败 1", "Tingo", "FlClash", "0.6.0 → 0.6.1", "0.9.5 → 0.9.6", "signature mismatch"} {
		if !tt.HasText(want) {
			t.Errorf("history page missing %q: %q", want, tt.Texts())
		}
	}
	mustClick(t, tt, "返回更新")
	if a.page.Peek() != pageMain || !tt.HasText("全部更新 (2)") {
		t.Errorf("back from history: page=%v texts=%q", a.page.Peek(), tt.Texts())
	}

	// The sidebar button toggles: pressing it again returns to updates.
	mustClick(t, tt, "更新记录")
	mustClick(t, tt, "更新记录")
	if a.page.Peek() != pageMain {
		t.Errorf("second press did not toggle back: page=%v", a.page.Peek())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
}

func TestHistoryPageEmpty(t *testing.T) {
	fb := fixture()
	fb.history = nil
	a := newApp(fb)
	tt := newTestTester(a)

	mustClick(t, tt, "更新记录")
	if !tt.HasText("还没有更新记录") || !tt.HasText("还没有更新尝试") {
		t.Errorf("empty history page: %q", tt.Texts())
	}
}

func TestPermissionPage(t *testing.T) {
	fb := fixture()
	setCheck(fb, engine.AppManagementCheck, engine.CheckFail, "cannot modify /Applications: permission denied")
	a := newApp(fb)
	tt := newTestTester(a)

	if a.page.Peek() != pagePermission {
		t.Fatalf("page = %v, want permission first", a.page.Peek())
	}
	for _, want := range []string{"权限与自检", "需要处理", "permission denied", "开启 App 管理权限", "返回更新"} {
		if !tt.HasText(want) {
			t.Fatalf("permission page missing %q: %q", want, tt.Texts())
		}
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

	setCheck(fb, engine.AppManagementCheck, engine.CheckOK, "/Applications is writable")
	mustClick(t, tt, "重新检查")
	if a.page.Peek() != pageMain {
		t.Fatal("permission granted but the page did not return to the main view")
	}
	if !tt.HasText("全部更新 (2)") {
		t.Errorf("main view after permission: %q", tt.Texts())
	}

	// The sidebar button opens the permission & diagnostics page again.
	mustClick(t, tt, "权限与自检")
	if a.page.Peek() != pagePermission {
		t.Fatalf("page = %v, want permission", a.page.Peek())
	}
	for _, want := range []string{"权限与自检", "已就绪", "App 管理权限", "安装助手", "自检明细", "系统环境", "数据库", "更新源", "暂存区", "备份目录", "数据目录", "注意", "/usr/local/bin/farrier-helper", "GPL-3.0-or-later", "Lucent UI tokens " + shortToken()[:12]} {
		if !tt.HasText(want) {
			t.Errorf("diagnostics page missing %q: %q", want, tt.Texts())
		}
	}
	mustClick(t, tt, "返回更新")
	if !tt.HasText("全部更新 (2)") {
		t.Errorf("back from the permission page: %q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
}

func TestDiagnosticsCopyAndRepo(t *testing.T) {
	fb := fixture()
	a := newApp(fb)
	a.version = "9.9.9"
	tt := newTestTester(a)

	mustClick(t, tt, "权限与自检")
	if !tt.HasText("Farrier 9.9.9") {
		t.Errorf("version not shown in about card: %q", tt.Texts())
	}
	// The about card sits at the bottom of the scrolling diagnostics page.
	tt.Scroll(ui.Point{X: 650, Y: 480}, 0, 2000)
	tt.Frame()
	mustClick(t, tt, "复制诊断信息")
	clip := tt.Clipboard()
	for _, want := range []string{"Farrier 9.9.9", "Lucent UI tokens sha256 " + lucentTokensSHA256, "App 管理权限 [ok]", "安装助手 [ok]", "备份目录 [warn]: 1.2 GB free", "数据目录 [ok]"} {
		if !strings.Contains(clip, want) {
			t.Errorf("clipboard missing %q: %q", want, clip)
		}
	}
	mustClick(t, tt, "GitHub 仓库")
	if urls := tt.OpenedURLs(); len(urls) != 1 || urls[0] != repoURL {
		t.Errorf("opened URLs = %v", urls)
	}
}

func TestRowContextMenu(t *testing.T) {
	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)

	if err := tt.RightClick("Tingo"); err != nil {
		t.Fatalf("RightClick row: %v", err)
	}
	if err := tt.ChooseMenuItem("复制 Bundle ID"); err != nil {
		t.Fatalf("ChooseMenuItem copy: %v", err)
	}
	if got := tt.Clipboard(); got != "io.github.tancheng33.tingo" {
		t.Errorf("clipboard = %q", got)
	}

	if err := tt.RightClick("Tingo"); err != nil {
		t.Fatalf("RightClick row again: %v", err)
	}
	if err := tt.ChooseMenuItem("跳过此版本"); err != nil {
		t.Fatalf("ChooseMenuItem skip: %v", err)
	}
	if !slices.Equal(fb.skipped, []string{"io.github.tancheng33.tingo"}) {
		t.Errorf("skipped = %v", fb.skipped)
	}
}

func TestReduceMotionAndDarkStillWork(t *testing.T) {
	for _, opts := range []ui.TesterOptions{
		{ReduceMotion: true},
		{Dark: true},
		{Preferences: ui.Preferences{ReduceTransparency: true}},
	} {
		fb := fixture()
		a := newApp(fb)
		tt := ui.NewTesterWith(a.view, 1000, 700, opts)
		for _, want := range []string{"Farrier", "Tingo", "FlClash", "2 个更新可用", "全部更新 (2)", "0.6.1 → 0.8.1", "更新记录", "权限与自检"} {
			if !tt.HasText(want) {
				t.Errorf("%+v: missing %q: %q", opts, want, tt.Texts())
			}
		}
		mustClick(t, tt, "FlClash")
		if a.selected.Peek() != "com.follow.clash" {
			t.Errorf("%+v: selection = %q", opts, a.selected.Peek())
		}
		mustClick(t, tt, "已跳过")
		if !tt.HasText("没有跳过的更新") {
			t.Errorf("%+v: skipped tab: %q", opts, tt.Texts())
		}
		mustClick(t, tt, "可更新")
		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("%+v: signals read once, outside any binding, at %v", opts, u)
		}
	}
	// One window sized like the real default also lays out cleanly.
	a := newApp(fixture())
	tt := ui.NewTester(a.view, 1060, 700)
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("default window: untracked at %v", u)
	}
}

func TestNoDatabase(t *testing.T) {
	a := newApp(nil)
	a.notice.Set("无法打开 Farrier 数据：boom")
	tt := newTestTester(a)

	for _, want := range []string{"无法打开 Farrier 数据：boom", "还没有扫描到 App", "0 个 App"} {
		if !tt.HasText(want) {
			t.Errorf("no-database window missing %q: %q", want, tt.Texts())
		}
	}
	mustClick(t, tt, "检查更新") // guarded, must not panic
	mustClick(t, tt, "更新记录")
	if !tt.HasText("还没有更新记录") {
		t.Errorf("history without database: %q", tt.Texts())
	}
	mustClick(t, tt, "权限与自检")
	if !tt.HasText("自检还没有运行。") {
		t.Errorf("diagnostics without database: %q", tt.Texts())
	}
}

func TestKeyboardShortcuts(t *testing.T) {
	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)

	// Cmd+R starts a check.
	tt.Key(ui.Cmd, ui.KeyR)
	waitFor(t, tt, "Cmd+R check", func() bool { return fb.checks == 1 && !a.checking.Peek() })
	if fb.scanned != 1 {
		t.Errorf("scan called %d times, want 1", fb.scanned)
	}

	// Cmd+Shift+U upgrades every update.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyU)
	waitFor(t, tt, "Cmd+Shift+U upgrade all", func() bool { return len(fb.upgrades) == 2 && !a.busy.Peek() })
	if !slices.Equal(fb.upgrades, []string{"io.github.tancheng33.tingo", "com.follow.clash"}) {
		t.Errorf("upgrades = %v", fb.upgrades)
	}
}

func TestKeyboardListNavigation(t *testing.T) {
	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)

	mustClick(t, tt, "Tingo")
	if a.selected.Peek() != "io.github.tancheng33.tingo" {
		t.Fatalf("selected = %q", a.selected.Peek())
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.selected.Peek() != "com.follow.clash" {
		t.Errorf("ArrowDown moved selection to %q, want FlClash", a.selected.Peek())
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if a.selected.Peek() != "io.github.tancheng33.tingo" {
		t.Errorf("ArrowUp moved selection to %q, want Tingo", a.selected.Peek())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
}
