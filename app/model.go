// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/gexiaosen/farrier/internal/check"
	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/engine"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/settings"
	"github.com/gexiaosen/farrier/internal/store"
	"github.com/gexiaosen/farrier/internal/version"
	"github.com/gexiaosen/farrier/recipes"
)

// status is what the window knows about one app's updates.
type status string

const (
	statusUnchecked status = "unchecked" // has a source, never checked
	statusUpToDate  status = "up_to_date"
	statusUpdate    status = "update"
	statusSkipped   status = "skipped"
	statusError     status = "error"
)

// row is one app as the window shows it.
type row struct {
	BundleID    string
	Name        string
	Path        string // installed .app bundle or AppImage, for its icon
	IconPath    string // resolved desktop icon path on Linux
	Installed   string
	Latest      string
	LatestURL   string // release / store handoff URL of the pending update
	Size        int64
	Format      string           // installed app format: "" for macOS app bundle, "appimage", "exe", "win32"
	InstallKind string           // Windows installer kind: "msi", "nsis", "inno"
	Kind        model.SourceKind // effective source kind, "" when none
	Source      string           // display name: "Sparkle", "GitHub", "App Store", ...
	Overridden  bool             // a manual source override wins for this app
	ManagedBy   string           // "Setapp", "Adobe Creative Cloud", ... when externally updated
	AutoInstall bool             // Farrier can install this update itself
	Notes       string
	Status      status
	Err         string
	CheckedAt   int64 // unix seconds of the app's last check, 0 if never
}

// activity is what an upgrade of one app is doing right now.
type activity struct {
	Stage  string // "queued", "checking", "downloading", "pausing", "paused", "verifying", "ready", "installing", "canceling", "canceled", "done", "failed"
	Detail string
	Done   int64
	Total  int64
	// Position is the 1-based place in the batch install line while Stage is
	// "ready"; zero otherwise.
	Position int
	Err      string
	RawErr   string // original engine error, used only for a local issue draft
	// CanContinue marks an ad-hoc identity refusal the user may explicitly
	// override to install this update anyway.
	CanContinue bool
}

// selfUpdateState is the last result of checking Farrier's own GitHub
// release. Checking and installation progress live in selfChecking and the
// activity map under engine.SelfBundleID.
type selfUpdateState struct {
	Checked   bool
	Available bool
	Latest    string
	Size      int64
	Err       string
}

func selfStateEqual(a, b selfUpdateState) bool { return a == b }

// page is which of the window's pages shows in the main area.
type page int

const (
	pageMain page = iota
	pageHistory
	pageSettings
)

// sortMode orders the app list. The default keeps the scan order.
const (
	sortDefault = iota
	sortName
	sortStatus
	sortSize
)

// sortLabels is the single source for the sort button and its menu, so the
// button always reads exactly like the chosen rule.
var sortLabels = [4]string{"默认排序", "按名称", "按状态", "按体积"}

// defaultSortDesc picks the natural direction of a rule when it is first
// chosen: names and status go A→Z / needs-attention-first, size starts with
// the largest update package. Choosing the current rule again flips it.
func defaultSortDesc(mode int) bool { return mode == sortSize }

// backend is what the window needs from the app core; *engine.Engine
// implements it, tests use a fake.
type backend interface {
	Apps() ([]model.InstalledApp, error)
	States() (map[string]store.AppState, error)
	Scan() (int, error)
	Overrides() ([]model.SourceOverride, error)
	Check(ctx context.Context) ([]check.Result, error)
	Upgrade(ctx context.Context, app model.InstalledApp, opts engine.UpgradeOptions) (engine.UpgradeResult, error)
	NewQueue(opts engine.QueueOptions) engine.QueueHandle
	CheckSelf(ctx context.Context, current string) (engine.SelfUpdateInfo, error)
	UpgradeSelf(ctx context.Context, current string, opts engine.UpgradeOptions) (engine.UpgradeResult, error)
	Skip(bundleID string) (string, error)
	ClearSkip(bundleID string) error
	RecipeList() []recipes.Recipe
	Doctor() []engine.DoctorCheck
	History(bundleID string, limit int) ([]store.HistoryEntry, error)
	HistoryAll(limit int) ([]store.HistoryEntry, error)
	Settings() settings.Settings
	SaveSettings(settings.Settings) error
	CacheUsage() (int64, error)
	CleanCache() (int64, error)
	CleanAppCache(bundleID string) (int64, error)
	BackupUsage() (int, int64)
	CleanBackups() (int64, error)
}

