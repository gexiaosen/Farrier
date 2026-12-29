// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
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

// batchControl carries the pause/cancel flags shared by the batch goroutine
// and the window handlers. wake is a one-slot channel used while paused.
type batchControl struct {
	mu       sync.Mutex
	paused   bool
	canceled bool
	wake     chan struct{}
}

func newBatchControl() *batchControl {
	return &batchControl{wake: make(chan struct{}, 1)}
}

func (b *batchControl) setPaused(v bool) {
	b.mu.Lock()
	b.paused = v
	b.mu.Unlock()
	b.signal()
}

func (b *batchControl) cancel() {
	b.mu.Lock()
	b.canceled = true
	b.mu.Unlock()
	b.signal()
}

func (b *batchControl) signal() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

func (b *batchControl) snapshot() (paused, canceled bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.paused, b.canceled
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

func (a *app) setBatch(bc *batchControl) {
	a.runMu.Lock()
	a.batch = bc
	a.runMu.Unlock()
}

func (a *app) currentBatch() *batchControl {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	return a.batch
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
	if a.b == nil || a.busy.Peek() || a.checking.Peek() {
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
	a.busy.Set(true)
	a.notice.Set("")
	a.setAct(id, activity{Stage: "queued"})
	run, ctx := a.beginRun(id)
	go func() {
		res, err := a.b.Upgrade(ctx, target, engine.UpgradeOptions{
			Relaunch:                a.relaunchEnabled(),
			Wait:                    upgradeWait,
			AllowUnverifiedIdentity: allowUnverifiedIdentity,
			KeepBackups:             a.keepBackups.Peek(),
			Progress:                func(p engine.Progress) { a.post(func() { a.applyProgress(id, p) }) },
		})
		a.endRun(run)
		a.post(func() {
			a.busy.Set(false)
			a.finishUpgrade(id, target.Name, res, err)
		})
	}()
}

// pauseUpgrade pauses a single app's download; the partial file is kept so
// 「继续下载」 resumes it with a Range request.
func (a *app) pauseUpgrade(id string) {
	if a.b == nil {
		return
	}
	if a.actFor(id).Stage != "downloading" {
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

// resumeUpgrade resumes a paused single-app download.
func (a *app) resumeUpgrade(id string) {
	if a.b == nil || a.busy.Peek() || a.checking.Peek() {
		return
	}
	a.startUpgradeWith(id, false)
}

// cancelUpgrade cancels a running or paused single-app update and removes
// its cached partial download.
func (a *app) cancelUpgrade(id string) {
	if a.b == nil {
		return
	}
	act := a.actFor(id)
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

// finishUpgrade records the outcome of one upgrade on the main thread.
func (a *app) finishUpgrade(id, name string, res engine.UpgradeResult, err error) {
	if errors.Is(err, engine.ErrPaused) {
		prev := a.actFor(id)
		a.setAct(id, activity{Stage: "paused", Done: prev.Done, Total: prev.Total})
		a.reload()
		a.drainPendingContinue()
		return
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		a.setAct(id, activity{})
		a.reload()
		if a.ctx != nil {
			a.ctx.Toast("已取消更新 " + name)
		}
		a.drainPendingContinue()
		return
	}
	if err != nil {
		msg := res.Error
		if msg == "" {
			msg = err.Error()
		}
		canContinue := res.Checks != nil && res.Checks.AdHocIdentityRefusal()
		a.setAct(id, activity{Stage: "failed", Err: friendlyError(msg), CanContinue: canContinue})
		a.reload()
		a.drainPendingContinue()
		return
	}
	a.setAct(id, activity{})
	a.reload()
	if a.ctx != nil {
		if res.UpToDate {
			a.ctx.Toast(name + " 已是最新")
		} else {
			a.ctx.Toast("已更新 " + name + " → " + res.To)
		}
	}
	a.drainPendingContinue()
}

// startUpgradeAll upgrades every app with a pending update, one after
// another, in the background. A failure on one app does not stop the rest.
// The whole queue can be paused, resumed and cancelled.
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
	relaunch := a.relaunchEnabled()
	keepBackups := a.keepBackups.Peek()
	bc := newBatchControl()
	a.setBatch(bc)
	a.busy.Set(true)
	a.batchState.Set("running")
	a.notice.Set("")
	a.updateAct(func(m map[string]activity) {
		for id := range targets {
			m[id] = activity{Stage: "queued"}
		}
	})
	go func() {
		canceled := false
	outer:
		for _, target := range apps {
			if bc.snapshotCanceled() {
				canceled = true
				break
			}
			if bc.snapshotPaused() {
				a.post(func() { a.batchState.Set("paused") })
				if resume, cancelNow := a.waitBatchResume(bc); !resume || cancelNow {
					canceled = cancelNow
					break
				}
				a.post(func() { a.batchState.Set("running") })
			}
			for {
				if bc.snapshotCanceled() {
					canceled = true
					break outer
				}
				run, ctx := a.beginRun(target.BundleID)
				_, err := a.b.Upgrade(ctx, target, engine.UpgradeOptions{
					Relaunch:    relaunch,
					Wait:        upgradeWait,
					KeepBackups: keepBackups,
					Progress: func(p engine.Progress) {
						a.post(func() { a.applyProgress(target.BundleID, p) })
					},
				})
				a.endRun(run)
				if errors.Is(err, engine.ErrPaused) {
					a.post(func() {
						prev := a.actFor(target.BundleID)
						a.setAct(target.BundleID, activity{Stage: "paused", Done: prev.Done, Total: prev.Total})
						a.batchState.Set("paused")
					})
					resume, cancelNow := a.waitBatchResume(bc)
					if !resume || cancelNow {
						if cancelNow {
							_, _ = a.b.CleanAppCache(target.BundleID)
							a.post(func() { a.setAct(target.BundleID, activity{}) })
						}
						canceled = cancelNow
						break outer
					}
					a.post(func() {
						a.updateAct(func(m map[string]activity) {
							if x, ok := m[target.BundleID]; ok && x.Stage == "paused" {
								x.Stage = "queued"
								m[target.BundleID] = x
							}
						})
						a.batchState.Set("running")
					})
					continue // retry the same target and resume its .part
				}
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					a.post(func() { a.setAct(target.BundleID, activity{}) })
					if bc.snapshotCanceled() {
						canceled = true
						break outer
					}
					break
				}
				break
			}
		}
		a.post(func() {
			a.setBatch(nil)
			a.batchState.Set("")
			a.busy.Set(false)
			var done, failed int
			a.updateAct(func(m map[string]activity) {
				for id := range targets {
					switch m[id].Stage {
					case "done":
						done++
						delete(m, id)
					case "failed":
						failed++
					default:
						delete(m, id)
					}
				}
			})
			a.reload()
			if a.ctx != nil {
				switch {
				case canceled && done == 0 && failed == 0:
					a.ctx.Toast("已取消更新")
				case canceled:
					a.ctx.Toast(fmt.Sprintf("已取消更新：%d 个已完成，%d 个失败", done, failed))
				case failed > 0:
					a.ctx.Toast(fmt.Sprintf("全部更新完成：%d 个成功，%d 个失败", done, failed))
				default:
					a.ctx.Toast(fmt.Sprintf("已更新 %d 个 App", done))
				}
			}
			a.drainPendingContinue()
		})
	}()
}

func (b *batchControl) snapshotPaused() bool {
	p, _ := b.snapshot()
	return p
}

func (b *batchControl) snapshotCanceled() bool {
	_, c := b.snapshot()
	return c
}

func (a *app) waitBatchResume(bc *batchControl) (resume, canceled bool) {
	for {
		p, c := bc.snapshot()
		if c {
			return false, true
		}
		if !p {
			return true, false
		}
		<-bc.wake
	}
}

// pauseUpgradeAll pauses the batch queue: the current download stops at the
// next byte boundary and later items wait until 「继续全部」.
func (a *app) pauseUpgradeAll() {
	bc := a.currentBatch()
	if bc == nil {
		return
	}
	bc.setPaused(true)
	a.batchState.Set("pausing")
	run := a.currentRun()
	if run == nil {
		return
	}
	if act := a.actFor(run.id); act.Stage == "downloading" {
		if a.cancelActive(run.id, engine.ErrPaused) {
			a.updateAct(func(m map[string]activity) {
				if x, ok := m[run.id]; ok && x.Stage == "downloading" {
					x.Stage = "pausing"
					m[run.id] = x
				}
			})
		}
	}
}

// resumeUpgradeAll resumes the paused batch queue, including the current
// item's partial download.
func (a *app) resumeUpgradeAll() {
	bc := a.currentBatch()
	if bc == nil {
		return
	}
	bc.setPaused(false)
	a.batchState.Set("running")
}

// cancelUpgradeAll cancels the batch queue and the current item if it has
// not reached the installation step. Installation already handed to the
// helper is allowed to finish; the remaining queue is cleared.
func (a *app) cancelUpgradeAll() {
	bc := a.currentBatch()
	if bc == nil {
		return
	}
	bc.cancel()
	a.batchState.Set("canceling")
	run := a.currentRun()
	if run == nil {
		return
	}
	if act := a.actFor(run.id); act.Stage != "installing" && act.Stage != "paused" {
		if a.cancelActive(run.id, context.Canceled) {
			a.updateAct(func(m map[string]activity) {
				if x, ok := m[run.id]; ok && x.Stage != "installing" {
					x.Stage = "canceling"
					m[run.id] = x
				}
			})
		}
	}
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
		a.setAct(id, activity{Stage: "failed", Err: friendlyError(p.Error), CanContinue: canContinue})
	case engine.StageFailed, engine.StageCheckFailed, engine.StageInstallFailed:
		a.setAct(id, activity{Stage: "failed", Err: friendlyError(p.Error)})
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

// skipRow remembers that the pending update of a row is skipped.
func (a *app) skipRow(r row) {
	if a.b == nil || a.busy.Peek() {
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
	if a.b == nil || a.busy.Peek() {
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
