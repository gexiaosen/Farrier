// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/gexiaosen/farrier/internal/check"
	"github.com/gexiaosen/farrier/internal/engine"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/settings"
	"github.com/gexiaosen/farrier/internal/store"
	"github.com/gexiaosen/farrier/internal/verify"
	"github.com/gexiaosen/farrier/recipes"
)

// fakeBackend is an in-memory backend for view tests.
type fakeBackend struct {
	apps      []model.InstalledApp
	states    map[string]store.AppState
	recipes   []recipes.Recipe
	overrides []model.SourceOverride
	doctor    []engine.DoctorCheck
	history   []store.HistoryEntry

	// Check replaces states with newStates and returns checkResults.
	newStates    map[string]store.AppState
	checkResults []check.Result
	checkErr     error

	// Upgrade runs upgradeFn when set.
	upgradeFn func(ctx context.Context, app model.InstalledApp, opts engine.UpgradeOptions) (engine.UpgradeResult, error)

	selfInfo        engine.SelfUpdateInfo
	selfCheckErr    error
	selfChecks      atomic.Int64
	selfUpgradeFn   func(ctx context.Context, current string, opts engine.UpgradeOptions) (engine.UpgradeResult, error)
	selfUpgrades    int
	selfUpgradeOpts []engine.UpgradeOptions

	prefs            settings.Settings
	saveErr          error
	cacheBytes       int64
	cleanCalls       int
	cleanAppCalls    []string
	backupCount      int
	backupBytes      int64
	cleanBackupCalls int
	settingsSet      int

	scanned     int
	checks      int
	skipped     []string
	cleared     []string
	upgrades    []string
	upgradeOpts []engine.UpgradeOptions
	queue       *fakeQueue // queue created by the last NewQueue call
}

// fakeSys records desktop integration calls without touching the OS.
type fakeSys struct {
	openAtLogin bool
	setCalls    []bool
	setErr      error
	chooseDir   string
	chooseErr   error
	chooseCalls int
	chooseTitle string
	chooseStart string
	opened      []string
	appearances []settings.Appearance
}

func (f *fakeSys) OpenAtLogin() bool { return f.openAtLogin }

func (f *fakeSys) SetOpenAtLogin(on bool) error {
	f.setCalls = append(f.setCalls, on)
	if f.setErr != nil {
		return f.setErr
	}
	f.openAtLogin = on
	return nil
}

func (f *fakeSys) ChooseFolder(title, start string) (string, error) {
	f.chooseCalls++
	f.chooseTitle = title
	f.chooseStart = start
	return f.chooseDir, f.chooseErr
}

func (f *fakeSys) OpenPath(path string) error {
	f.opened = append(f.opened, path)
	return nil
}

func (f *fakeSys) SetAppearance(mode settings.Appearance) {
	f.appearances = append(f.appearances, mode)
}

func (f *fakeBackend) Settings() settings.Settings { return f.prefs }

func (f *fakeBackend) SaveSettings(p settings.Settings) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	f.prefs = p.Normalized()
	f.settingsSet++
	return nil
}

func (f *fakeBackend) CacheUsage() (int64, error) { return f.cacheBytes, nil }

func (f *fakeBackend) CleanCache() (int64, error) {
	f.cleanCalls++
	n := f.cacheBytes
	f.cacheBytes = 0
	return n, nil
}

func (f *fakeBackend) CleanAppCache(bundleID string) (int64, error) {
	f.cleanAppCalls = append(f.cleanAppCalls, bundleID)
	return 0, nil
}

func (f *fakeBackend) BackupUsage() (int, int64) { return f.backupCount, f.backupBytes }

func (f *fakeBackend) CleanBackups() (int64, error) {
	f.cleanBackupCalls++
	n := f.backupBytes
	f.backupCount = 0
	f.backupBytes = 0
	return n, nil
}

func (f *fakeBackend) Apps() ([]model.InstalledApp, error) { return f.apps, nil }

func (f *fakeBackend) Overrides() ([]model.SourceOverride, error) { return f.overrides, nil }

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
	f.upgradeOpts = append(f.upgradeOpts, opts)
	if f.upgradeFn != nil {
		return f.upgradeFn(ctx, app, opts)
	}
	return engine.UpgradeResult{BundleID: app.BundleID, Name: app.Name, UpToDate: true}, nil
}

func (f *fakeBackend) NewQueue(opts engine.QueueOptions) engine.QueueHandle {
	fq := newFakeQueue(opts)
	f.queue = fq
	return fq
}

// fakeQueue is an in-memory engine.QueueHandle: the window creates it with
// 「全部更新」, the test feeds it snapshots the way the real queue's OnChange
// reports them, and the control methods record what the window asked for.
type fakeQueue struct {
	opts engine.QueueOptions

	mu    sync.Mutex
	rev   uint64
	order []string
	tasks map[string]engine.QueueTask
	done  chan struct{}
	ended bool

	started     bool
	pausedAll   int
	resumedAll  int
	canceledAll int
	confirmed   []string
	pausedIDs   []string
	resumedIDs  []string
	canceledIDs []string
}

func newFakeQueue(opts engine.QueueOptions) *fakeQueue {
	return &fakeQueue{opts: opts, tasks: map[string]engine.QueueTask{}, done: make(chan struct{})}
}

func (fq *fakeQueue) Enqueue(apps []model.InstalledApp) int {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	n := 0
	for _, app := range apps {
		if _, dup := fq.tasks[app.BundleID]; dup {
			continue
		}
		fq.rev++
		fq.tasks[app.BundleID] = engine.QueueTask{BundleID: app.BundleID, Name: app.Name, State: engine.TaskQueued, Revision: fq.rev}
		fq.order = append(fq.order, app.BundleID)
		n++
	}
	return n
}

func (fq *fakeQueue) Start() {
	fq.mu.Lock()
	fq.started = true
	fq.mu.Unlock()
}

func (fq *fakeQueue) Wait() { <-fq.done }

// end finishes the queue so Wait returns, as if every task reached a
// terminal state.
func (fq *fakeQueue) end() {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	if !fq.ended {
		fq.ended = true
		close(fq.done)
	}
}

func (fq *fakeQueue) Tasks() []engine.QueueTask {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	out := make([]engine.QueueTask, 0, len(fq.order))
	for _, id := range fq.order {
		out = append(out, fq.tasks[id])
	}
	return out
}

// push stores t as that task's latest snapshot and reports it through
// OnChange, the way engine.Queue does.
func (fq *fakeQueue) push(t engine.QueueTask) {
	fq.mu.Lock()
	fq.rev++
	t.Revision = fq.rev
	fq.tasks[t.BundleID] = t
	cb := fq.opts.OnChange
	fq.mu.Unlock()
	if cb != nil {
		cb(t)
	}
}

// set pushes a snapshot of id with only the state (and extra fields set by
// the caller) filled in.
func (fq *fakeQueue) set(t engine.QueueTask) { fq.push(t) }

func (fq *fakeQueue) Pause(id string) bool {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	if _, ok := fq.tasks[id]; !ok {
		return false
	}
	fq.pausedIDs = append(fq.pausedIDs, id)
	return true
}

func (fq *fakeQueue) Resume(id string) bool {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	if _, ok := fq.tasks[id]; !ok {
		return false
	}
	fq.resumedIDs = append(fq.resumedIDs, id)
	return true
}

func (fq *fakeQueue) Cancel(id string) bool {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	if _, ok := fq.tasks[id]; !ok {
		return false
	}
	fq.canceledIDs = append(fq.canceledIDs, id)
	return true
}

func (fq *fakeQueue) pausedTasks() []string {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	return append([]string(nil), fq.pausedIDs...)
}

func (fq *fakeQueue) resumedTasks() []string {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	return append([]string(nil), fq.resumedIDs...)
}

func (fq *fakeQueue) canceledTasks() []string {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	return append([]string(nil), fq.canceledIDs...)
}

func (fq *fakeQueue) confirmedIDs() []string {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	return append([]string(nil), fq.confirmed...)
}

func (fq *fakeQueue) Confirm(id string) bool {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	fq.confirmed = append(fq.confirmed, id)
	return true
}

func (fq *fakeQueue) PauseAll() {
	fq.mu.Lock()
	fq.pausedAll++
	fq.mu.Unlock()
}

func (fq *fakeQueue) ResumeAll() {
	fq.mu.Lock()
	fq.resumedAll++
	fq.mu.Unlock()
}

func (fq *fakeQueue) CancelAll() {
	fq.mu.Lock()
	fq.canceledAll++
	fq.mu.Unlock()
}

func (fq *fakeQueue) counts() (paused, resumed, canceled int, confirmed []string) {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	return fq.pausedAll, fq.resumedAll, fq.canceledAll, append([]string(nil), fq.confirmed...)
}

func (fq *fakeQueue) enqueued() []string {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	return append([]string(nil), fq.order...)
}

func (f *fakeBackend) CheckSelf(_ context.Context, current string) (engine.SelfUpdateInfo, error) {
	f.selfChecks.Add(1)
	if f.selfCheckErr != nil {
		return engine.SelfUpdateInfo{Current: current}, f.selfCheckErr
	}
	if f.selfInfo.Current == "" {
		f.selfInfo.Current = current
	}
	return f.selfInfo, nil
}