// app is the window's state, in signals: what the elements show follows
// them as they change.
type app struct {
	b       backend
	ctx     *ui.Context
	win     window
	mygoWin *mygo.Window
	sys     system // desktop integration; nil in headless tests unless faked
	version string // app version, filled before Run; empty in tests

	installed *ui.Signal[[]model.InstalledApp]
	rows      *ui.Signal[[]row]
	checkErrs *ui.Signal[map[string]string]
	selected  *ui.Signal[string]
	tab       *ui.Signal[int]
	page      *ui.Signal[page]
	checking  *ui.Signal[bool]
	busy      *ui.Signal[bool]
	act       *ui.Signal[map[string]activity]
	checkedAt *ui.Signal[int64]
	notice    *ui.Signal[string]
	query     *ui.Signal[string]
	sortBy    *ui.Signal[int]
	sortDesc  *ui.Signal[bool]

	permStatus   *ui.Signal[string]
	permDetail   *ui.Signal[string]
	helperStatus *ui.Signal[string]
	helperDetail *ui.Signal[string]
	checks       *ui.Signal[[]engine.DoctorCheck]

	hist    *ui.Signal[[]store.HistoryEntry] // history of the selected app
	allHist *ui.Signal[[]store.HistoryEntry] // history across every app

	// Settings page state.
	appearance      *ui.Signal[int] // 0 follows the OS, 1 light, 2 dark
	useSystemProxy  *ui.Signal[bool]
	appearanceMode  settings.Appearance // active appearance, mirrored to the OS
	autoCheck       *ui.Signal[bool]
	relaunch        *ui.Signal[bool]
	launchAtLogin   *ui.Signal[bool]
	cacheDir        *ui.Signal[string] // custom override; "" means default
	cachePath       *ui.Signal[string] // effective directory shown to the user
	cacheBytes      *ui.Signal[int64]
	keepBackups     *ui.Signal[bool]   // keep the last previous-version backup
	dlConcurrency   *ui.Signal[int]    // effective apps downloading at the same time
	dlConnections   *ui.Signal[int]    // effective total download threads shared by all tasks
	dlTasksOpen     *ui.Signal[bool]   // 同时下载任务数 dropdown open
	dlThreadsOpen   *ui.Signal[bool]   // 下载线程数 dropdown open
	actRev          map[string]uint64  // last queue snapshot revision applied per app
	queue           engine.QueueHandle // active batch queue, nil outside a batch
	batchIDs        map[string]bool    // apps owned by the active batch queue (main thread only)
	backupCount     *ui.Signal[int]    // previous-version backups on disk
	backupBytes     *ui.Signal[int64]
	forceAsk        *ui.Signal[bool]   // ad-hoc override confirmation dialog
	forceTarget     *ui.Signal[string] // app whose update waits for confirmation
	pendingContinue string             // app queued to retry after the current busy work

	// Farrier's own update check, shown in Settings → About.
	selfUpdate   *ui.Signal[selfUpdateState]
	selfChecking *ui.Signal[bool]

	runMu      sync.Mutex
	activeRun  *upgradeRun        // current single upgrade, for pause/cancel
	batchState *ui.Signal[string] // "", "running", "pausing", "paused", "canceling"

	md markdownOptions

	// iconCache maps an installed bundle path to its decoded icon (nil when
	// the bundle has no readable icon, so the monogram fallback stays).
	iconCache map[string]*ui.Bitmap
}

// window is the part of *mygo.Window the app uses (nil when headless).
type window interface {
	Show()
	Focus()
}

