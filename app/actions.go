// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gexiaosen/farrier/internal/check"
	"github.com/gexiaosen/farrier/internal/engine"
	"github.com/gexiaosen/farrier/internal/model"
)

// appSettingsURL opens System Settings' Privacy & Security pane, where the
// App Management switch lives.
const appSettingsURL = "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension"

// upgradeWait is how long the helper waits for a running app to quit.
const upgradeWait = 30 * time.Second

// startCheck scans for apps and asks every update source for the newest
// version, in the background. Call it on the main thread.
func (a *app) startCheck() {
	if a.b == nil || a.checking.Peek() || a.busy.Peek() {
		return
	}
	a.checking.Set(true)
	a.notice.Set("")
	go func() {
		var errs map[string]string
		var notice string
		if _, err := a.b.Scan(); err != nil {
			notice = "扫描 App 失败：" + err.Error()
		} else if results, err := a.b.Check(context.Background()); err != nil {
			notice = "检查更新失败：" + err.Error()
		} else {
			errs = map[string]string{}
			for _, r := range results {
				if r.Status == check.StatusError {
					errs[r.App.BundleID] = r.Error
				}
			}
		}
		a.post(func() {
			a.checking.Set(false)
			if notice != "" {
				a.notice.Set(notice)
				return
			}
			a.checkErrs.Set(errs)
			a.reload()
			if a.ctx == nil {
				return
			}
			if n := a.pendingCount(); n > 0 {
				a.ctx.Toast(fmt.Sprintf("发现 %d 个更新", n))
			} else {
				a.ctx.Toast("检查完成：没有发现更新")
			}
		})
	}()
}

// upgradeRun identifies one backend Upgrade call so pause/cancel can target
// the right context.
type upgradeRun struct {
	id     string
	cancel context.CancelCauseFunc
}

func (a *app) beginRun(id string) (*upgradeRun, context.Context) {
	ctx, cancel := context.WithCancelCause(context.Background())
	run := &upgradeRun{id: id, cancel: cancel}
	a.runMu.Lock()
	a.activeRun = run
	a.runMu.Unlock()
	return run, ctx
}

func (a *app) endRun(run *upgradeRun) {
	if run == nil {
		return
	}
	a.runMu.Lock()
	if a.activeRun == run {
		a.activeRun = nil
	}
	a.runMu.Unlock()
	run.cancel(context.Canceled)
}

func (a *app) currentRun() *upgradeRun {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	return a.activeRun
}

func (a *app) cancelActive(id string, cause error) bool {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	if a.activeRun == nil || (id != "" && a.activeRun.id != id) {
		return false
	}
	a.activeRun.cancel(cause)
	return true
}

// setQueue publishes the active batch queue so window handlers can drive it.
func (a *app) setQueue(q engine.QueueHandle) {
	a.runMu.Lock()
	a.queue = q
	a.runMu.Unlock()
}

// currentQueue returns the active download queue, nil when none is running.
func (a *app) currentQueue() engine.QueueHandle {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	return a.queue
}

// queueActive reports whether a download queue is running. An upgrade click
// may join it from another app; only Farrier's own update (busy without a
// queue) blocks other apps.
func (a *app) queueActive() bool { return a.currentQueue() != nil }

// stageInProgress reports whether an activity stage means the app already
// has work in flight (queued at the start of an upgrade), so its update and
// skip actions wait for that work to end. failed, canceled and done are
// resting states.
func stageInProgress(st string) bool {
	switch st {
	case "", "failed", "canceled", "done":
		return false
	}
	return true
}

// inBatch reports whether the active batch queue owns id. Main thread only.
func (a *app) inBatch(id string) bool { return a.batchIDs[id] }

// markBatchID records that the active batch queue now owns id. Main thread only.
func (a *app) markBatchID(id string) {
	if a.batchIDs == nil {
		a.batchIDs = map[string]bool{}
	}
	a.batchIDs[id] = true
}

// startUpgrade upgrades one app in the background. Call it on the main
// thread.
func (a *app) startUpgrade(id string) { a.startUpgradeWith(id, false) }