func (f *fakeBackend) UpgradeSelf(ctx context.Context, current string, opts engine.UpgradeOptions) (engine.UpgradeResult, error) {
	f.selfUpgrades++
	f.selfUpgradeOpts = append(f.selfUpgradeOpts, opts)
	if f.selfUpgradeFn != nil {
		return f.selfUpgradeFn(ctx, current, opts)
	}
	return engine.UpgradeResult{BundleID: engine.SelfBundleID, Name: "Farrier", From: current, To: f.selfInfo.Latest}, nil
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
		prefs: settings.Default(),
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

// scrollSettingsToBottom scrolls the settings page to its end so the lower
// cards (权限与助手, 关于与诊断) are inside a 700 DIP tall window.
func scrollSettingsToBottom(tt *ui.Tester) {
	tt.Scroll(ui.Point{X: 650, Y: 480}, 0, 2000)
	tt.Frame()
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
	for _, want := range []string{"更新中心", "Tingo", "FlClash", "0.6.1 → 0.8.1", "0.9.6 → 0.9.7", "2 个更新可用", "全部更新 (2)", "14.6 MB", "修复了若干问题", "更新说明", "更新记录", "0.6.0 → 0.6.1"} {
		if !tt.HasText(want) {
			t.Errorf("window does not show %q: %q", want, tt.Texts())
		}
	}
	for _, gone := range []string{"GitHub Releases", "Sparkle 更新源", "Electron 更新源", "Tauri 更新源", "JSON 更新源"} {
		if tt.HasText(gone) {
			t.Errorf("normal detail still shows technical source label %q: %q", gone, tt.Texts())
		}
	}
	// The sidebar brand header (name, tagline, version pill) was removed;
	// identity lives in Settings → About now.
	for _, gone := range []string{"Farrier", "本机软件更新器"} {
		if tt.HasText(gone) {
			t.Errorf("sidebar still shows brand header text %q: %q", gone, tt.Texts())
		}
	}
	if tt.HasText("Plain") {
		t.Error("the updates tab lists an app with no update")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
}

func TestVersionArrowCentered(t *testing.T) {
	a := newApp(fixture())
	tt := newTestTester(a)
	tt.Frame()
	installed, ok := tt.Find("已安装")
	if !ok {
		t.Fatal("installed version label not found")
	}
	latest, ok := tt.Find("最新版本")
	if !ok {
		t.Fatal("latest version label not found")
	}
	arrow, ok := tt.Find("版本更新方向")
	if !ok {
		t.Fatal("version arrow container not found")
	}
	wantX := (installed.Center().X + latest.Center().X) / 2
	if math.Abs(float64(arrow.Center().X-wantX)) > 0.5 {
		t.Fatalf("arrow centre x = %.2f, want midpoint of version blocks %.2f", arrow.Center().X, wantX)
	}
	if arrow.W != versionArrowWidth || arrow.H != versionBlockHeight {
		t.Fatalf("arrow box = %.1f×%.1f, want %.1f×%.1f", arrow.W, arrow.H, versionArrowWidth, versionBlockHeight)
	}
}

func TestDetailLongVersionFits(t *testing.T) {
	const tingo = "io.github.tancheng33.tingo"
	const long = "5.13.2.46730741"
	fb := fixture()
	fb.states[tingo] = store.AppState{LatestVersion: long, LatestSize: 14_600_000, Source: "github", LastCheckedAt: testCheckedAt}
	a := newApp(fb)
	tt := newTestTester(a)

	mustClick(t, tt, "Tingo")
	waitFor(t, tt, "long version shown", func() bool { return tt.HasText(long) })
	latest, ok := tt.Find(long)
	if !ok {
		t.Fatal("long latest version text not found")
	}
	installed, ok := tt.Find("0.6.1")
	if !ok {
		t.Fatal("installed version text not found")
	}
	arrow, ok := tt.Find("版本更新方向")
	if !ok {
		t.Fatal("version arrow container not found")
	}
	if latest.X < arrow.X+arrow.W {
		t.Errorf("long version overlaps the arrow: text left %.1f, arrow right %.1f", latest.X, arrow.X+arrow.W)
	}
	if wantX := (installed.Center().X + latest.Center().X) / 2; math.Abs(float64(arrow.Center().X-wantX)) > 0.5 {
		t.Errorf("arrow centre x = %.2f, want midpoint %.2f", arrow.Center().X, wantX)
	}
	if arrow.W != versionArrowWidth || arrow.H != versionBlockHeight {
		t.Errorf("arrow box = %.1f×%.1f, want %.1f×%.1f", arrow.W, arrow.H, versionArrowWidth, versionBlockHeight)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
}

func TestVersionLayoutFitsLongVersions(t *testing.T) {
	if w, size := versionLayout("0.6.1", "0.8.1"); w != versionColumnWidth || size != lucentType.Section {
		t.Errorf("normal versions layout = %.0f/%.0f, want compact default %.0f/%.0f", w, size, versionColumnWidth, lucentType.Section)
	}
	if w, size := versionLayout("5.13.2", "5.13.2.46730741"); size != lucentType.Section || w <= versionColumnWidth ||
		estimateVersionWidth("5.13.2.46730741", size)+6 > w {
		t.Errorf("long version layout = %.0f/%.0f, want wider column at full size (need %.1f)", w, size, estimateVersionWidth("5.13.2.46730741", size)+6)
	}
	extreme := strings.Repeat("9.", 45) + "1"
	if w, size := versionLayout("1.0", extreme); w > versionColumnMaxWidth || size >= lucentType.Section || w != versionColumnMaxWidth {
		t.Errorf("extreme version layout = %.0f/%.0f, want capped %.0f with smaller font", w, size, versionColumnMaxWidth)
	}
}

func TestFilterOrderAndRowAlignment(t *testing.T) {
	a := newApp(fixture())
	tt := newTestTester(a)
	tt.Frame()
	if a.tab.Peek() != filterTabUpdates {
		t.Fatalf("default tab = %d, want updates (%d)", a.tab.Peek(), filterTabUpdates)
	}
	// Segments read 全部 → 已跳过 → 可更新 from left to right.
	lastX := float32(-1)
	for _, label := range []string{"全部", "已跳过", "可更新"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("filter segment %q not found", label)
		}
		if r.Center().X <= lastX {
			t.Fatalf("filter segment %q is out of order: x=%.1f after %.1f", label, r.Center().X, lastX)
		}
		lastX = r.Center().X
	}
	// The three-button control and the selected row share the same left/right edges.
	group, ok := tt.Find("列表筛选")
	if !ok {
		t.Fatal("filter group not found")
	}
	row, ok := tt.Find("Tingo 0.6.1 → 0.8.1")
	if !ok {
		t.Fatal("selected row not found")
	}
	if math.Abs(float64(group.X-row.X)) > 0.5 || math.Abs(float64(group.W-row.W)) > 0.5 {
		t.Fatalf("filter group x=%.1f w=%.1f, row x=%.1f w=%.1f: edges differ", group.X, group.W, row.X, row.W)
	}
	// Selecting 全部 shows every installed app, including up-to-date ones.
	mustClick(t, tt, "全部")
	if a.tab.Peek() != filterTabAll || !tt.HasText("Plain") {
		t.Fatalf("all tab: tab=%d texts=%q", a.tab.Peek(), tt.Texts())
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
	for _, want := range []string{"这个版本没有附带更新说明。", "0.9.5 → 0.9.6", "App 的签名与已安装版本不一致", "失败"} {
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
	a := newApp(fb)
	tt := newTestTester(a)

	mustClick(t, tt, "更新到 0.8.1")
	fq := fb.queue
	if fq == nil || !fq.started {
		t.Fatal("single upgrade did not create and start a queue")
	}
	if got := fq.enqueued(); !slices.Equal(got, []string{"io.github.tancheng33.tingo"}) {
		t.Errorf("enqueued = %v", got)
	}
	if fq.opts.Downloads != settings.DefaultDownloadConcurrency || fq.opts.Connections != settings.DefaultDownloadConnections {
		t.Errorf("queue concurrency = %d apps / %d connections, want settings defaults", fq.opts.Downloads, fq.opts.Connections)
	}
	if !a.busy.Peek() || a.batchState.Peek() != "" {
		t.Errorf("busy=%v batchState=%q, want busy without batch controls", a.busy.Peek(), a.batchState.Peek())
	}
	if tt.HasText("暂停全部") {
		t.Errorf("a single upgrade must not show batch controls: %q", tt.Texts())
	}

	const id = "io.github.tancheng33.tingo"
	fq.push(engine.QueueTask{BundleID: id, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskDownloading, Done: 500, Total: 1000})
	waitFor(t, tt, "download progress", func() bool { return tt.HasText("50%") })
	for _, want := range []string{"正在下载…", "下载", "校验", "安装", "完成"} {
		if !tt.HasText(want) {
			t.Errorf("progress card missing %q: %q", want, tt.Texts())
		}
	}
	fq.push(engine.QueueTask{BundleID: id, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskInstalling})
	fq.push(engine.QueueTask{BundleID: id, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskDone, Job: &model.JobResult{Status: model.JobOK}})
	fq.end()
	waitFor(t, tt, "upgrade to finish", func() bool { return !a.busy.Peek() && a.actFor(id).Stage == "" })
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
}

func TestUpgradeAllOneFails(t *testing.T) {
	const tingo, clash = "io.github.tancheng33.tingo", "com.follow.clash"
	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)

	mustClick(t, tt, "全部更新 (2)")
	fq := fb.queue
	if fq == nil || !fq.started {
		t.Fatal("全部更新 did not create and start a queue")
	}
	if got := fq.enqueued(); !slices.Equal(got, []string{tingo, clash}) {
		t.Errorf("enqueued = %v, want row order", got)
	}
	if fq.opts.Downloads != settings.DefaultDownloadConcurrency || fq.opts.Connections != settings.DefaultDownloadConnections {
		t.Errorf("queue concurrency = %d apps / %d connections, want settings defaults", fq.opts.Downloads, fq.opts.Connections)
	}
	if !fq.opts.Relaunch || fq.opts.Wait != upgradeWait || fq.opts.KeepBackups != a.keepBackups.Peek() {
		t.Errorf("queue options = %+v", fq.opts)
	}
	if !a.busy.Peek() || a.batchState.Peek() != "running" {
		t.Errorf("busy=%v batchState=%q", a.busy.Peek(), a.batchState.Peek())
	}
	if !tt.HasText("暂停全部") || !tt.HasText("取消全部") {
		t.Errorf("batch controls missing: %q", tt.Texts())
	}

	// Both apps download at the same time.
	fq.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskChecking})
	fq.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskDownloading, Done: 4_000_000, Total: 14_600_000})
	fq.push(engine.QueueTask{BundleID: clash, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskDownloading, Done: 7_300_000, Total: 14_600_000})
	waitFor(t, tt, "both downloading", func() bool {
		return a.actFor(tingo).Stage == "downloading" && a.actFor(tingo).Done == 4_000_000 &&
			a.actFor(clash).Stage == "downloading" && a.actFor(clash).Total == 14_600_000
	})

	// Tingo verifies, gets its turn to install and finishes.
	fq.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskVerifying})
	fq.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskReady, Position: 1})
	waitFor(t, tt, "Tingo ready", func() bool {
		act := a.actFor(tingo)
		return act.Stage == "ready" && act.Position == 1 && tt.HasText("校验通过，等待安装 · 第 1 位")
	})
	fq.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskInstalling})
	fq.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskDone, Job: &model.JobResult{Status: model.JobOK}})
	// FlClash fails to install.
	msg := "helper exited with status 1"
	fq.push(engine.QueueTask{BundleID: clash, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskFailed, Error: msg, Job: &model.JobResult{Status: model.JobRolledBack, Error: msg}})
	fb.apps[0].ShortVersion = "0.8.1"
	fb.states[tingo] = store.AppState{Source: "github", LastCheckedAt: testCheckedAt}
	fq.end()
	waitFor(t, tt, "upgrade all to finish", func() bool {
		return !a.busy.Peek() && a.batchState.Peek() == "" && a.pendingCount() == 1 &&
			a.actFor(tingo).Stage == "" && a.actFor(clash).Stage == "failed"
	})
	// FlClash is the only update left and is selected, showing its error.
	if a.selected.Peek() != clash {
		t.Errorf("selected = %q", a.selected.Peek())
	}
	if !tt.HasText("更新失败") || !tt.HasText("安装助手异常退出") {
		t.Errorf("failure not shown: %q", tt.Texts())
	}
	if tt.HasText("继续安装…") {
		t.Errorf("a helper failure must not offer the ad-hoc override: %q", tt.Texts())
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
	if !tt.HasText("更新源请求过于频繁") {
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

	// The control itself names the selected rule; the count caption no
	// longer repeats the rule on the left.
	if !tt.HasText("2 个 App") || !tt.HasText("默认排序") {
		t.Errorf("initial sort control: %q", tt.Texts())
	}
	if tt.HasText("默认顺序") || tt.HasText("按更新包体积") {
		t.Errorf("stale sort labels remain: %q", tt.Texts())
	}

	mustClick(t, tt, "默认排序")
	mustClick(t, tt, "按体积")
	waitFor(t, tt, "size sort", func() bool { return a.sortBy.Peek() == sortSize && a.sortDesc.Peek() })
	vis := a.visibleRows()
	if len(vis) != 2 || vis[0].BundleID != "com.follow.clash" {
		t.Errorf("size sort descending order = %v", vis)
	}
	if !tt.HasText("按体积") || !tt.HasText("2 个 App") {
		t.Errorf("button should show the chosen rule: %q", tt.Texts())
	}

	// Choosing the same rule again flips it to ascending: smallest first.
	mustClick(t, tt, "排序方式：按体积，降序")
	mustClick(t, tt, "按体积")
	waitFor(t, tt, "size sort ascending", func() bool { return a.sortBy.Peek() == sortSize && !a.sortDesc.Peek() })
	vis = a.visibleRows()
	if len(vis) != 2 || vis[0].BundleID != "io.github.tancheng33.tingo" {
		t.Errorf("size sort ascending order = %v", vis)
	}

	mustClick(t, tt, "排序方式：按体积，升序")
	mustClick(t, tt, "按名称")
	waitFor(t, tt, "name sort", func() bool { return a.sortBy.Peek() == sortName && !a.sortDesc.Peek() })
	vis = a.visibleRows()
	if len(vis) != 2 || vis[0].Name != "FlClash" || vis[1].Name != "Tingo" {
		t.Errorf("name sort order = %v", vis)
	}

	// Name chosen a second time: descending Z→A.
	mustClick(t, tt, "排序方式：按名称，升序")
	mustClick(t, tt, "按名称")
	waitFor(t, tt, "name sort descending", func() bool { return a.sortBy.Peek() == sortName && a.sortDesc.Peek() })
	vis = a.visibleRows()
	if len(vis) != 2 || vis[0].Name != "Tingo" || vis[1].Name != "FlClash" {
		t.Errorf("name sort descending order = %v", vis)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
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

func TestSettingsPageOnboarding(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("App Management onboarding is macOS-only")
	}
	fb := fixture()
	setCheck(fb, engine.AppManagementCheck, engine.CheckFail, "cannot modify /Applications: permission denied")
	a := newApp(fb)
	fs := &fakeSys{}
	a.sys = fs
	tt := newTestTester(a)

	if a.page.Peek() != pageSettings {
		t.Fatalf("page = %v, want settings first", a.page.Peek())
	}
	for _, want := range []string{"设置", "通用", "临时文件", "权限与助手", "关于与诊断", "需要处理", "需要允许 Farrier 修改 /Applications", "打开系统设置", "重新检查", "返回更新"} {
		if !tt.HasText(want) {
			t.Fatalf("settings page missing %q: %q", want, tt.Texts())
		}
	}
	scrollSettingsToBottom(tt)
	mustClick(t, tt, "打开系统设置")
	if urls := tt.OpenedURLs(); len(urls) != 1 || urls[0] != appSettingsURL {
		t.Errorf("opened URLs = %v", urls)
	}

	// Still missing: the page stays and the hint stays visible.
	mustClick(t, tt, "重新检查")
	if a.page.Peek() != pageSettings {
		t.Error("left the settings page while the permission is still missing")
	}
	if !tt.HasText("需要处理") {
		t.Errorf("permission badge after failed recheck: %q", tt.Texts())
	}

	setCheck(fb, engine.AppManagementCheck, engine.CheckOK, "/Applications is writable")
	mustClick(t, tt, "重新检查")
	if a.page.Peek() != pageSettings {
		t.Fatal("permission granted but the page left settings")
	}
	if tt.HasText("打开系统设置") {
		t.Errorf("permission hint should go away once granted: %q", tt.Texts())
	}
	for _, want := range []string{"已就绪", "App 管理权限", "安装助手", "权限与助手"} {
		if !tt.HasText(want) {
			t.Errorf("granted settings page missing %q: %q", want, tt.Texts())
		}
	}

	mustClick(t, tt, "返回更新")
	if a.page.Peek() != pageMain || !tt.HasText("全部更新 (2)") {
		t.Errorf("back from settings: page=%v texts=%q", a.page.Peek(), tt.Texts())
	}

	// The sidebar button opens the settings page again.
	mustClick(t, tt, "设置")
	if a.page.Peek() != pageSettings {
		t.Fatalf("page = %v, want settings", a.page.Peek())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
}

func TestSettingsHidesAppManagementOutsideDarwin(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("Linux/Windows platform check")
	}
	fb := fixture()
	setCheck(fb, engine.AppManagementCheck, engine.CheckFail, "cannot modify /Applications: permission denied")
	a := newApp(fb)
	tt := newTestTester(a)
	if a.page.Peek() != pageSettings {
		mustClick(t, tt, "设置")
	}
	for _, gone := range []string{"App 管理权限", "打开系统设置", "需要允许 Farrier 修改 /Applications"} {
		if tt.HasText(gone) {
			t.Errorf("settings page should hide macOS-only item %q: %q", gone, tt.Texts())
		}
	}
	for _, want := range []string{"安装助手", "权限与助手"} {
		if !tt.HasText(want) {
			t.Errorf("settings page missing %q: %q", want, tt.Texts())
		}
	}
}

func TestSettingsResponsiveGrid(t *testing.T) {
	fb := fixture()
	a := newApp(fb)
	tt := ui.NewTester(a.view, 1060, 700)
	mustClick(t, tt, "设置")
	general, ok := tt.Find("通用")
	storage, ok2 := tt.Find("存储与清理")
	if !ok || !ok2 || general.W == 0 || storage.W == 0 {
		t.Fatalf("settings cards missing: general=%+v storage=%+v", general, storage)
	}
	if d := general.Y - storage.Y; d > 0.5 || d < -0.5 || storage.X <= general.X {
		t.Errorf("default width should place 通用 and 存储与清理 side by side: general=%+v storage=%+v", general, storage)
	}

	// Narrow windows collapse the grid to a single column without overlap.
	a2 := newApp(fb)
	tt2 := ui.NewTester(a2.view, 860, 700)
	mustClick(t, tt2, "设置")
	general2, ok3 := tt2.Find("通用")
	storage2, ok4 := tt2.Find("存储与清理")
	if !ok3 || !ok4 {
		t.Fatalf("narrow settings cards missing: general=%+v storage=%+v", general2, storage2)
	}
	if d := general2.X - storage2.X; d > 0.5 || d < -0.5 || storage2.Y <= general2.Y {
		t.Errorf("narrow width should stack settings cards: general=%+v storage=%+v", general2, storage2)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
	if u := tt2.Untracked(); len(u) > 0 {
		t.Errorf("narrow signals read once, outside any binding, at %v", u)
	}
}

func TestSettingsShowsOnlyActionableIssues(t *testing.T) {
	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)

	mustClick(t, tt, "设置")
	for _, want := range []string{"关于与诊断", "需要处理", "备份目录", "1.2 GB free", "注意"} {
		if !tt.HasText(want) {
			t.Errorf("settings issue list missing %q: %q", want, tt.Texts())
		}
	}
	for _, gone := range []string{"完整自检明细", "展开", "收起", "系统环境", "数据库", "更新源", "暂存区", "数据目录", "/usr/local/bin/farrier-helper", "backups directory is writable"} {
		if tt.HasText(gone) {
			t.Errorf("settings should not show full self-check text %q: %q", gone, tt.Texts())
		}
	}

	// When every check is healthy the issue section disappears completely.
	setCheck(fb, engine.BackupsCheck, engine.CheckOK, "backups directory is writable")
	a2 := newApp(fb)
	tt2 := newTestTester(a2)
	mustClick(t, tt2, "设置")
	if tt2.HasText("需要处理") || tt2.HasText("完整自检明细") || tt2.HasText("备份目录") {
		t.Errorf("healthy settings should hide issues list: %q", tt2.Texts())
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

	mustClick(t, tt, "设置")
	if !tt.HasText("Farrier 9.9.9") || !tt.HasText("GPL-3.0-or-later") {
		t.Errorf("about block missing version/license: %q", tt.Texts())
	}
	for _, gone := range []string{"Lucent UI tokens", "本机软件更新器", "开源在 GitHub"} {
		if tt.HasText(gone) {
			t.Errorf("about block still shows %q: %q", gone, tt.Texts())
		}
	}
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

func TestSettingsGeneralToggles(t *testing.T) {
	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)
	mustClick(t, tt, "设置")

	mustClick(t, tt, "启动后自动检查更新")
	waitFor(t, tt, "auto-check toggle saved", func() bool { return !fb.prefs.AutoCheckOnLaunch && a.autoCheck.Peek() == false })
	mustClick(t, tt, "更新完成后重新打开 App")
	waitFor(t, tt, "relaunch toggle saved", func() bool { return !fb.prefs.RelaunchAfterUpgrade && a.relaunch.Peek() == false })

	// The saved relaunch preference reaches the next upgrade.
	mustClick(t, tt, "返回更新")
	mustClick(t, tt, "更新到 0.8.1")
	waitFor(t, tt, "upgrade with relaunch off", func() bool { return fb.queue != nil && fb.queue.started })
	if fb.queue.opts.Relaunch {
		t.Error("upgrade should honour RelaunchAfterUpgrade=false")
	}
	fb.queue.end()
	waitFor(t, tt, "single queue finished", func() bool { return !a.busy.Peek() })

	// A failed save shows the banner and restores the previous switch.
	fb.saveErr = errors.New("disk full")
	mustClick(t, tt, "设置")
	mustClick(t, tt, "启动后自动检查更新")
	waitFor(t, tt, "save failure banner", func() bool { return tt.HasText("保存设置失败：disk full") })
	if a.autoCheck.Peek() {
		t.Error("switch should revert to the saved value after a failed save")
	}
}

func TestSettingsDownloadConcurrency(t *testing.T) {
	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)
	mustClick(t, tt, "设置")

	// The old explanatory caption under the download preferences is gone.
	if joined := strings.Join(tt.Texts(), "|"); strings.Contains(joined, "总线程数上限") || strings.Contains(joined, "共享这一上限") {
		t.Fatalf("download settings still show the explanation caption: %q", tt.Texts())
	}
	if !tt.HasText("同时下载任务数") || !tt.HasText("下载线程数") {
		t.Fatalf("download settings labels missing: %q", tt.Texts())
	}

	// 同时下载任务数 is a dropdown offering 1..5 and shows the saved pick.
	mustClick(t, tt, "同时下载任务数：3")
	for _, want := range []string{"1", "2", "3", "4", "5"} {
		if !tt.HasText(want) {
			t.Fatalf("task dropdown missing option %q: %q", want, tt.Texts())
		}
	}
	if !tt.Checked("3") {
		t.Error("task dropdown does not mark the current value as checked")
	}
	mustClick(t, tt, "5")
	waitFor(t, tt, "task count saved", func() bool {
		return fb.prefs.DownloadConcurrency == 5 && a.dlConcurrency.Peek() == 5
	})

	// 下载线程数 is a dropdown with the existing 1..64 choices.
	mustClick(t, tt, "下载线程数：4")
	for _, want := range []string{"1", "2", "4", "8", "16", "32", "64"} {
		if !tt.HasText(want) {
			t.Fatalf("thread dropdown missing option %q: %q", want, tt.Texts())
		}
	}
	mustClick(t, tt, "16")
	waitFor(t, tt, "threads saved", func() bool {
		return fb.prefs.DownloadConnections == 16 && a.dlConnections.Peek() == 16
	})

	// Both dropdown buttons show the newly saved values; re-picking the
	// same value just closes the menu.
	mustClick(t, tt, "同时下载任务数：5")
	mustClick(t, tt, "5")
	mustClick(t, tt, "下载线程数：16")
	mustClick(t, tt, "16")

	// The next 全部更新 carries both choices into the queue.
	mustClick(t, tt, "返回更新")
	mustClick(t, tt, "全部更新 (2)")
	fq := fb.queue
	if fq == nil {
		t.Fatal("全部更新 did not create a queue")
	}
	if fq.opts.Downloads != 5 || fq.opts.Connections != 16 {
		t.Errorf("queue options = downloads %d connections %d, want 5 / 16", fq.opts.Downloads, fq.opts.Connections)
	}
	fq.end()
	waitFor(t, tt, "batch finished", func() bool { return !a.busy.Peek() && a.batchState.Peek() == "" })
}

func TestSettingsLaunchAtLogin(t *testing.T) {
	fb := fixture()
	fs := &fakeSys{openAtLogin: true}
	a := newApp(fb)
	a.sys = fs
	tt := newTestTester(a)
	mustClick(t, tt, "设置")
	if !a.launchAtLogin.Peek() {
		t.Fatal("settings page should reflect the system login item state")
	}
	mustClick(t, tt, "登录时启动")
	waitFor(t, tt, "login item off", func() bool { return len(fs.setCalls) == 1 && !fs.openAtLogin && !a.launchAtLogin.Peek() })
	if fs.setCalls[0] {
		t.Errorf("setCalls = %v, want [false]", fs.setCalls)
	}

	fs.setErr = errors.New("not bundled")
	mustClick(t, tt, "登录时启动")
	waitFor(t, tt, "login item error", func() bool { return tt.HasText("设置登录时启动失败：not bundled") })
	if a.launchAtLogin.Peek() || fs.openAtLogin {
		t.Error("failed login item change must revert to the OS state")
	}
}

func TestSettingsStorageCard(t *testing.T) {
	fb := fixture()
	fb.cacheBytes = 2_000_000
	fs := &fakeSys{chooseDir: t.TempDir()}
	a := newApp(fb)
	a.sys = fs
	tt := newTestTester(a)
	mustClick(t, tt, "设置")
	waitFor(t, tt, "cache usage", func() bool { return tt.HasText("占用 2.0 MB") })
	if tt.HasText("恢复默认") {
		t.Error("reset button should hide while the default directory is active")
	}

	mustClick(t, tt, "更改…")
	waitFor(t, tt, "custom cache dir", func() bool { return fb.prefs.CacheDir == fs.chooseDir && a.cacheDir.Peek() == fs.chooseDir })
	if fs.chooseCalls != 1 || fs.chooseTitle == "" || fs.chooseStart == "" {
		t.Errorf("folder picker calls = %d title=%q start=%q", fs.chooseCalls, fs.chooseTitle, fs.chooseStart)
	}
	if !tt.HasText(fs.chooseDir) || !tt.HasText("自定义") || !tt.HasText("恢复默认") {
		t.Errorf("custom cache dir not shown: %q", tt.Texts())
	}

	mustClick(t, tt, "打开")
	if len(fs.opened) != 1 || fs.opened[0] != fs.chooseDir {
		t.Errorf("opened paths = %v, want %q", fs.opened, fs.chooseDir)
	}

	mustClick(t, tt, "清理")
	waitFor(t, tt, "cache cleaned", func() bool { return fb.cleanCalls == 1 && tt.HasText("没有临时文件") })
	if fb.cacheBytes != 0 {
		t.Errorf("cache bytes after clean = %d", fb.cacheBytes)
	}

	// A relative path is rejected before it reaches the backend and the
	// previous directory stays active.
	prevDir := fb.prefs.CacheDir
	fs.chooseDir = "relative/cache"
	mustClick(t, tt, "更改…")
	waitFor(t, tt, "invalid cache dir notice", func() bool { return tt.HasText("不能使用这个目录") })
	if a.cacheDir.Peek() != prevDir || fb.prefs.CacheDir != prevDir {
		t.Errorf("invalid cache dir should not be saved: signal=%q backend=%q, want %q", a.cacheDir.Peek(), fb.prefs.CacheDir, prevDir)
	}
	mustClick(t, tt, "恢复默认")
	waitFor(t, tt, "reset cache dir", func() bool { return fb.prefs.CacheDir == "" && a.cacheDir.Peek() == "" })
	if tt.HasText("自定义") {
		t.Errorf("default label should return after reset: %q", tt.Texts())
	}
}

func TestSettingsAutoCheckOnLaunch(t *testing.T) {
	old := autoCheckDelay
	autoCheckDelay = 5 * time.Millisecond
	t.Cleanup(func() { autoCheckDelay = old })

	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)
	a.scheduleAutoCheck()
	waitFor(t, tt, "auto check on launch", func() bool { return fb.checks == 1 && !a.checking.Peek() })

	fb2 := fixture()
	fb2.prefs.AutoCheckOnLaunch = false
	a2 := newApp(fb2)
	tt2 := newTestTester(a2)
	a2.scheduleAutoCheck()
	deadline := time.Now().Add(40 * time.Millisecond)
	for time.Now().Before(deadline) {
		tt2.Frame()
		time.Sleep(2 * time.Millisecond)
	}
	if fb2.checks != 0 {
		t.Errorf("auto check ran %d times with the setting off", fb2.checks)
	}
}

const adhocRefusal = "ad-hoc app (no team id) without a verifiable source signature (EdDSA, Ed25519 or digest): refusing automatic install"

func adhocReport() *verify.Report {
	return &verify.Report{OK: false, Checks: []verify.Check{
		{Name: "bundle_id", Status: verify.StatusPass, Detail: "com.acme.tool"},
		{Name: "code_signature", Status: verify.StatusPass, Detail: "valid"},
		{Name: "identity", Status: verify.StatusFail, Detail: adhocRefusal},
	}}
}

func TestContinueAfterAdhocIdentityRefusal(t *testing.T) {
	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)
	const id = "io.github.tancheng33.tingo"

	mustClick(t, tt, "更新到 0.8.1")
	fq := fb.queue
	if fq == nil {
		t.Fatal("single upgrade did not create a queue")
	}
	msg := "verification failed: identity: " + adhocRefusal
	fq.push(engine.QueueTask{BundleID: id, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskWaitingConfirm, Error: msg, Checks: adhocReport()})
	waitFor(t, tt, "first upgrade refused", func() bool { return tt.HasText("继续安装…") })
	if !tt.HasText("更新失败") || !tt.HasText("ad-hoc 签名") {
		t.Errorf("refusal not explained: %q", tt.Texts())
	}

	// Cancelling the alert confirms nothing on the queue.
	mustClick(t, tt, "继续安装…")
	if !tt.HasText("仍然继续安装这个更新？") || !tt.HasText("仍然继续安装") {
		t.Fatalf("confirmation alert not shown: %q", tt.Texts())
	}
	mustClick(t, tt, "取消")
	if ids := fq.confirmedIDs(); len(ids) != 0 {
		t.Fatalf("cancel still confirmed the queue task: %v", ids)
	}
	tt.Frame()
	if a.forceAsk.Peek() {
		t.Error("alert should be closed after cancelling")
	}

	// Confirming asks the queue to re-verify with the identity gate downgraded.
	mustClick(t, tt, "继续安装…")
	mustClick(t, tt, "仍然继续安装")
	waitFor(t, tt, "confirm sent to the queue", func() bool {
		ids := fq.confirmedIDs()
		return len(ids) == 1 && ids[0] == id
	})
	fq.push(engine.QueueTask{BundleID: id, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskReady, Position: 1})
	fq.push(engine.QueueTask{BundleID: id, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskInstalling})
	fq.push(engine.QueueTask{BundleID: id, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskDone, Job: &model.JobResult{Status: model.JobOK}})
	fq.end()
	waitFor(t, tt, "confirmed upgrade finishes", func() bool { return !a.busy.Peek() && a.actFor(id).Stage == "" })
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
}