// newApp builds the window state and loads what the store knows. b may be
// nil when the database could not be opened; the window then only shows
// the error.
func newApp(b backend) *app {
	a := &app{
		b:            b,
		installed:    ui.NewSignalFunc([]model.InstalledApp(nil), slices.Equal),
		rows:         ui.NewSignalFunc([]row(nil), slices.Equal),
		checkErrs:    ui.NewSignalFunc(map[string]string(nil), nil),
		selected:     ui.NewSignal(""),
		tab:          ui.NewSignal(filterTabUpdates),
		page:         ui.NewSignal(pageMain),
		checking:     ui.NewSignal(false),
		busy:         ui.NewSignal(false),
		act:          ui.NewSignalFunc(map[string]activity(nil), nil),
		checkedAt:    ui.NewSignal(int64(0)),
		notice:       ui.NewSignal(""),
		query:        ui.NewSignal(""),
		sortBy:       ui.NewSignal(sortDefault),
		sortDesc:     ui.NewSignal(false),
		permStatus:   ui.NewSignal(engine.CheckOK),
		permDetail:   ui.NewSignal(""),
		helperStatus: ui.NewSignal(engine.CheckOK),
		helperDetail: ui.NewSignal(""),
		checks:       ui.NewSignalFunc([]engine.DoctorCheck(nil), slices.Equal),
		hist:         ui.NewSignalFunc([]store.HistoryEntry(nil), slices.Equal),
		allHist:      ui.NewSignalFunc([]store.HistoryEntry(nil), slices.Equal),

		appearanceMode: settings.AppearanceSystem,
		autoCheck:      ui.NewSignal(true),
		relaunch:       ui.NewSignal(true),
		appearance:     ui.NewSignal(0),
		useSystemProxy: ui.NewSignal(true),
		launchAtLogin:  ui.NewSignal(false),
		cacheDir:       ui.NewSignal(""),
		cachePath:      ui.NewSignal(config.CacheDir()),
		cacheBytes:     ui.NewSignal(int64(0)),
		keepBackups:    ui.NewSignal(false),
		dlConcurrency:  ui.NewSignal(settings.DefaultDownloadConcurrency),
		dlConnections:  ui.NewSignal(settings.DefaultDownloadConnections),
		dlTasksOpen:    ui.NewSignal(false),
		dlThreadsOpen:  ui.NewSignal(false),
		backupCount:    ui.NewSignal(0),
		backupBytes:    ui.NewSignal(int64(0)),
		forceAsk:       ui.NewSignal(false),
		forceTarget:    ui.NewSignal(""),
		batchState:     ui.NewSignal(""),
		selfUpdate:     ui.NewSignalFunc(selfUpdateState{}, selfStateEqual),
		selfChecking:   ui.NewSignal(false),
		iconCache:      map[string]*ui.Bitmap{},
		md: markdownOptions{
			PreserveLineBreaks: true,
			HTML:               renderHTMLNotes,
		},
	}
	if b == nil {
		return a
	}
	a.reload()
	a.refreshDoctor()
	a.syncPreferences()
	if runtime.GOOS == "darwin" && a.permStatus.Peek() == engine.CheckFail {
		a.page.Set(pageSettings)
	}
	return a
}

// buildRows joins the scanned apps, their stored state, the recipes and
// the errors of the last check into the rows the window shows.
func buildRows(apps []model.InstalledApp, states map[string]store.AppState, list []recipes.Recipe, errs map[string]string, overrides []model.SourceOverride) []row {
	overridden := make(map[string]bool, len(overrides))
	for _, o := range overrides {
		overridden[o.BundleID] = true
	}
	rows := make([]row, 0, len(apps))
	for _, a := range apps {
		r := row{
			BundleID:    a.BundleID,
			Name:        a.Name,
			Path:        a.Path,
			IconPath:    a.IconPath,
			Installed:   installedLabel(a),
			ManagedBy:   a.ManagedBy,
			Format:      a.Format,
			InstallKind: a.InstallKind,
			AutoInstall: a.Format != model.FormatWin32 ||
				a.InstallKind == model.InstallKindMSI || a.InstallKind == model.InstallKindNSIS,
		}
		var desc []check.SourceInfo
		if a.ManagedBy == "" {
			desc = check.Describe(a, list, overrides)
		}
		var kind model.SourceKind
		if len(desc) > 0 {
			kind = desc[0].Kind
		}
		st := states[a.BundleID]
		// The static description cannot know whether the Homebrew Cask
		// catalog matched the app, so keep the source the last check saved.
		if kind == "" && a.ManagedBy == "" && st.Source != "" {
			k := model.SourceKind(st.Source)
			if k == model.SourceRecipe {
				k = model.SourceElectron
			}
			kind = k
		}
		r.Kind = kind
		r.Source = sourceName(kind)
		r.Overridden = overridden[a.BundleID] && a.ManagedBy == ""
		r.Latest = st.LatestVersion
		r.LatestURL = st.LatestURL
		r.Notes = st.LatestNotes
		r.Size = st.LatestSize
		r.CheckedAt = st.LastCheckedAt
		switch {
		case errs[a.BundleID] != "":
			r.Status = statusError
			r.Err = errs[a.BundleID]
		case st.LastError != "":
			r.Status = statusError
			r.Err = st.LastError
		case st.LatestVersion != "" && st.SkippedVersion != "" && st.SkippedVersion == st.LatestVersion:
			r.Status = statusSkipped
		case st.LatestVersion != "" && version.IsNewer(st.LatestVersion, installedCompare(a)):
			r.Status = statusUpdate
		case st.LatestVersion != "" || (r.Source != "" && st.LastCheckedAt > 0):
			r.Status = statusUpToDate
		case r.Source != "":
			r.Status = statusUnchecked
		}
		if a.ManagedBy != "" {
			r.Status = statusUnchecked
			r.Err = ""
		}
		rows = append(rows, r)
	}
	return rows
}

