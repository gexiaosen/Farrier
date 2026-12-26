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

// startUpgrade upgrades one app in the background. Call it on the main
// thread.
func (a *app) startUpgrade(id string) { a.startUpgradeWith(id, false) }

// startUpgradeWith runs one upgrade; allowUnverifiedIdentity is set only
// after the user confirmed installing an ad-hoc app with no verifiable
// source signature.
func (a *app) startUpgradeWith(id string, allowUnverifiedIdentity bool) {
	if a.b == nil || a.busy.Peek() || a.checking.Peek() {
		return
	}
	target, ok := a.findInstalled(id)
	if !ok {
		return
	}
	a.busy.Set(true)
	a.notice.Set("")
	a.setAct(id, activity{Stage: "queued"})
	go func() {
		res, err := a.b.Upgrade(context.Background(), target, engine.UpgradeOptions{
			Relaunch:                a.relaunchEnabled(),
			Wait:                    upgradeWait,
			AllowUnverifiedIdentity: allowUnverifiedIdentity,
			KeepBackups:             a.keepBackups.Peek(),
			Progress:                func(p engine.Progress) { a.post(func() { a.applyProgress(id, p) }) },
		})
		a.post(func() {
			a.busy.Set(false)
			a.finishUpgrade(id, target.Name, res, err)
		})
	}()
}

// finishUpgrade records the outcome of one upgrade on the main thread.
func (a *app) finishUpgrade(id, name string, res engine.UpgradeResult, err error) {
	if err != nil {
		msg := res.Error
		if msg == "" {
			msg = err.Error()
		}
		canContinue := res.Checks != nil && res.Checks.AdHocIdentityRefusal()
		a.setAct(id, activity{Stage: "failed", Err: msg, CanContinue: canContinue})
		a.reload()
		return
	}
	a.setAct(id, activity{})
	a.reload()
	if a.ctx == nil {
		return
	}
	if res.UpToDate {
		a.ctx.Toast(name + " 已是最新")
		return
	}
	a.ctx.Toast("已更新 " + name + " → " + res.To)
}

// startUpgradeAll upgrades every app with a pending update, one after
// another, in the background. A failure on one app does not stop the rest.
func (a *app) startUpgradeAll() {
	if a.b == nil || a.busy.Peek() || a.checking.Peek() {
		return
	}
	targets := map[string]bool{}
	for _, r := range a.rows.Peek() {
		if r.Status == statusUpdate {
			targets[r.BundleID] = true
		}
	}
	if len(targets) == 0 {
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
	a.busy.Set(true)
	a.updateAct(func(m map[string]activity) {
		for id := range targets {
			m[id] = activity{Stage: "queued"}
		}
	})
	go func() {
		for _, target := range apps {
			_, _ = a.b.Upgrade(context.Background(), target, engine.UpgradeOptions{
				Relaunch:    relaunch,
				Wait:        upgradeWait,
				KeepBackups: keepBackups,
				Progress: func(p engine.Progress) {
					a.post(func() { a.applyProgress(target.BundleID, p) })
				},
			})
		}
		a.post(func() {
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
			if a.ctx == nil {
				return
			}
			if failed > 0 {
				a.ctx.Toast(fmt.Sprintf("全部更新完成：%d 个成功，%d 个失败", done, failed))
			} else {
				a.ctx.Toast(fmt.Sprintf("已更新 %d 个 App", done))
			}
		})
	}()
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
	case engine.StagePrepareFailed:
		canContinue := p.Prepared != nil && p.Prepared.Report != nil && p.Prepared.Report.AdHocIdentityRefusal()
		a.setAct(id, activity{Stage: "failed", Err: p.Error, CanContinue: canContinue})
	case engine.StageFailed, engine.StageCheckFailed, engine.StageInstallFailed:
		a.setAct(id, activity{Stage: "failed", Err: p.Error})
	}
}

// askContinueUpgrade opens the confirmation dialog for an ad-hoc update
// that cannot be authenticated by its publisher.
func (a *app) askContinueUpgrade(id string) {
	if a.b == nil || a.busy.Peek() {
		return
	}
	a.forceTarget.Set(id)
	a.forceAsk.Set(true)
}

// confirmContinueUpgrade is the alert's destructive button: install the
// update anyway with the identity gate downgraded to a warning.
func (a *app) confirmContinueUpgrade() {
	id := a.forceTarget.Peek()
	a.forceAsk.Set(false)
	if id == "" {
		return
	}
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