func TestOtherFailuresDoNotOfferContinue(t *testing.T) {
	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)

	mustClick(t, tt, "更新到 0.8.1")
	fq := fb.queue
	msg := "verification failed: digest: archive sha256 mismatch"
	fq.push(engine.QueueTask{BundleID: "io.github.tancheng33.tingo", Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskFailed, Error: msg})
	fq.end()
	waitFor(t, tt, "hard failure", func() bool { return !a.busy.Peek() && tt.HasText("更新失败") })
	if tt.HasText("继续安装…") {
		t.Errorf("a digest failure must not offer the identity override: %q", tt.Texts())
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
		for _, want := range []string{"更新中心", "Tingo", "FlClash", "2 个更新可用", "全部更新 (2)", "0.6.1 → 0.8.1", "更新记录", "设置"} {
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
	mustClick(t, tt, "设置")
	for _, want := range []string{"设置", "通用", "存储与清理", "权限与助手", "关于与诊断"} {
		if !tt.HasText(want) {
			t.Errorf("settings without database missing %q: %q", want, tt.Texts())
		}
	}
	if tt.HasText("完整自检明细") || tt.HasText("展开") || tt.HasText("自检还没有运行。") {
		t.Errorf("settings should not render a full self-check panel: %q", tt.Texts())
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

	// Cmd+Shift+U upgrades every update through the queue.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyU)
	waitFor(t, tt, "Cmd+Shift+U upgrade all", func() bool { return fb.queue != nil && fb.queue.started && a.busy.Peek() })
	if got := fb.queue.enqueued(); !slices.Equal(got, []string{"io.github.tancheng33.tingo", "com.follow.clash"}) {
		t.Errorf("enqueued = %v", got)
	}
	fb.queue.end()
	waitFor(t, tt, "batch finished", func() bool { return !a.busy.Peek() && a.batchState.Peek() == "" })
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

func TestSettingsClickAppOpensDetail(t *testing.T) {
	a := newApp(fixture())
	tt := newTestTester(a)
	mustClick(t, tt, "设置")
	if a.page.Peek() != pageSettings {
		t.Fatalf("page = %v, want settings", a.page.Peek())
	}
	// Another app: selection and page both follow the click.
	mustClick(t, tt, "FlClash")
	if a.page.Peek() != pageMain || a.selected.Peek() != "com.follow.clash" {
		t.Fatalf("after click: page=%v selected=%q, want main/com.follow.clash", a.page.Peek(), a.selected.Peek())
	}
	if !tt.HasText("更新到 0.9.7") {
		t.Errorf("detail for FlClash did not open: %q", tt.Texts())
	}
	// Already-selected app from settings: still jumps to its detail.
	mustClick(t, tt, "设置")
	if a.page.Peek() != pageSettings {
		t.Fatalf("page = %v, want settings again", a.page.Peek())
	}
	mustClick(t, tt, "FlClash")
	if a.page.Peek() != pageMain || a.selected.Peek() != "com.follow.clash" {
		t.Fatalf("clicking selected row in settings: page=%v selected=%q", a.page.Peek(), a.selected.Peek())
	}
}

func TestSettingsBackupsToggleAndClean(t *testing.T) {
	fb := fixture()
	fb.backupCount = 2
	fb.backupBytes = 3_000_000
	a := newApp(fb)
	tt := newTestTester(a)
	mustClick(t, tt, "设置")
	waitFor(t, tt, "backup usage", func() bool { return tt.HasText("2 份 · 3.0 MB") })

	mustClick(t, tt, "保留旧版本备份")
	waitFor(t, tt, "keep backups saved", func() bool { return fb.prefs.KeepBackups && a.keepBackups.Peek() })

	mustClick(t, tt, "清理备份")
	waitFor(t, tt, "backups cleaned", func() bool { return fb.cleanBackupCalls == 1 && tt.HasText("暂无备份") })
	if fb.backupCount != 0 || fb.backupBytes != 0 {
		t.Errorf("backup usage after clean: count=%d bytes=%d", fb.backupCount, fb.backupBytes)
	}

	// Starting an upgrade passes the toggle through to the engine.
	mustClick(t, tt, "返回更新")
	mustClick(t, tt, "更新到 0.8.1")
	waitFor(t, tt, "upgrade option", func() bool { return fb.queue != nil && fb.queue.started })
	if !fb.queue.opts.KeepBackups {
		t.Errorf("upgrade KeepBackups = false, want true")
	}
	fb.queue.end()
	waitFor(t, tt, "single queue finished", func() bool { return !a.busy.Peek() })
}

func TestNotesFormats(t *testing.T) {
	t.Run("html fragment", func(t *testing.T) {
		fb := fixture()
		st := fb.states["io.github.tancheng33.tingo"]
		st.LatestNotes = `<p style="margin:16px 0 6px 0;font-size:13px;font-weight:500;color:#111">新增</p><ul style="margin:0 0 12px 0;padding-left:20px"><li style="margin:0 0 5px 0">「数据与权限」支持导出、合并恢复备忘</li><li style="margin:0 0 5px 0">网址、文本片段收进对应功能详情</li></ul><p style="margin:16px 0 6px 0;font-size:13px;font-weight:500;color:#111">修复</p><ul><li>文本片段只在实际复制时读取剪贴板</li></ul>`
		fb.states["io.github.tancheng33.tingo"] = st
		a := newApp(fb)
		tt := newTestTester(a)
		for _, want := range []string{"新增", "修复", "「数据与权限」支持导出、合并恢复备忘", "文本片段只在实际复制时读取剪贴板"} {
			if !tt.HasText(want) {
				t.Errorf("html notes missing %q: %q", want, tt.Texts())
			}
		}
		for _, raw := range []string{"<p", "<ul", "<li", "style=", "padding-left"} {
			for _, text := range tt.Texts() {
				if strings.Contains(text, raw) {
					t.Errorf("raw HTML %q leaked into text: %q", raw, text)
				}
			}
		}
	})

	t.Run("html document", func(t *testing.T) {
		fb := fixture()
		st := fb.states["io.github.tancheng33.tingo"]
		st.LatestNotes = "<meta charset=\"utf-8\">\n<style>\n  body { color: red; }\n  h3 { font-weight: 600; }\n</style>\n<div><h3>Highlights</h3><ul><li><b>Faster sync.</b> Single pass parsing.</li><li>Close panels with Esc.</li></ul></div>"
		fb.states["io.github.tancheng33.tingo"] = st
		a := newApp(fb)
		tt := newTestTester(a)
		for _, want := range []string{"Highlights", "Faster sync.", "Close panels with Esc."} {
			if !tt.HasText(want) {
				t.Errorf("html document notes missing %q: %q", want, tt.Texts())
			}
		}
		for _, raw := range []string{"<meta", "<style", "color: red", "<li"} {
			for _, text := range tt.Texts() {
				if strings.Contains(text, raw) {
					t.Errorf("raw document text %q leaked: %q", raw, text)
				}
			}
		}
	})

	t.Run("plain text", func(t *testing.T) {
		fb := fixture()
		st := fb.states["io.github.tancheng33.tingo"]
		st.LatestNotes = "Save and reuse your favorite Camera Raw looks with presets.\nTabs and buttons stay put when you resize the window."
		fb.states["io.github.tancheng33.tingo"] = st
		a := newApp(fb)
		tt := newTestTester(a)
		if !tt.HasText("Tabs and buttons stay put when you resize the window.") {
			t.Errorf("plain text notes missing second line: %q", tt.Texts())
		}
	})

	t.Run("url link", func(t *testing.T) {
		fb := fixture()
		st := fb.states["io.github.tancheng33.tingo"]
		st.LatestNotes = "https://example.com/release-notes?v=2"
		fb.states["io.github.tancheng33.tingo"] = st
		a := newApp(fb)
		tt := newTestTester(a)
		if !tt.HasText("这个版本的更新说明发布在网页上") {
			t.Fatalf("url notes callout missing: %q", tt.Texts())
		}
		mustClick(t, tt, "查看更新说明")
		if urls := tt.OpenedURLs(); len(urls) != 1 || urls[0] != "https://example.com/release-notes?v=2" {
			t.Fatalf("OpenedURLs = %q, want the release notes URL", urls)
		}
	})

	t.Run("markdown with html details", func(t *testing.T) {
		fb := fixture()
		st := fb.states["io.github.tancheng33.tingo"]
		st.LatestNotes = "## 更新\n\n- 主项修复\n\n<details><summary>更多</summary><p>隐藏内容</p></details>"
		fb.states["io.github.tancheng33.tingo"] = st
		a := newApp(fb)
		tt := newTestTester(a)
		for _, want := range []string{"更新", "主项修复", "更多", "隐藏内容"} {
			if !tt.HasText(want) {
				t.Errorf("mixed notes missing %q: %q", want, tt.Texts())
			}
		}
		for _, text := range tt.Texts() {
			if strings.Contains(text, "<details") || strings.Contains(text, "<summary") {
				t.Errorf("raw details HTML leaked: %q", text)
			}
		}
	})
}

func TestSettingsAppearanceMode(t *testing.T) {
	fb := fixture()
	fs := &fakeSys{}
	a := newApp(fb)
	a.sys = fs
	tt := newTestTester(a)
	mustClick(t, tt, "设置")
	for _, want := range []string{"外观", "跟随系统", "白天", "黑夜"} {
		if !tt.HasText(want) {
			t.Fatalf("settings page missing %q: %q", want, tt.Texts())
		}
	}

	// Dark applies at once to the live theme, native chrome and settings.
	mustClick(t, tt, "黑夜")
	waitFor(t, tt, "dark appearance applied", func() bool {
		return fb.prefs.Appearance == settings.AppearanceDark && a.appearanceMode == settings.AppearanceDark && a.ctx.Theme().Dark
	})
	if len(fs.appearances) == 0 || fs.appearances[len(fs.appearances)-1] != settings.AppearanceDark {
		t.Errorf("native appearances = %v, want last dark", fs.appearances)
	}

	// Light overrides a dark OS appearance.
	mustClick(t, tt, "白天")
	waitFor(t, tt, "light appearance applied", func() bool {
		return fb.prefs.Appearance == settings.AppearanceLight && !a.ctx.Theme().Dark
	})
	if len(fs.appearances) == 0 || fs.appearances[len(fs.appearances)-1] != settings.AppearanceLight {
		t.Errorf("native appearances = %v, want last light", fs.appearances)
	}

	// Follow system returns to the OS appearance.
	tt.SetDark(true)
	mustClick(t, tt, "跟随系统")
	waitFor(t, tt, "system appearance follows dark OS", func() bool {
		return fb.prefs.Appearance == settings.AppearanceSystem && a.ctx.Theme().Dark
	})
	if len(fs.appearances) == 0 || fs.appearances[len(fs.appearances)-1] != settings.AppearanceSystem {
		t.Errorf("native appearances = %v, want last system", fs.appearances)
	}
}

func TestSettingsDarkPreferenceAppliesOnOpen(t *testing.T) {
	fb := fixture()
	fb.prefs.Appearance = settings.AppearanceDark
	a := newApp(fb)
	tt := ui.NewTester(a.view, 1000, 700)
	tt.Frame()
	if !a.ctx.Theme().Dark {
		t.Fatal("saved dark appearance should theme the window on the first frame")
	}
	if a.appearance.Peek() != 2 {
		t.Fatalf("appearance signal = %d, want dark", a.appearance.Peek())
	}
}

func TestSettingsUseSystemProxy(t *testing.T) {
	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)
	mustClick(t, tt, "设置")
	if !tt.HasText("使用系统代理") {
		t.Fatalf("settings page missing proxy toggle: %q", tt.Texts())
	}
	mustClick(t, tt, "使用系统代理")
	waitFor(t, tt, "proxy off saved", func() bool { return !fb.prefs.UseSystemProxy && !a.useSystemProxy.Peek() })
	mustClick(t, tt, "使用系统代理")
	waitFor(t, tt, "proxy on saved", func() bool { return fb.prefs.UseSystemProxy && a.useSystemProxy.Peek() })

	fb.saveErr = errors.New("disk full")
	mustClick(t, tt, "使用系统代理")
	waitFor(t, tt, "proxy save failure", func() bool { return tt.HasText("保存设置失败：disk full") })
	if !a.useSystemProxy.Peek() {
		t.Error("proxy switch should revert after a failed save")
	}
}

func TestSingleUpgradePauseResumeAndCancel(t *testing.T) {
	fb := fixture()
	const id = "com.follow.clash"
	a := newApp(fb)
	tt := newTestTester(a)

	mustClick(t, tt, "FlClash")
	mustClick(t, tt, "更新到 0.9.7")
	fq := fb.queue
	if fq == nil || !fq.started {
		t.Fatal("single upgrade did not create and start a queue")
	}
	fq.push(engine.QueueTask{BundleID: id, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskDownloading, Done: 20_000_000, Total: 46_000_000})
	waitFor(t, tt, "download progress and controls", func() bool {
		return tt.HasText("正在下载…") && tt.HasText("暂停") && tt.HasText("取消更新")
	})
	mustClick(t, tt, "暂停")
	waitFor(t, tt, "pause sent to the queue", func() bool {
		ids := fq.pausedTasks()
		return len(ids) == 1 && ids[0] == id
	})
	fq.push(engine.QueueTask{BundleID: id, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskPausing, Done: 20_000_000, Total: 46_000_000})
	fq.push(engine.QueueTask{BundleID: id, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskPaused, Done: 20_000_000, Total: 46_000_000})
	waitFor(t, tt, "paused state", func() bool {
		act := a.actFor(id)
		return act.Stage == "paused" && act.Done == 20_000_000 && act.Total == 46_000_000 &&
			a.busy.Peek() && tt.HasText("已暂停") && tt.HasText("继续下载") && tt.HasText("取消更新")
	})

	mustClick(t, tt, "继续下载")
	waitFor(t, tt, "resume sent to the queue", func() bool {
		ids := fq.resumedTasks()
		return len(ids) == 1 && ids[0] == id
	})
	fq.push(engine.QueueTask{BundleID: id, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskDownloading, Done: 30_000_000, Total: 46_000_000})
	waitFor(t, tt, "downloading again after resume", func() bool { return a.actFor(id).Stage == "downloading" && !tt.HasText("已暂停") })
	fq.push(engine.QueueTask{BundleID: id, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskDone, Job: &model.JobResult{Status: model.JobOK}})
	fq.end()
	waitFor(t, tt, "resumed upgrade to finish", func() bool { return !a.busy.Peek() && a.actFor(id).Stage == "" })
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}

	// Cancelling a paused download cancels the queue task and clears the
	// activity once the empty queue ends.
	fb2 := fixture()
	a2 := newApp(fb2)
	tt2 := newTestTester(a2)
	mustClick(t, tt2, "FlClash")
	mustClick(t, tt2, "更新到 0.9.7")
	fq2 := fb2.queue
	fq2.push(engine.QueueTask{BundleID: id, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskPaused, Done: 10, Total: 100})
	waitFor(t, tt2, "paused before cancel", func() bool { return a2.actFor(id).Stage == "paused" && tt2.HasText("取消更新") })
	mustClick(t, tt2, "取消更新")
	waitFor(t, tt2, "cancel sent to the queue", func() bool {
		ids := fq2.canceledTasks()
		return len(ids) == 1 && ids[0] == id
	})
	fq2.push(engine.QueueTask{BundleID: id, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskCanceled})
	fq2.end()
	waitFor(t, tt2, "paused cancel clears state", func() bool {
		return !a2.busy.Peek() && a2.actFor(id).Stage == ""
	})
}

func TestSingleUpgradeCancelWhileDownloading(t *testing.T) {
	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)
	const id = "com.follow.clash"
	mustClick(t, tt, "FlClash")
	mustClick(t, tt, "更新到 0.9.7")
	fq := fb.queue
	fq.push(engine.QueueTask{BundleID: id, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskDownloading, Done: 25, Total: 100})
	waitFor(t, tt, "cancel button", func() bool { return tt.HasText("取消更新") && a.actFor(id).Stage == "downloading" })
	mustClick(t, tt, "取消更新")
	waitFor(t, tt, "cancel sent to the queue", func() bool {
		ids := fq.canceledTasks()
		return len(ids) == 1 && ids[0] == id
	})
	fq.push(engine.QueueTask{BundleID: id, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskCanceling})
	waitFor(t, tt, "canceling shown", func() bool { return a.actFor(id).Stage == "canceling" && tt.HasText("正在取消…") })
	fq.push(engine.QueueTask{BundleID: id, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskCanceled})
	fq.end()
	waitFor(t, tt, "cancelled", func() bool {
		return !a.busy.Peek() && a.actFor(id).Stage == ""
	})
}