func installedLabel(a model.InstalledApp) string {
	if a.ShortVersion != "" {
		return a.ShortVersion
	}
	if a.BuildVersion != "" {
		return a.BuildVersion
	}
	return "—"
}

// installedCompare is the version check compares the latest release with:
// the short version, falling back to the build version.
func installedCompare(a model.InstalledApp) string {
	if a.ShortVersion != "" {
		return a.ShortVersion
	}
	return a.BuildVersion
}

// reload reads the store through the backend and refreshes the rows.
func (a *app) reload() {
	if a.b == nil {
		return
	}
	apps, err := a.b.Apps()
	if err != nil {
		a.notice.Set("读取已装 App 失败：" + err.Error())
		return
	}
	states, err := a.b.States()
	if err != nil {
		a.notice.Set("读取更新状态失败：" + err.Error())
		return
	}
	var last int64
	for _, s := range states {
		if s.LastCheckedAt > last {
			last = s.LastCheckedAt
		}
	}
	var overrides []model.SourceOverride
	if ov, oerr := a.b.Overrides(); oerr == nil {
		overrides = ov
	}
	a.installed.Set(apps)
	a.rows.Set(buildRows(apps, states, a.b.RecipeList(), a.checkErrs.Peek(), overrides))
	a.checkedAt.Set(last)
	a.ensureSelection()
	a.loadSelectedHistory()
	a.loadAllHistory()
}

// appManagementBlocked reports whether macOS App Management permission is
// missing and blocks an install. Other platforms never require it.
func (a *app) appManagementBlocked() bool {
	return runtime.GOOS == "darwin" && a.permStatus.Get() == engine.CheckFail
}

// refreshDoctor runs the doctor checks and stores what the settings page
// shows.
func (a *app) refreshDoctor() {
	if a.b == nil {
		return
	}
	checks := a.b.Doctor()
	a.checks.Set(checks)
	if runtime.GOOS == "darwin" {
		if c, ok := engine.FindCheck(checks, engine.AppManagementCheck); ok {
			a.permStatus.Set(c.Status)
			a.permDetail.Set(c.Detail)
		}
	} else {
		// App Management is a macOS gate; never show its warning on Linux or
		// Windows even if a doctor check somehow reports a failure.
		a.permStatus.Set(engine.CheckOK)
		a.permDetail.Set("")
	}
	if c, ok := engine.FindCheck(checks, engine.HelperCheck); ok {
		a.helperStatus.Set(c.Status)
		a.helperDetail.Set(c.Detail)
	}
}

// visibleRows is the rows of the chosen tab, narrowed by the search field
// and ordered by the chosen sort.
func (a *app) visibleRows() []row {
	rows := a.rows.Get()
	tab := a.tab.Get()
	q := strings.ToLower(strings.TrimSpace(a.query.Get()))
	out := make([]row, 0, len(rows))
	for _, r := range rows {
		switch tab {
		case filterTabUpdates:
			if r.Status != statusUpdate {
				continue
			}
		case filterTabSkipped:
			if r.Status != statusSkipped {
				continue
			}
		}
		if q != "" &&
			!strings.Contains(strings.ToLower(r.Name), q) &&
			!strings.Contains(strings.ToLower(r.BundleID), q) &&
			!strings.Contains(strings.ToLower(r.Source), q) &&
			!strings.Contains(strings.ToLower(r.ManagedBy), q) &&
			!strings.Contains(strings.ToLower(sourceText(r.Source)), q) {
			continue
		}
		out = append(out, r)
	}
	a.sortRows(out)
	return out
}

func (a *app) sortRows(rows []row) {
	mode := a.sortBy.Get()
	switch mode {
	case sortName:
		slices.SortStableFunc(rows, func(x, y row) int {
			return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
		})
	case sortStatus:
		slices.SortStableFunc(rows, func(x, y row) int {
			if c := statusRank(x.Status) - statusRank(y.Status); c != 0 {
				return c
			}
			return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
		})
	case sortSize:
		slices.SortStableFunc(rows, func(x, y row) int {
			switch {
			case x.Size < y.Size:
				return -1
			case x.Size > y.Size:
				return 1
			}
			return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
		})
	}
	if a.sortDesc.Get() {
		slices.Reverse(rows)
	}
}

// chooseSort selects a rule, or flips its direction when the same rule is
// picked a second time.
func (a *app) chooseSort(idx int) {
	if idx < 0 || idx >= len(sortLabels) {
		return
	}
	if a.sortBy.Peek() == idx {
		a.sortDesc.Set(!a.sortDesc.Peek())
		return
	}
	a.sortBy.Set(idx)
	a.sortDesc.Set(defaultSortDesc(idx))
}