// peekRow reads one row without subscribing to the rows signal; handlers call
// it on the main thread.
func (a *app) peekRow(id string) (row, bool) {
	for _, r := range a.rows.Peek() {
		if r.BundleID == id {
			return r, true
		}
	}
	return row{}, false
}

// startUpgradeWith runs one upgrade; allowUnverifiedIdentity is set only
// after the user confirmed installing an ad-hoc app with no verifiable
// source signature.
func (a *app) startUpgradeWith(id string, allowUnverifiedIdentity bool) {
	if id == engine.SelfBundleID {
		a.startSelfUpgradeWith(allowUnverifiedIdentity)
		return
	}
	if a.b == nil || a.checking.Peek() {
		return
	}
	if r, ok := a.peekRow(id); ok {
		if r.ManagedBy != "" {
			if a.ctx != nil {
				a.ctx.Toast("由 " + r.ManagedBy + " 管理，请在 " + r.ManagedBy + " 中更新")
			}
			return
		}
		if r.Kind == model.SourceAppStore {
			url := strings.TrimSpace(r.LatestURL)
			if url == "" {
				url = "https://apps.apple.com/"
			}
			if a.ctx != nil {
				a.ctx.OpenURL(url)
				a.ctx.Toast("已在 App Store 打开更新")
			}
			return
		}
		if r.Kind == model.SourceWinget {
			cmd := wingetUpgradeCommand(r.LatestURL)
			if a.ctx != nil {
				a.ctx.WriteClipboard(cmd)
				a.ctx.Toast("已复制 winget 命令，可在终端运行")
			}
			return
		}
		if !r.AutoInstall {
			url := strings.TrimSpace(r.LatestURL)
			if a.ctx != nil {
				if strings.HasPrefix(url, "http") {
					a.ctx.OpenURL(url)
					a.ctx.Toast("已打开下载页，请手动安装更新")
				} else {
					a.ctx.Toast("此 Windows 安装程序不支持自动更新，请手动更新")
				}
			}
			return
		}
	}
	target, ok := a.findInstalled(id)
	if !ok {
		return
	}
	// Every upgrade goes through a queue. While one is running, another app
	// simply joins it: it takes a place at the tail and starts downloading as
	// soon as a download slot frees up, instead of being refused because
	// something else is updating.
	if q := a.currentQueue(); q != nil {
		if a.batchState.Peek() == "canceling" || a.inBatch(id) {
			return
		}
		if q.Enqueue([]model.InstalledApp{target}) > 0 {
			a.markBatchID(id)
			a.setAct(id, activity{Stage: "queued"})
		}
		return
	}
	if a.busy.Peek() {
		return // Farrier's own update is running outside the queue
	}
	a.runQueue([]model.InstalledApp{target}, false)
}

// pauseUpgrade pauses one app's download in the active queue; the partial
// file is kept so 「继续下载」 resumes it with a Range request. Farrier's own
// update runs outside the queue and is paused through its run context.
func (a *app) pauseUpgrade(id string) {
	if a.b == nil {
		return
	}
	if a.actFor(id).Stage != "downloading" {
		return
	}
	if q := a.currentQueue(); q != nil && id != engine.SelfBundleID {
		// The queue reports pausing → paused itself through OnChange.
		q.Pause(id)
		return
	}
	if !a.cancelActive(id, engine.ErrPaused) {
		return
	}
	a.updateAct(func(m map[string]activity) {
		if x, ok := m[id]; ok && x.Stage == "downloading" {
			x.Stage = "pausing"
			m[id] = x
		}
	})
}

// resumeUpgrade resumes a paused download from where it stopped.
func (a *app) resumeUpgrade(id string) {
	if a.b == nil || a.checking.Peek() {
		return
	}
	if q := a.currentQueue(); q != nil && id != engine.SelfBundleID {
		q.Resume(id)
		return
	}
	if a.busy.Peek() {
		return
	}
	a.startUpgradeWith(id, false)
}