func TestFinishedAppsLeaveUpdatesWhileBatchStillRuns(t *testing.T) {
	const tingo, clash = "io.github.tancheng33.tingo", "com.follow.clash"
	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)

	mustClick(t, tt, "全部更新 (2)")
	fq := fb.queue
	if fq == nil {
		t.Fatal("全部更新 did not create a queue")
	}
	fq.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskDownloading, Done: 1_000_000, Total: 14_600_000})
	fq.push(engine.QueueTask{BundleID: clash, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskDownloading, Done: 2_000_000, Total: 14_600_000})
	waitFor(t, tt, "both downloading", func() bool {
		return a.actFor(tingo).Stage == "downloading" && a.actFor(clash).Stage == "downloading"
	})

	// While an app is downloading, its detail page must not claim that some
	// other app is being updated.
	if tt.HasText("正在更新其他 App…") {
		t.Errorf("detail shows the misleading other-app hint: %q", tt.Texts())
	}

	// Tingo finishes installing while FlClash is still downloading: it must
	// leave 「可更新」 at once, not wait for the whole batch to end.
	fb.apps[0].ShortVersion = "0.8.1"
	fb.states[tingo] = store.AppState{Source: "github", LastCheckedAt: testCheckedAt}
	fq.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskDone, Job: &model.JobResult{Status: model.JobOK}})
	waitFor(t, tt, "tingo leaves updates right away", func() bool {
		rows := a.visibleRows()
		return len(rows) == 1 && rows[0].BundleID == clash && a.pendingCount() == 1 &&
			tt.HasText("1 个更新可用") && a.busy.Peek() && a.batchState.Peek() == "running" &&
			a.actFor(clash).Stage == "downloading"
	})
	if a.selected.Peek() != clash {
		t.Errorf("selected = %q, want FlClash, the only update left", a.selected.Peek())
	}
	if tt.HasText("正在更新其他 App…") {
		t.Errorf("detail shows the misleading other-app hint after one app finished: %q", tt.Texts())
	}

	fb.apps[1].ShortVersion = "0.9.7"
	fb.states[clash] = store.AppState{Source: "github", LastCheckedAt: testCheckedAt}
	fq.push(engine.QueueTask{BundleID: clash, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskDone, Job: &model.JobResult{Status: model.JobOK}})
	fq.end()
	waitFor(t, tt, "batch finished", func() bool {
		return !a.busy.Peek() && a.batchState.Peek() == "" && a.pendingCount() == 0
	})
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
}