func sortDirectionLabel(desc bool) string {
	if desc {
		return "降序"
	}
	return "升序"
}

func statusRank(st status) int {
	switch st {
	case statusUpdate:
		return 0
	case statusError:
		return 1
	case statusSkipped:
		return 2
	case statusUnchecked:
		return 3
	case statusUpToDate:
		return 4
	default:
		return 5
	}
}

// selectedRow is the row shown in the details pane, if any.
func (a *app) selectedRow() (row, bool) {
	id := a.selected.Get()
	for _, r := range a.rows.Get() {
		if r.BundleID == id {
			return r, true
		}
	}
	return row{}, false
}

// ensureSelection keeps the details pane on a row of the visible tab.
func (a *app) ensureSelection() {
	vis := a.visibleRows()
	id := a.selected.Peek()
	for _, r := range vis {
		if r.BundleID == id {
			return
		}
	}
	if len(vis) > 0 {
		a.selected.Set(vis[0].BundleID)
	} else {
		a.selected.Set("")
	}
}

func (a *app) selectRow(id string) {
	a.selected.Set(id)
}

func (a *app) pendingCount() int {
	n := 0
	for _, r := range a.rows.Get() {
		if r.Status == statusUpdate {
			n++
		}
	}
	return n
}

// upgradableCount counts pending updates Farrier can install itself; App
// Store apps are updated in the store and are excluded from batch updates.
func (a *app) upgradableCount() int {
	n := 0
	for _, r := range a.rows.Get() {
		if r.Status == statusUpdate && r.ManagedBy == "" && r.AutoInstall &&
			r.Kind != model.SourceAppStore && r.Kind != model.SourceWinget {
			n++
		}
	}
	return n
}

func (a *app) findInstalled(id string) (model.InstalledApp, bool) {
	for _, app := range a.installed.Peek() {
		if app.BundleID == id {
			return app, true
		}
	}
	return model.InstalledApp{}, false
}

// lookupAct returns the running upgrade of an app. Call it from a binding,
// a handler or a watcher, never from a view body directly.
func (a *app) lookupAct(id string) (activity, bool) {
	act := a.act.Get()[id]
	return act, act.Stage != ""
}

// actFor reads one app's activity once, for handlers.
func (a *app) actFor(id string) activity {
	return a.act.Peek()[id]
}

// setAct replaces one app's activity map entry and wakes readers.
func (a *app) setAct(id string, v activity) {
	m := make(map[string]activity, len(a.act.Peek())+1)
	for k, val := range a.act.Peek() {
		m[k] = val
	}
	if v.Stage == "" {
		delete(m, id)
	} else {
		m[id] = v
	}
	a.act.Set(m)
}

// updateAct edits every entry of the activity map and wakes readers.
func (a *app) updateAct(fn func(m map[string]activity)) {
	old := a.act.Peek()
	m := make(map[string]activity, len(old))
	for k, v := range old {
		m[k] = v
	}
	fn(m)
	a.act.Set(m)
}

// post runs fn on the window's main thread from a goroutine.
func (a *app) post(fn func()) {
	if a.ctx != nil {
		a.ctx.Post(fn)
	}
}

// summary is the line under the header.
func (a *app) summary() string {
	var upd, skipped, errs, total int
	for _, r := range a.rows.Get() {
		total++
		switch r.Status {
		case statusUpdate:
			upd++
		case statusSkipped:
			skipped++
		case statusError:
			errs++
		}
	}
	var parts []string
	switch {
	case a.checking.Get():
		parts = append(parts, "正在检查…")
	case total == 0:
		parts = append(parts, "还没有扫描过 App")
	case upd > 0:
		parts = append(parts, fmt.Sprintf("%d 个更新可用", upd))
	default:
		parts = append(parts, "全部已是最新")
	}
	if skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d 个已跳过", skipped))
	}
	if errs > 0 {
		parts = append(parts, fmt.Sprintf("%d 个检查失败，见「全部」", errs))
	}
	if ts := a.checkedAt.Get(); ts > 0 {
		parts = append(parts, "上次检查 "+time.Unix(ts, 0).Format("01-02 15:04"))
	} else if !a.checking.Get() && total > 0 {
		parts = append(parts, "尚未检查")
	}
	return strings.Join(parts, " · ")
}

func (a *app) emptyListText() string {
	if q := strings.TrimSpace(a.query.Get()); q != "" && !a.checking.Get() {
		return fmt.Sprintf("没有匹配「%s」的 App。", q)
	}
	switch a.tab.Get() {
	case filterTabUpdates:
		if a.checking.Get() {
			return "正在检查更新…"
		}
		if a.checkedAt.Get() == 0 {
			return "还没有检查过更新。点右上角「检查更新」开始。"
		}
		return "全部已是最新。"
	case filterTabSkipped:
		return "没有跳过的更新。"
	default:
		return "还没有扫描到 App。"
	}
}