// cancelUpgrade cancels a running or paused update and removes its cached
// partial download. Installing is not interruptible.
func (a *app) cancelUpgrade(id string) {
	if a.b == nil {
		return
	}
	act := a.actFor(id)
	if id != engine.SelfBundleID {
		if q := a.currentQueue(); q != nil {
			// The queue decides whether the task can still stop and reports
			// canceling → canceled itself.
			q.Cancel(id)
			return
		}
	}
	if act.Stage == "paused" {
		_, _ = a.b.CleanAppCache(id)
		a.setAct(id, activity{})
		a.reload()
		if a.ctx != nil {
			a.ctx.Toast("已取消更新 " + a.appName(id))
		}
		return
	}
	if act.Stage == "installing" || act.Stage == "canceling" {
		return
	}
	if a.cancelActive(id, context.Canceled) {
		a.updateAct(func(m map[string]activity) {
			if x, ok := m[id]; ok {
				x.Stage = "canceling"
				m[id] = x
			}
		})
	}
}

// startUpgradeAll upgrades every app with a pending update through one
// engine queue: up to the configured number of apps download at the same
// time, verification runs one at a time and installs run strictly one after
// another in row order. A failure on one app does not stop the rest. The
// whole queue can be paused, resumed and cancelled.
func (a *app) startUpgradeAll() {
	if a.b == nil || a.busy.Peek() || a.checking.Peek() {
		return
	}
	targets := map[string]bool{}
	handoffUpdates := 0
	for _, r := range a.rows.Peek() {
		if r.Status != statusUpdate || r.ManagedBy != "" {
			continue
		}
		if r.Kind == model.SourceAppStore || r.Kind == model.SourceWinget || !r.AutoInstall {
			handoffUpdates++
			continue
		}
		targets[r.BundleID] = true
	}
	if len(targets) == 0 {
		if handoffUpdates > 0 {
			a.notice.Set("其余更新需在对应渠道完成（App Store / winget 或手动安装）")
		}
		return
	}
	var apps []model.InstalledApp
	for _, app := range a.installed.Peek() {
		if targets[app.BundleID] {
			apps = append(apps, app)
		}
	}
	a.runQueue(apps, true)
}

// runQueue creates a fresh download queue, hands it the apps and starts it.
// batch marks an 「全部更新」 run, which shows the global 暂停全部 / 取消全部
// controls. A single-app click also runs through a queue (without those
// header controls) so other apps can join it while it downloads.
func (a *app) runQueue(apps []model.InstalledApp, batch bool) {
	st := a.b.Settings()
	var q engine.QueueHandle
	q = a.b.NewQueue(engine.QueueOptions{
		Relaunch:    a.relaunchEnabled(),
		Wait:        upgradeWait,
		KeepBackups: a.keepBackups.Peek(),
		Downloads:   st.ConcurrentDownloads(),
		Connections: st.DownloadThreads(),
		OnChange: func(t engine.QueueTask) {
			a.post(func() { a.applyQueueTask(q, t) })
		},
	})
	if q.Enqueue(apps) == 0 {
		return
	}
	a.actRev = map[string]uint64{}
	a.batchIDs = map[string]bool{}
	for _, app := range apps {
		a.batchIDs[app.BundleID] = true
	}
	a.setQueue(q)
	a.busy.Set(true)
	if batch {
		a.batchState.Set("running")
	} else {
		a.batchState.Set("")
	}
	a.notice.Set("")
	a.updateAct(func(m map[string]activity) {
		for _, app := range apps {
			m[app.BundleID] = activity{Stage: "queued"}
		}
	})
	q.Start()
	go func() {
		q.Wait()
		a.post(func() { a.finishBatch(q) })
	}()
}