func TestBatchPauseResumeAndCancelAll(t *testing.T) {
	const tingo, clash = "io.github.tancheng33.tingo", "com.follow.clash"
	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)

	mustClick(t, tt, "全部更新 (2)")
	fq := fb.queue
	if fq == nil {
		t.Fatal("全部更新 did not create a queue")
	}
	waitFor(t, tt, "batch running", func() bool {
		return a.busy.Peek() && a.batchState.Peek() == "running" && tt.HasText("暂停全部") && tt.HasText("取消全部")
	})
	fq.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskDownloading, Done: 7_000_000, Total: 14_600_000})
	waitFor(t, tt, "first item downloading", func() bool {
		act := a.actFor(tingo)
		return act.Stage == "downloading" && act.Done == 7_000_000 && act.Total == 14_600_000
	})

	mustClick(t, tt, "暂停全部")
	if paused, _, _, _ := fq.counts(); paused != 1 {
		t.Fatalf("PauseAll calls = %d, want 1", paused)
	}
	// Downloads wind down asynchronously: the header still says 暂停中 until
	// the queue reports the task paused.
	waitFor(t, tt, "pausing", func() bool { return a.batchState.Peek() == "pausing" })
	fq.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskPaused, Done: 7_000_000, Total: 14_600_000})
	fq.push(engine.QueueTask{BundleID: clash, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskPaused})
	waitFor(t, tt, "batch paused", func() bool {
		act := a.actFor(tingo)
		return a.batchState.Peek() == "paused" && act.Stage == "paused" && act.Done == 7_000_000 &&
			act.Total == 14_600_000 && tt.HasText("继续全部") && tt.HasText("取消全部")
	})

	mustClick(t, tt, "继续全部")
	waitFor(t, tt, "batch resumed", func() bool {
		_, resumed, _, _ := fq.counts()
		return resumed == 1 && a.batchState.Peek() == "running" && !tt.HasText("继续全部")
	})
	fq.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskDone, Job: &model.JobResult{Status: model.JobOK}})
	fq.push(engine.QueueTask{BundleID: clash, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskDone, Job: &model.JobResult{Status: model.JobOK}})
	fq.end()
	waitFor(t, tt, "batch finished", func() bool {
		return !a.busy.Peek() && a.batchState.Peek() == "" && a.actFor(tingo).Stage == "" && a.actFor(clash).Stage == ""
	})

	// Pausing and then cancelling all drops both paused tasks.
	fb2 := fixture()
	a2 := newApp(fb2)
	tt2 := newTestTester(a2)
	mustClick(t, tt2, "全部更新 (2)")
	fq2 := fb2.queue
	fq2.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskDownloading, Done: 1, Total: 2})
	waitFor(t, tt2, "batch2 downloading", func() bool { return a2.busy.Peek() && a2.actFor(tingo).Stage == "downloading" })
	mustClick(t, tt2, "暂停全部")
	fq2.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskPaused, Done: 1, Total: 2})
	fq2.push(engine.QueueTask{BundleID: clash, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskPaused})
	waitFor(t, tt2, "batch2 paused", func() bool { return a2.batchState.Peek() == "paused" && tt2.HasText("取消全部") })
	mustClick(t, tt2, "取消全部")
	waitFor(t, tt2, "batch2 canceling", func() bool {
		_, _, canceled, _ := fq2.counts()
		return canceled == 1 && a2.batchState.Peek() == "canceling"
	})
	fq2.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskCanceled})
	fq2.push(engine.QueueTask{BundleID: clash, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskCanceled})
	waitFor(t, tt2, "batch2 tasks canceled", func() bool {
		return a2.actFor(tingo).Stage == "canceled" && a2.actFor(clash).Stage == "canceled"
	})
	fq2.end()
	waitFor(t, tt2, "batch2 cancelled", func() bool {
		return !a2.busy.Peek() && a2.batchState.Peek() == "" && a2.actFor(tingo).Stage == "" && a2.actFor(clash).Stage == ""
	})
	if a2.pendingCount() != 2 {
		t.Errorf("pending after cancel = %d, want 2", a2.pendingCount())
	}

	// Cancelling while apps download also stops the queue.
	fb3 := fixture()
	a3 := newApp(fb3)
	tt3 := newTestTester(a3)
	mustClick(t, tt3, "全部更新 (2)")
	fq3 := fb3.queue
	fq3.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskDownloading, Done: 1, Total: 2})
	waitFor(t, tt3, "batch3 downloading", func() bool { return a3.busy.Peek() && a3.actFor(tingo).Stage == "downloading" })
	mustClick(t, tt3, "取消全部")
	waitFor(t, tt3, "batch3 canceling", func() bool {
		_, _, canceled, _ := fq3.counts()
		return canceled == 1 && a3.batchState.Peek() == "canceling"
	})
	fq3.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskCanceled})
	fq3.push(engine.QueueTask{BundleID: clash, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskCanceled})
	fq3.end()
	waitFor(t, tt3, "batch3 cancelled", func() bool {
		return !a3.busy.Peek() && a3.batchState.Peek() == "" && a3.actFor(tingo).Stage == "" && a3.actFor(clash).Stage == ""
	})
}