func (a *app) skippedCount() int {
	n := 0
	for _, r := range a.rows.Get() {
		if r.Status == statusSkipped {
			n++
		}
	}
	return n
}

func (a *app) totalCount() int { return len(a.rows.Get()) }

// tabCount is the number shown beside a filter segment.
func (a *app) tabCount(tab int) int {
	switch tab {
	case filterTabUpdates:
		return a.pendingCount()
	case filterTabSkipped:
		return a.skippedCount()
	default:
		return a.totalCount()
	}
}

// findRow returns the row for bundleID from every known app.
func (a *app) findRow(bundleID string) (row, bool) {
	for _, r := range a.rows.Get() {
		if r.BundleID == bundleID {
			return r, true
		}
	}
	return row{}, false
}

// appName maps a bundle ID from history to a name the window knows.
func (a *app) appName(bundleID string) string {
	if bundleID == engine.SelfBundleID {
		return "Farrier"
	}
	for _, r := range a.rows.Get() {
		if r.BundleID == bundleID {
			return r.Name
		}
	}
	return bundleID
}

// loadSelectedHistory refreshes the selected app's history card. Call from a
// handler or a watcher; it reads the selected ID once.
func (a *app) loadSelectedHistory() {
	if a.b == nil {
		a.hist.Set(nil)
		return
	}
	id := a.selected.Peek()
	if id == "" {
		a.hist.Set(nil)
		return
	}
	hist, err := a.b.History(id, 8)
	if err != nil {
		a.hist.Set(nil)
		return
	}
	a.hist.Set(hist)
}

// loadAllHistory refreshes the history page.
func (a *app) loadAllHistory() {
	if a.b == nil {
		a.allHist.Set(nil)
		return
	}
	hist, err := a.b.HistoryAll(50)
	if err != nil {
		a.notice.Set("读取更新记录失败：" + err.Error())
		a.allHist.Set(nil)
		return
	}
	a.allHist.Set(hist)
}

// openPage shows p in the main area and gives it fresh data.
func (a *app) openPage(p page) {
	switch p {
	case pageSettings:
		a.refreshDoctor()
		a.syncPreferences()
		a.syncLaunchAtLogin()
		a.refreshCacheUsage()
		a.refreshBackupUsage()
	case pageHistory:
		a.loadAllHistory()
	}
	a.page.Set(p)
}

// historySummary describes the history page.
func (a *app) historySummary() string {
	hist := a.allHist.Get()
	if len(hist) == 0 {
		return "还没有更新尝试"
	}
	var ok, bad int
	for _, h := range hist {
		if h.Status == model.JobOK {
			ok++
		} else {
			bad++
		}
	}
	parts := []string{fmt.Sprintf("最近 %d 条更新尝试", len(hist))}
	if ok > 0 {
		parts = append(parts, fmt.Sprintf("成功 %d", ok))
	}
	if bad > 0 {
		parts = append(parts, fmt.Sprintf("失败 %d", bad))
	}
	return strings.Join(parts, " · ")
}

// listCaption is the small count line above the app list. The chosen sort
// rule and direction live on the sort button itself.
func (a *app) listCaption() string {
	vis := len(a.visibleRows())
	if q := strings.TrimSpace(a.query.Get()); q != "" {
		return fmt.Sprintf("匹配 %d 个", vis)
	}
	return fmt.Sprintf("%d 个 App", vis)
}

// rowTone is the semantic tone of a row's current status, including a
// running upgrade. Use it inside bindings only.
func (a *app) rowTone(r row) tone {
	if r.ManagedBy != "" {
		return toneNeutral
	}
	if act, ok := a.lookupAct(r.BundleID); ok {
		switch act.Stage {
		case "failed":
			return toneNegative
		case "done":
			return tonePositive
		case "paused":
			return toneWarning
		case "canceled":
			return toneNeutral
		default:
			return toneBrand
		}
	}
	switch r.Status {
	case statusUpdate:
		return toneBrand
	case statusSkipped:
		return toneWarning
	case statusError:
		return toneNegative
	case statusUpToDate:
		return tonePositive
	case statusUnchecked:
		return toneNeutral
	default:
		return toneNeutral
	}
}

// badgeGlyph is the non-colour cue shown beside the status text.
func (a *app) badgeGlyph(r row) string {
	if r.ManagedBy != "" {
		return "↗"
	}
	if act, ok := a.lookupAct(r.BundleID); ok {
		switch act.Stage {
		case "failed":
			return "×"
		case "done":
			return "✓"
		case "paused":
			return "Ⅱ"
		case "canceled":
			return "–"
		default:
			return "↻"
		}
	}
	switch r.Status {
	case statusUpdate:
		return "↑"
	case statusSkipped:
		return "–"
	case statusError:
		return "!"
	case statusUpToDate:
		return "✓"
	default:
		return "·"
	}
}