// applyQueueTask folds one queue snapshot into the activity map. It runs on
// the main thread; snapshots from a queue that is no longer the active one
// (a late snapshot from a finished batch) and snapshots older than the last
// applied one for the same app are dropped.
func (a *app) applyQueueTask(q engine.QueueHandle, t engine.QueueTask) {
	if a.currentQueue() != q {
		return
	}
	if cur, ok := a.actRev[t.BundleID]; ok && t.Revision != 0 && t.Revision <= cur {
		return
	}
	if a.actRev == nil {
		a.actRev = map[string]uint64{}
	}
	a.actRev[t.BundleID] = t.Revision
	id := t.BundleID
	switch t.State {
	case engine.TaskQueued:
		a.setAct(id, activity{Stage: "queued"})
	case engine.TaskChecking:
		a.setAct(id, activity{Stage: "checking"})
	case engine.TaskDownloading:
		a.setAct(id, activity{Stage: "downloading", Done: t.Done, Total: t.Total})
	case engine.TaskPausing:
		a.setAct(id, activity{Stage: "pausing", Done: t.Done, Total: t.Total})
	case engine.TaskPaused:
		a.setAct(id, activity{Stage: "paused", Done: t.Done, Total: t.Total})
	case engine.TaskVerifying:
		a.setAct(id, activity{Stage: "verifying"})
	case engine.TaskReady:
		pos := t.Position
		if a.batchState.Peek() == "" {
			pos = 0 // a single-app queue has no install line to report
		}
		a.setAct(id, activity{Stage: "ready", Position: pos})
	case engine.TaskWaitingConfirm:
		// The ad-hoc identity gate stopped the update: reuse the failed
		// panel with the explicit 「继续安装…」 choice.
		a.setAct(id, activity{Stage: "failed", Err: friendlyError(t.Error), RawErr: t.Error, CanContinue: true})
	case engine.TaskInstalling:
		a.setAct(id, activity{Stage: "installing"})
	case engine.TaskDone:
		a.setAct(id, activity{Stage: "done"})
		// The helper has already recorded the new version and cleared the
		// pending update in the store; refresh the rows now so the finished
		// app leaves 「可更新」 right away instead of waiting for the batch.
		a.reload()
	case engine.TaskFailed:
		a.setAct(id, activity{Stage: "failed", Err: friendlyError(t.Error), RawErr: t.Error})
	case engine.TaskCanceling:
		a.setAct(id, activity{Stage: "canceling"})
	case engine.TaskCanceled:
		a.setAct(id, activity{Stage: "canceled"})
	case engine.TaskUpToDate, engine.TaskSkipped, engine.TaskHandoff:
		a.setAct(id, activity{})
	}
	a.settleBatchPause()
}

// finishBatch records the end of the batch queue on the main thread: successful
// and cancelled apps leave the activity map, failed ones keep their error,
// and a toast sums up what happened.
func (a *app) finishBatch(q engine.QueueHandle) {
	if a.currentQueue() != q {
		return
	}
	wasBatch := a.batchState.Peek() != ""
	a.setQueue(nil)
	a.actRev = nil
	a.batchIDs = nil
	a.batchState.Set("")
	a.busy.Set(false)
	tasks := q.Tasks()
	var done, failed, canceled int
	a.updateAct(func(m map[string]activity) {
		for _, t := range tasks {
			switch t.State {
			case engine.TaskDone:
				done++
				delete(m, t.BundleID)
			case engine.TaskCanceled:
				canceled++
				delete(m, t.BundleID)
			case engine.TaskFailed:
				failed++
				m[t.BundleID] = activity{Stage: "failed", Err: friendlyError(t.Error), RawErr: t.Error}
			default:
				delete(m, t.BundleID)
			}
		}
	})
	a.reload()
	if a.ctx != nil {
		// A one-app queue keeps the old single-upgrade toasts.
		if !wasBatch && len(tasks) == 1 {
			t := tasks[0]
			switch t.State {
			case engine.TaskDone:
				a.ctx.Toast("已更新 " + t.Name + " → " + t.To)
			case engine.TaskCanceled:
				a.ctx.Toast("已取消更新 " + t.Name)
			case engine.TaskUpToDate:
				a.ctx.Toast(t.Name + " 已是最新")
			}
		} else {
			switch {
			case canceled > 0 && done == 0 && failed == 0:
				a.ctx.Toast("已取消更新")
			case canceled > 0:
				a.ctx.Toast(fmt.Sprintf("已取消更新：%d 个已完成，%d 个失败", done, failed))
			case failed > 0:
				a.ctx.Toast(fmt.Sprintf("全部更新完成：%d 个成功，%d 个失败", done, failed))
			default:
				a.ctx.Toast(fmt.Sprintf("已更新 %d 个 App", done))
			}
		}
	}
	a.drainPendingContinue()
}