func TestContinueDuringRunningBatchConfirmsQueueTask(t *testing.T) {
	const tingo, clash = "io.github.tancheng33.tingo", "com.follow.clash"
	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)

	mustClick(t, tt, "全部更新 (2)")
	fq := fb.queue
	if fq == nil {
		t.Fatal("全部更新 did not create a queue")
	}
	// FlClash downloads in the background while Tingo stops at the ad-hoc
	// identity gate.
	fq.push(engine.QueueTask{BundleID: clash, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskDownloading, Done: 20_000_000, Total: 46_000_000})
	fq.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskWaitingConfirm, Error: "verification failed: identity: " + adhocRefusal})
	mustClick(t, tt, "Tingo")
	waitFor(t, tt, "failed app detail", func() bool { return tt.HasText("继续安装…") && a.busy.Peek() && !a.forceAsk.Peek() })
	if !tt.HasText("取消全部") {
		t.Errorf("batch controls should stay while a task waits for confirmation: %q", tt.Texts())
	}
	mustClick(t, tt, "继续安装…")
	if !tt.HasText("仍然继续安装这个更新？") {
		t.Fatalf("clicking continue during batch did not open the alert: %q", tt.Texts())
	}
	mustClick(t, tt, "仍然继续安装")
	waitFor(t, tt, "confirm sent to the queue", func() bool {
		_, _, _, confirmed := fq.counts()
		return len(confirmed) == 1 && confirmed[0] == tingo && a.busy.Peek()
	})
	// The confirmed task re-verifies and joins the install line in place.
	fq.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskVerifying})
	fq.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskReady, Position: 1})
	waitFor(t, tt, "ready in line", func() bool {
		act := a.actFor(tingo)
		return act.Stage == "ready" && act.Position == 1 && tt.HasText("校验通过，等待安装 · 第 1 位") && a.busy.Peek()
	})
	fq.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskInstalling})
	fq.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskDone, Job: &model.JobResult{Status: model.JobOK}})
	fq.push(engine.QueueTask{BundleID: clash, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskDone, Job: &model.JobResult{Status: model.JobOK}})
	fq.end()
	waitFor(t, tt, "batch finished", func() bool {
		return !a.busy.Peek() && a.batchState.Peek() == "" && a.actFor(tingo).Stage == ""
	})
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
}