// checkTone maps a doctor status onto the shared semantic tones.
func checkTone(status string) tone {
	switch status {
	case engine.CheckOK:
		return tonePositive
	case engine.CheckWarn:
		return toneWarning
	case engine.CheckFail:
		return toneNegative
	default:
		return toneNeutral
	}
}

func checkGlyph(status string) string {
	switch status {
	case engine.CheckOK:
		return "✓"
	case engine.CheckWarn:
		return "!"
	case engine.CheckFail:
		return "×"
	default:
		return "–"
	}
}

// checkName gives a doctor check its Chinese label.
func checkName(name string) string {
	switch name {
	case engine.OSCheck:
		return "系统环境"
	case engine.DatabaseCheck:
		return "数据库"
	case engine.SourcesCheck:
		return "更新源"
	case engine.HelperCheck:
		return "安装助手"
	case engine.AppManagementCheck:
		return "App 管理权限"
	case engine.StagingCheck:
		return "暂存区"
	case engine.BackupsCheck:
		return "备份目录"
	case "data dir":
		return "数据目录"
	case "cache dir":
		return "缓存目录"
	case "log dir":
		return "日志目录"
	default:
		return name
	}
}

// historyStatus labels a history row.
func historyStatus(s string) string {
	switch s {
	case model.JobOK:
		return "成功"
	case model.JobRolledBack:
		return "已回滚"
	default:
		return "失败"
	}
}

func sizeLabel(n int64) string {
	switch {
	case n <= 0:
		return ""
	case n < 1_000_000:
		return fmt.Sprintf("%.0f KB", float64(n)/1e3)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	}
}

func sourceName(k model.SourceKind) string {
	switch k {
	case model.SourceSparkle:
		return "Sparkle"
	case model.SourceGitHub:
		return "GitHub"
	case model.SourceElectron, model.SourceRecipe:
		return "Electron"
	case model.SourceTauri:
		return "Tauri"
	case model.SourceJSON:
		return "JSON"
	case model.SourceAppStore:
		return "App Store"
	case model.SourceHomebrew:
		return "Homebrew"
	case model.SourceWinget:
		return "winget"
	default:
		return ""
	}
}

func sourceText(s string) string {
	switch strings.ToLower(s) {
	case "sparkle":
		return "Sparkle 更新源"
	case "github":
		return "GitHub Releases"
	case "electron", "recipe":
		return "Electron 更新源"
	case "tauri":
		return "Tauri 更新源"
	case "json":
		return "JSON 更新源"
	case "app store", "appstore":
		return "App Store"
	case "homebrew":
		return "Homebrew Cask"
	case "winget":
		return "winget 更新源"
	default:
		return "没有更新源"
	}
}

// updateButtonLabel names the update action: App Store apps open the store,
// everything else installs through Farrier.
func updateButtonLabel(r row) string {
	if r.Kind == model.SourceAppStore {
		return "在 App Store 更新"
	}
	if r.Kind == model.SourceWinget {
		return "复制 winget 命令"
	}
	if !r.AutoInstall {
		if strings.HasPrefix(strings.TrimSpace(r.LatestURL), "http") {
			return "打开下载页"
		}
		return "手动更新"
	}
	return "更新到 " + r.Latest
}

func versionLine(r row) string {
	if r.Latest != "" && (r.Status == statusUpdate || r.Status == statusSkipped) {
		return r.Installed + " → " + r.Latest
	}
	return r.Installed
}

// rowTrail is the short status at the right of a list row: what its
// upgrade is doing, or its check status.
func (a *app) rowTrail(r row) (string, bool) {
	if r.ManagedBy != "" {
		return "外部管理", false
	}
	if act, ok := a.lookupAct(r.BundleID); ok {
		switch act.Stage {
		case "queued":
			return "排队中", false
		case "checking":
			return "检查中", false
		case "downloading":
			if act.Total > 0 && act.Done > 0 {
				return fmt.Sprintf("下载 %d%%", act.Done*100/act.Total), false
			}
			return "下载中", false
		case "pausing":
			return "暂停中…", false
		case "paused":
			return "已暂停", false
		case "canceling":
			return "取消中…", false
		case "canceled":
			return "已取消", false
		case "verifying":
			return "校验中", false
		case "ready":
			return "待安装", false
		case "installing":
			return "安装中", false
		case "done":
			return "已更新", false
		case "failed":
			return "更新失败", true
		}
	}
	switch r.Status {
	case statusUpdate:
		return "可更新", false
	case statusSkipped:
		return "已跳过", false
	case statusError:
		return "检查失败", true
	case statusUpToDate:
		return "已是最新", false
	case statusUnchecked:
		return "未检查", false
	default:
		return "", false
	}
}