// settleBatchPause switches the header from 暂停中 to 已暂停 once no download
// is winding down any more.
func (a *app) settleBatchPause() {
	if a.batchState.Peek() != "pausing" {
		return
	}
	q := a.currentQueue()
	if q == nil {
		return
	}
	for _, t := range q.Tasks() {
		switch t.State {
		case engine.TaskChecking, engine.TaskDownloading, engine.TaskPausing:
			return
		}
	}
	a.batchState.Set("paused")
}

// pauseUpgradeAll pauses the batch queue: downloads stop at the next byte
// boundary and keep their partial files, while queued apps and ready installs
// wait for 「继续全部」. An install already handed to the helper completes.
func (a *app) pauseUpgradeAll() {
	q := a.currentQueue()
	if q == nil {
		return
	}
	q.PauseAll()
	a.batchState.Set("pausing")
	a.settleBatchPause()
}

// resumeUpgradeAll continues everything pauseUpgradeAll paused, including
// partial downloads from where they stopped.
func (a *app) resumeUpgradeAll() {
	q := a.currentQueue()
	if q == nil {
		return
	}
	q.ResumeAll()
	a.batchState.Set("running")
}

// cancelUpgradeAll cancels the batch queue: everything that has not started
// installing is cancelled and its cached downloads cleaned; an install in
// flight is allowed to finish.
func (a *app) cancelUpgradeAll() {
	q := a.currentQueue()
	if q == nil {
		return
	}
	a.batchState.Set("canceling")
	q.CancelAll()
}

// applyProgress folds one engine progress report into the activity map.
func (a *app) applyProgress(id string, p engine.Progress) {
	switch p.Stage {
	case engine.StageDownload:
		total := p.Total
		if total <= 0 {
			total = a.actFor(id).Total
		}
		a.setAct(id, activity{Stage: "downloading", Done: p.Done, Total: total})
	case engine.StageVerified:
		a.setAct(id, activity{Stage: "verifying"})
	case engine.StageInstalling:
		a.setAct(id, activity{Stage: "installing"})
	case engine.StageDone:
		a.setAct(id, activity{Stage: "done"})
	case engine.StageUpToDate, engine.StageSkipped:
		a.setAct(id, activity{})
	case engine.StagePaused:
		prev := a.actFor(id)
		a.setAct(id, activity{Stage: "paused", Done: prev.Done, Total: prev.Total})
	case engine.StageCanceled:
		a.setAct(id, activity{Stage: "canceled"})
	case engine.StagePrepareFailed:
		canContinue := p.Prepared != nil && p.Prepared.Report != nil && p.Prepared.Report.AdHocIdentityRefusal()
		a.setAct(id, activity{Stage: "failed", Err: friendlyError(p.Error), RawErr: p.Error, CanContinue: canContinue})
	case engine.StageFailed, engine.StageCheckFailed, engine.StageInstallFailed:
		a.setAct(id, activity{Stage: "failed", Err: friendlyError(p.Error), RawErr: p.Error})
	}
}

// askContinueUpgrade opens the confirmation dialog for an ad-hoc update
// that cannot be authenticated by its publisher.
func (a *app) askContinueUpgrade(id string) {
	if a.b == nil {
		return
	}
	// The confirmation dialog must open even while another upgrade (or a
	// batch) is still running; confirmation queues the retry until the
	// current work finishes instead of silently swallowing the click.
	a.forceTarget.Set(id)
	a.forceAsk.Set(true)
}

// confirmContinueUpgrade is the alert's destructive button: install the
// update anyway with the identity gate downgraded to a warning. When a
// batch or another upgrade is busy, the retry waits for it to finish.
func (a *app) confirmContinueUpgrade() {
	id := a.forceTarget.Peek()
	a.forceAsk.Set(false)
	if id == "" {
		return
	}
	// The task is waiting at the ad-hoc gate inside the running batch queue:
	// it re-verifies with the identity gate downgraded and rejoins the
	// install line right where it stands.
	if q := a.currentQueue(); q != nil {
		q.Confirm(id)
		return
	}
	if a.busy.Peek() || a.checking.Peek() {
		a.pendingContinue = id
		a.updateAct(func(m map[string]activity) {
			if _, ok := m[id]; ok {
				m[id] = activity{Stage: "queued", Detail: "等待当前更新结束后继续安装"}
			}
		})
		if a.ctx != nil {
			a.ctx.Toast("已排队：当前更新结束后继续安装 " + a.appName(id))
		}
		return
	}
	a.startUpgradeWith(id, true)
}