func TestAppStoreAndManagedRows(t *testing.T) {
	apps := []model.InstalledApp{
		{BundleID: "com.example.mas", Name: "MAS App", Path: "/Applications/MAS App.app", ShortVersion: "1.0", AppStore: true},
		{BundleID: "com.example.setapp", Name: "Setapp App", Path: "/Applications/Setapp App.app", ShortVersion: "1.0", ManagedBy: "Setapp", SparkleFeed: "https://example.com/feed.xml"},
		{BundleID: "com.example.homebrew", Name: "Brew App", Path: "/Applications/Brew App.app", ShortVersion: "1.0"},
		{BundleID: "com.example.override", Name: "Override App", Path: "/Applications/Override App.app", ShortVersion: "1.0"},
	}
	states := map[string]store.AppState{
		"com.example.mas": {
			LatestVersion: "2.0", LatestURL: "https://apps.apple.com/cn/app/id42",
			Source: "appstore", LastCheckedAt: testCheckedAt,
		},
		"com.example.setapp": {LatestVersion: "9.0", Source: "sparkle", LastCheckedAt: testCheckedAt},
		"com.example.homebrew": {
			LatestVersion: "3.0", LatestURL: "https://example.com/Brew-3.dmg",
			Source: "homebrew", LastCheckedAt: testCheckedAt,
		},
	}
	overrides := []model.SourceOverride{{BundleID: "com.example.override", Kind: model.SourceGitHub, Value: "acme/app", Asset: `\.dmg$`}}
	rows := buildRows(apps, states, nil, nil, overrides)
	if len(rows) != 4 {
		t.Fatalf("rows = %d", len(rows))
	}
	byID := map[string]row{}
	for _, r := range rows {
		byID[r.BundleID] = r
	}
	if r := byID["com.example.mas"]; r.Kind != model.SourceAppStore || r.Source != "App Store" || r.Status != statusUpdate ||
		r.LatestURL != "https://apps.apple.com/cn/app/id42" || updateButtonLabel(r) != "在 App Store 更新" {
		t.Errorf("mas row = %+v", r)
	}
	if r := byID["com.example.setapp"]; r.Status != statusUnchecked || r.ManagedBy != "Setapp" || r.Source != "" || r.Err != "" {
		t.Errorf("managed row = %+v", r)
	}
	if r := byID["com.example.homebrew"]; r.Kind != model.SourceHomebrew || r.Source != "Homebrew" || r.Status != statusUpdate {
		t.Errorf("homebrew fallback row = %+v", r)
	}
	if r := byID["com.example.override"]; r.Kind != model.SourceGitHub || r.Source != "GitHub" || r.Status != statusUnchecked || !r.Overridden {
		t.Errorf("override row = %+v", r)
	}
	if r := byID["com.example.homebrew"]; r.Overridden {
		t.Errorf("non-overridden row marked overridden: %+v", r)
	}
	// A failed check saved in the store stays an error after a reload instead
	// of being mistaken for up to date.
	failedRows := buildRows(
		[]model.InstalledApp{{BundleID: "com.example.failed", Name: "Failed", Path: "/Applications/Failed.app", ShortVersion: "1.0", AppStore: true}},
		map[string]store.AppState{"com.example.failed": {Source: "appstore", LastError: "App Store 没有找到 com.example.failed", LastCheckedAt: testCheckedAt}},
		nil, nil, nil,
	)
	if len(failedRows) != 1 || failedRows[0].Status != statusError || failedRows[0].Err == "" {
		t.Errorf("persisted error row = %+v", failedRows)
	}

	// App Store updates are handed to the store and excluded from 全部更新;
	// managed apps are refused before touching the backend.
	fb := &fakeBackend{
		prefs:  settings.Default(),
		apps:   apps,
		states: states,
	}
	a := newApp(fb)
	if a.pendingCount() != 2 {
		t.Errorf("pendingCount = %d, want 2", a.pendingCount())
	}
	if a.upgradableCount() != 1 {
		t.Errorf("upgradableCount = %d, want 1 (only Homebrew)", a.upgradableCount())
	}
	a.startUpgrade("com.example.mas")
	a.startUpgrade("com.example.setapp")
	if fb.queue != nil || len(fb.upgrades) != 0 {
		t.Errorf("handoff/managed apps started upgrades: queue=%v upgrades=%v", fb.queue, fb.upgrades)
	}

	tt := newTestTester(a)
	if !tt.HasText("在 App Store 更新") || !tt.HasText("App Store") {
		t.Errorf("App Store action missing: %q", tt.Texts())
	}
	mustClick(t, tt, "全部")
	mustClick(t, tt, "Setapp App")
	if !tt.HasText("由 Setapp 管理") || !tt.HasText("外部管理") {
		t.Errorf("managed status missing: %q", tt.Texts())
	}
}