// badgeText is the status badge in the details pane.
func (a *app) badgeText(r row) string {
	if r.ManagedBy != "" {
		return "外部管理"
	}
	if act, ok := a.lookupAct(r.BundleID); ok {
		switch act.Stage {
		case "failed":
			return "更新失败"
		case "done":
			return "已更新"
		case "paused":
			return "已暂停"
		default:
			return "更新中"
		}
	}
	switch r.Status {
	case statusUpdate:
		return "可更新"
	case statusSkipped:
		return "已跳过"
	case statusError:
		return "检查失败"
	case statusUpToDate:
		return "已是最新"
	default:
		if r.Source == "" {
			return "无更新源"
		}
		return "未检查"
	}
}

// actStageText describes the running upgrade of an app.
func (a *app) actStageText(id string) string {
	act := a.lookupActValue(id)
	switch act.Stage {
	case "queued":
		return "等待更新…"
	case "checking":
		return "正在检查更新…"
	case "downloading":
		if act.Total > 0 && act.Done >= act.Total {
			return "下载完成，正在校验…"
		}
		return "正在下载…"
	case "pausing":
		return "正在暂停…"
	case "paused":
		return "已暂停"
	case "canceling":
		return "正在取消…"
	case "canceled":
		return "已取消"
	case "verifying":
		return "正在校验…"
	case "ready":
		if act.Position > 0 {
			return fmt.Sprintf("校验通过，等待安装 · 第 %d 位", act.Position)
		}
		return "校验通过，准备安装…"
	case "installing":
		if id == engine.SelfBundleID {
			return "正在安装，Farrier 即将退出并重新打开…"
		}
		return "正在安装（正在运行的 App 会先被退出）…"
	case "done":
		return "已更新"
	case "failed":
		return "更新失败"
	default:
		return ""
	}
}

// actPercentOnly and actSizeText split the download meta into two separately
// reserved fields so changing digits never shift the row around them.
func (a *app) actPercentOnly(id string) string {
	act := a.lookupActValue(id)
	if (act.Stage == "downloading" || act.Stage == "pausing" || act.Stage == "paused") && act.Total > 0 {
		pct := act.Done * 100 / act.Total
		if pct > 100 {
			pct = 100
		}
		return fmt.Sprintf("%d%%", pct)
	}
	return ""
}

func (a *app) actSizeText(id string) string {
	act := a.lookupActValue(id)
	if (act.Stage == "downloading" || act.Stage == "pausing" || act.Stage == "paused") && act.Total > 0 {
		return fmt.Sprintf("%s / %s", sizeLabel(act.Done), sizeLabel(act.Total))
	}
	return ""
}

func (a *app) actPercentText(id string) string {
	pct, sz := a.actPercentOnly(id), a.actSizeText(id)
	if pct == "" {
		return ""
	}
	return pct + " · " + sz
}

func (a *app) actFraction(id string) float64 {
	act := a.lookupActValue(id)
	if (act.Stage == "downloading" || act.Stage == "pausing" || act.Stage == "paused") && act.Total > 0 {
		return float64(act.Done) / float64(act.Total)
	}
	return -1 // indeterminate
}

func (a *app) actErr(id string) string {
	return a.lookupActValue(id).Err
}

// actCanContinue reports whether the failed upgrade of id may be retried
// with the ad-hoc identity gate downgraded to a warning. Use it inside
// bindings only.
func (a *app) actCanContinue(id string) bool {
	return a.lookupActValue(id).CanContinue
}

func (a *app) actStage(id string) string {
	return a.lookupActValue(id).Stage
}

// lookupActValue reads one app's activity through the tracked signal; use
// it inside bindings only.
func (a *app) lookupActValue(id string) activity {
	return a.act.Get()[id]
}

// checkBadge names a doctor status for the permission page.
func checkBadge(status string) string {
	switch status {
	case engine.CheckOK:
		return "已就绪"
	case engine.CheckWarn:
		return "注意"
	case engine.CheckFail:
		return "需要处理"
	case engine.CheckSkip:
		return "不适用"
	default:
		return status
	}
}

// noNotesText explains why the details pane has no release notes.
func noNotesText(r row) string {
	switch r.Status {
	case statusUpdate, statusSkipped:
		return "这个版本没有附带更新说明。"
	default:
		return "没有更新说明。"
	}
}
