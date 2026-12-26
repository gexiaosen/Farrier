// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/gexiaosen/farrier/internal/check"
	"github.com/gexiaosen/farrier/internal/engine"
	"github.com/gexiaosen/farrier/internal/model"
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
	BundleID  string
	Name      string
	Installed string
	Latest    string
	Size      int64
	Source    string // "Sparkle", "GitHub" or ""
	Notes     string
	Status    status
	Err       string
}

// activity is what an upgrade of one app is doing right now.
type activity struct {
	Stage  string // "queued", "downloading", "verifying", "installing", "done", "failed"
	Detail string
	Done   int64
	Total  int64
	Err    string
}

// page is which of the window's two pages shows.
type page int

const (
	pageMain page = iota
	pagePermission
)

// backend is what the window needs from the app core; *engine.Engine
// implements it, tests use a fake.
type backend interface {
	Apps() ([]model.InstalledApp, error)
	States() (map[string]store.AppState, error)
	Scan() (int, error)
	Check(ctx context.Context) ([]check.Result, error)
	Upgrade(ctx context.Context, app model.InstalledApp, opts engine.UpgradeOptions) (engine.UpgradeResult, error)
	Skip(bundleID string) (string, error)
	ClearSkip(bundleID string) error
	RecipeList() []recipes.Recipe
	Doctor() []engine.DoctorCheck
}

// app is the window's state, in signals: what the elements show follows
// them as they change.
type app struct {
	b   backend
	ctx *ui.Context
	win window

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

	permStatus   *ui.Signal[string]
	permDetail   *ui.Signal[string]
	helperStatus *ui.Signal[string]
	helperDetail *ui.Signal[string]

	md markdownOptions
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
		tab:          ui.NewSignal(0),
		page:         ui.NewSignal(pageMain),
		checking:     ui.NewSignal(false),
		busy:         ui.NewSignal(false),
		act:          ui.NewSignalFunc(map[string]activity(nil), nil),
		checkedAt:    ui.NewSignal(int64(0)),
		notice:       ui.NewSignal(""),
		permStatus:   ui.NewSignal(engine.CheckOK),
		permDetail:   ui.NewSignal(""),
		helperStatus: ui.NewSignal(engine.CheckOK),
		helperDetail: ui.NewSignal(""),
	}
	if b == nil {
		return a
	}
	a.reload()
	a.refreshDoctor()
	if a.permStatus.Peek() == engine.CheckFail {
		a.page.Set(pagePermission)
	}
	return a
}

// buildRows joins the scanned apps, their stored state, the recipes and
// the errors of the last check into the rows the window shows.
func buildRows(apps []model.InstalledApp, states map[string]store.AppState, list []recipes.Recipe, errs map[string]string) []row {
	rows := make([]row, 0, len(apps))
	for _, a := range apps {
		r := row{
			BundleID:  a.BundleID,
			Name:      a.Name,
			Installed: installedLabel(a),
		}
		switch {
		case a.SparkleFeed != "":
			r.Source = "Sparkle"
		default:
			if _, ok := recipes.Find(list, a.BundleID); ok {
				r.Source = "GitHub"
			}
		}
		st := states[a.BundleID]
		r.Latest = st.LatestVersion
		r.Notes = st.LatestNotes
		r.Size = st.LatestSize
		switch {
		case st.Source == string(model.SourceGitHub):
			r.Source = "GitHub"
		case st.Source == string(model.SourceSparkle):
			r.Source = "Sparkle"
		}
		switch {
		case errs[a.BundleID] != "":
			r.Status = statusError
			r.Err = errs[a.BundleID]
		case st.LatestVersion != "" && st.SkippedVersion != "" && st.SkippedVersion == st.LatestVersion:
			r.Status = statusSkipped
		case st.LatestVersion != "" && version.IsNewer(st.LatestVersion, installedCompare(a)):
			r.Status = statusUpdate
		case st.LatestVersion != "" || (r.Source != "" && st.LastCheckedAt > 0):
			r.Status = statusUpToDate
		case r.Source != "":
			r.Status = statusUnchecked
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
	a.installed.Set(apps)
	a.rows.Set(buildRows(apps, states, a.b.RecipeList(), a.checkErrs.Peek()))
	a.checkedAt.Set(last)
	a.ensureSelection()
}

// refreshDoctor runs the doctor checks and stores what the permission page
// shows.
func (a *app) refreshDoctor() {
	if a.b == nil {
		return
	}
	checks := a.b.Doctor()
	if c, ok := engine.FindCheck(checks, engine.AppManagementCheck); ok {
		a.permStatus.Set(c.Status)
		a.permDetail.Set(c.Detail)
	}
	if c, ok := engine.FindCheck(checks, engine.HelperCheck); ok {
		a.helperStatus.Set(c.Status)
		a.helperDetail.Set(c.Detail)
	}
}

// visibleRows is the rows of the chosen tab.
func (a *app) visibleRows() []row {
	rows := a.rows.Get()
	switch a.tab.Get() {
	case 0:
		out := make([]row, 0, len(rows))
		for _, r := range rows {
			if r.Status == statusUpdate {
				out = append(out, r)
			}
		}
		return out
	case 1:
		out := make([]row, 0, len(rows))
		for _, r := range rows {
			if r.Status == statusSkipped {
				out = append(out, r)
			}
		}
		return out
	default:
		return rows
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

// post runs fn on the window's main thread from a goroutine or a tray
// click.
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
	switch a.tab.Get() {
	case 0:
		if a.checking.Get() {
			return "正在检查更新…"
		}
		if a.checkedAt.Get() == 0 {
			return "还没有检查过更新。点右上角「检查更新」开始。"
		}
		return "全部已是最新。"
	case 1:
		return "没有跳过的更新。"
	default:
		return "还没有扫描到 App。"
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

func sourceText(s string) string {
	switch s {
	case "Sparkle":
		return "Sparkle 更新源"
	case "GitHub":
		return "GitHub Releases"
	default:
		return "没有更新源"
	}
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
	if act, ok := a.lookupAct(r.BundleID); ok {
		switch act.Stage {
		case "queued":
			return "排队中", false
		case "downloading":
			if act.Total > 0 && act.Done > 0 {
				return fmt.Sprintf("下载 %d%%", act.Done*100/act.Total), false
			}
			return "下载中", false
		case "verifying":
			return "校验中", false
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
	if act, ok := a.lookupAct(r.BundleID); ok {
		switch act.Stage {
		case "failed":
			return "更新失败"
		case "done":
			return "已更新"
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
	case "downloading":
		if act.Total > 0 && act.Done >= act.Total {
			return "下载完成，正在校验…"
		}
		return "正在下载…"
	case "verifying":
		return "校验通过，准备安装…"
	case "installing":
		return "正在安装（正在运行的 App 会先被退出）…"
	case "done":
		return "已更新"
	case "failed":
		return "更新失败"
	default:
		return ""
	}
}

func (a *app) actPercentText(id string) string {
	act := a.lookupActValue(id)
	if act.Stage == "downloading" && act.Total > 0 {
		pct := act.Done * 100 / act.Total
		if pct > 100 {
			pct = 100
		}
		return fmt.Sprintf("%d%% · %s / %s", pct, sizeLabel(act.Done), sizeLabel(act.Total))
	}
	return ""
}

func (a *app) actFraction(id string) float64 {
	act := a.lookupActValue(id)
	if act.Stage == "downloading" && act.Total > 0 {
		return float64(act.Done) / float64(act.Total)
	}
	return -1 // indeterminate
}

func (a *app) actErr(id string) string {
	return a.lookupActValue(id).Err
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