func TestSourceLabelOnlyWhenRelevant(t *testing.T) {
	t.Run("manual override names the source", func(t *testing.T) {
		fb := &fakeBackend{
			prefs: settings.Default(),
			apps: []model.InstalledApp{
				{BundleID: "com.example.override", Name: "Override App", Path: "/Applications/Override App.app", ShortVersion: "1.0"},
			},
			overrides: []model.SourceOverride{{BundleID: "com.example.override", Kind: model.SourceGitHub, Value: "acme/app", Asset: `\.dmg$`}},
		}
		a := newApp(fb)
		tt := newTestTester(a)
		mustClick(t, tt, "全部")
		mustClick(t, tt, "Override App")
		if !tt.HasText("手动指定 · GitHub") {
			t.Errorf("override source chip missing: %q", tt.Texts())
		}
		if tt.HasText("GitHub Releases") {
			t.Errorf("override still shows technical source label: %q", tt.Texts())
		}
	})

	t.Run("failed check shows the source that failed", func(t *testing.T) {
		fb := &fakeBackend{
			prefs: settings.Default(),
			apps: []model.InstalledApp{
				{BundleID: "com.example.fail", Name: "Fail App", Path: "/Applications/Fail App.app", ShortVersion: "1.0"},
			},
			states: map[string]store.AppState{
				"com.example.fail": {Source: "sparkle", LastError: "the feed is unreachable", LastCheckedAt: testCheckedAt},
			},
		}
		a := newApp(fb)
		tt := newTestTester(a)
		mustClick(t, tt, "全部")
		mustClick(t, tt, "Fail App")
		if !tt.HasText("检查失败") || !tt.HasText("Sparkle 更新源") {
			t.Errorf("failed check source chip missing: %q", tt.Texts())
		}
	})
}

func TestOtherAppsCanJoinAndSkipWhileUpgrading(t *testing.T) {
	const tingo, clash = "io.github.tancheng33.tingo", "com.follow.clash"
	fb := fixture()
	a := newApp(fb)
	tt := newTestTester(a)

	// A single-app upgrade starts its own queue and downloads FlClash.
	mustClick(t, tt, "FlClash")
	mustClick(t, tt, "更新到 0.9.7")
	fq := fb.queue
	if fq == nil || !fq.started {
		t.Fatal("single upgrade did not create and start a queue")
	}
	fq.push(engine.QueueTask{BundleID: clash, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskDownloading, Done: 1, Total: 2})
	waitFor(t, tt, "clash downloading", func() bool { return a.actFor(clash).Stage == "downloading" && a.busy.Peek() })

	// While it downloads, another app can still skip its version and undo it.
	mustClick(t, tt, "Tingo")
	waitFor(t, tt, "tingo detail", func() bool { return tt.HasText("更新到 0.8.1") && tt.HasText("跳过此版本") })
	mustClick(t, tt, "跳过此版本")
	waitFor(t, tt, "tingo skipped while clash downloads", func() bool {
		return slices.Equal(fb.skipped, []string{tingo}) && a.actFor(clash).Stage == "downloading"
	})
	mustClick(t, tt, "已跳过")
	mustClick(t, tt, "Tingo")
	waitFor(t, tt, "tingo skipped detail", func() bool { return tt.HasText("取消跳过") && tt.HasText("这个版本已被跳过") })
	mustClick(t, tt, "取消跳过")
	waitFor(t, tt, "tingo unskipped", func() bool {
		return slices.Equal(fb.cleared, []string{tingo}) && a.actFor(clash).Stage == "downloading"
	})

	// The update button is live too: clicking it joins the running queue and
	// both apps download side by side.
	mustClick(t, tt, "可更新")
	mustClick(t, tt, "Tingo")
	waitFor(t, tt, "tingo detail again", func() bool { return tt.HasText("更新到 0.8.1") })
	mustClick(t, tt, "更新到 0.8.1")
	waitFor(t, tt, "tingo joined the queue", func() bool {
		return slices.Equal(fq.enqueued(), []string{clash, tingo}) && a.actFor(tingo).Stage == "queued" && a.busy.Peek()
	})
	if a.batchState.Peek() != "" {
		t.Errorf("joined single queue turned into a batch: %q", a.batchState.Peek())
	}
	fq.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskDownloading, Done: 1, Total: 4})
	waitFor(t, tt, "both downloading", func() bool {
		return a.actFor(tingo).Stage == "downloading" && a.actFor(clash).Stage == "downloading"
	})
	fq.push(engine.QueueTask{BundleID: tingo, Name: "Tingo", From: "0.6.1", To: "0.8.1", State: engine.TaskDone, Job: &model.JobResult{Status: model.JobOK}})
	fq.push(engine.QueueTask{BundleID: clash, Name: "FlClash", From: "0.9.6", To: "0.9.7", State: engine.TaskDone, Job: &model.JobResult{Status: model.JobOK}})
	fq.end()
	waitFor(t, tt, "both finished", func() bool {
		return !a.busy.Peek() && a.actFor(tingo).Stage == "" && a.actFor(clash).Stage == ""
	})
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
}