// drainPendingContinue starts a queued "continue anyway" retry once no other
// upgrade is running. Call it on the main thread after busy is cleared.
func (a *app) drainPendingContinue() {
	id := a.pendingContinue
	if id == "" || a.busy.Peek() || a.checking.Peek() {
		return
	}
	a.pendingContinue = ""
	a.startUpgradeWith(id, true)
}

// skipBlocked reports whether the skip actions must stay disabled for id: a
// check is running, or the app itself has work in flight. A busy upgrade of
// another app does not block skipping.
func (a *app) skipBlocked(id string) bool {
	return a.checking.Peek() || stageInProgress(a.actFor(id).Stage)
}

// skipRow remembers that the pending update of a row is skipped.
func (a *app) skipRow(r row) {
	if a.b == nil || a.skipBlocked(r.BundleID) {
		return
	}
	if _, err := a.b.Skip(r.BundleID); err != nil {
		a.notice.Set("跳过失败：" + err.Error())
		return
	}
	a.reload()
	if a.ctx != nil {
		a.ctx.Toast("已跳过 " + r.Name + " " + r.Latest)
	}
}

// clearSkipRow offers the pending update of a skipped row again.
func (a *app) clearSkipRow(r row) {
	if a.b == nil || a.skipBlocked(r.BundleID) {
		return
	}
	if err := a.b.ClearSkip(r.BundleID); err != nil {
		a.notice.Set("取消跳过失败：" + err.Error())
		return
	}
	a.reload()
	if a.ctx != nil {
		a.ctx.Toast("已恢复 " + r.Name + " 的更新提示")
	}
}

// recheckPermissions runs the doctor checks again and reports the result;
// the settings page stays open either way.
func (a *app) recheckPermissions() {
	a.refreshDoctor()
	if a.permStatus.Peek() != engine.CheckFail {
		if a.ctx != nil {
			a.ctx.Toast("权限已就绪")
		}
		return
	}
	if a.ctx != nil {
		a.ctx.Toast("还没有获得 App 管理权限")
	}
}

// repoURL is Farrier's source repository, opened from the settings page.
const repoURL = "https://github.com/gexiaosen/Farrier"

// toggleNav opens p in the main area, or returns to the updates list when p
// is already showing.
func (a *app) toggleNav(p page) {
	if a.page.Peek() == p {
		a.page.Set(pageMain)
		return
	}
	a.openPage(p)
}

// copyDiagnostics writes the doctor report to the clipboard.
func (a *app) copyDiagnostics() {
	var b strings.Builder
	ver := a.version
	if ver == "" {
		ver = "dev"
	}
	fmt.Fprintf(&b, "Farrier %s\n", ver)
	fmt.Fprintf(&b, "Lucent UI tokens sha256 %s\n\n", lucentTokensSHA256)
	checks := a.checks.Peek()
	if len(checks) == 0 {
		b.WriteString("(自检尚未运行)\n")
	}
	for _, c := range checks {
		fmt.Fprintf(&b, "%s [%s]: %s\n", checkName(c.Name), c.Status, c.Detail)
	}
	if a.ctx == nil {
		return
	}
	a.ctx.WriteClipboard(b.String())
	a.ctx.Toast("已复制诊断信息")
}

// wingetUpgradeCommand turns the stored handoff "winget:<id>" value into a
// copyable upgrade command.
func wingetUpgradeCommand(latestURL string) string {
	id := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(latestURL), "winget:"))
	if id == "" || id == strings.TrimSpace(latestURL) {
		return "winget upgrade"
	}
	return `winget upgrade --id "` + id + `"`
}
