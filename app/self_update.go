// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/engine"
)

// selfCheckInterval limits automatic self-update checks to once per day;
// manual checks from Settings always run.
var (
	selfCheckInterval = 24 * time.Hour
	quitApp           = mygo.App.Quit
)

type selfCheckRecord struct {
	LastCheckedAt int64 `json:"last_checked_at"`
}

func selfCheckStatePath() string {
	return filepath.Join(config.DataDir(), "self-update.json")
}

func selfCheckDue(now time.Time) bool {
	data, err := os.ReadFile(selfCheckStatePath())
	if err != nil {
		return true
	}
	var rec selfCheckRecord
	if err := json.Unmarshal(data, &rec); err != nil || rec.LastCheckedAt <= 0 {
		return true
	}
	age := now.Sub(time.Unix(rec.LastCheckedAt, 0))
	return age < 0 || age >= selfCheckInterval
}

func recordSelfCheck(now time.Time) {
	path := selfCheckStatePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	data, err := json.Marshal(selfCheckRecord{LastCheckedAt: now.Unix()})
	if err != nil {
		return
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

// scheduleSelfCheck queues the automatic self-update check after launch,
// at most once per day when the launch check setting is enabled.
func (a *app) scheduleSelfCheck() {
	if a.b == nil || strings.TrimSpace(a.version) == "" || !a.b.Settings().AutoCheckOnLaunch {
		return
	}
	if !selfCheckDue(time.Now()) {
		return
	}
	time.AfterFunc(autoCheckDelay, func() {
		a.post(func() {
			if a.b == nil || a.busy.Peek() || a.selfChecking.Peek() {
				return
			}
			a.startSelfCheck(false)
		})
	})
}

// startSelfCheck asks GitHub for Farrier's own latest release. Calling it
// with manual=true from Settings always checks; automatic checks only run
// when the daily gate allows it.
func (a *app) startSelfCheck(manual bool) {
	if a.b == nil || a.selfChecking.Peek() || a.busy.Peek() {
		return
	}
	if strings.TrimSpace(a.version) == "" {
		if manual && a.ctx != nil {
			a.ctx.Toast("开发构建不支持自更新")
		}
		return
	}
	a.selfChecking.Set(true)
	go func() {
		info, err := a.b.CheckSelf(context.Background(), a.version)
		recordSelfCheck(time.Now())
		a.post(func() {
			a.selfChecking.Set(false)
			if err != nil {
				a.selfUpdate.Set(selfUpdateState{Checked: true, Err: err.Error()})
				if manual && a.ctx != nil {
					a.ctx.Toast("检查 Farrier 更新失败：" + friendlyError(err.Error()))
				}
				return
			}
			a.selfUpdate.Set(selfUpdateState{
				Checked:   true,
				Available: info.Available,
				Latest:    info.Latest,
				Size:      info.AssetSize,
			})
			if manual && a.ctx != nil {
				if info.Available {
					a.ctx.Toast("发现 Farrier " + info.Latest)
				} else {
					a.ctx.Toast("Farrier 已是最新")
				}
			}
		})
	}()
}

// startSelfUpgrade downloads, verifies and installs Farrier's newest
// release. Once the detached helper has started, Farrier quits so the
// helper can swap the bundle/AppImage/installer and reopen the new version.
func (a *app) startSelfUpgrade() { a.startSelfUpgradeWith(false) }

func (a *app) startSelfUpgradeWith(allowUnverifiedIdentity bool) {
	if a.b == nil || a.busy.Peek() || a.checking.Peek() || a.selfChecking.Peek() {
		return
	}
	if strings.TrimSpace(a.version) == "" {
		return
	}
	if !a.selfUpdate.Peek().Available {
		return
	}
	id := engine.SelfBundleID
	a.busy.Set(true)
	a.notice.Set("")
	a.setAct(id, activity{Stage: "queued"})
	run, ctx := a.beginRun(id)
	go func() {
		res, err := a.b.UpgradeSelf(ctx, a.version, engine.UpgradeOptions{
			Relaunch:                true,
			Wait:                    upgradeWait,
			AllowUnverifiedIdentity: allowUnverifiedIdentity,
			KeepBackups:             a.keepBackups.Peek(),
			Progress:                func(p engine.Progress) { a.post(func() { a.applyProgress(id, p) }) },
			OnHelperStarted: func() {
				a.post(func() {
					// The helper is now waiting for this process to exit
					// before it replaces Farrier and relaunches it.
					if a.ctx != nil {
						quitApp()
					}
				})
			},
		})
		a.endRun(run)
		a.post(func() {
			a.busy.Set(false)
			a.finishSelfUpgrade(res, err)
		})
	}()
}

func (a *app) finishSelfUpgrade(res engine.UpgradeResult, err error) {
	id := engine.SelfBundleID
	if errors.Is(err, engine.ErrPaused) {
		prev := a.actFor(id)
		a.setAct(id, activity{Stage: "paused", Done: prev.Done, Total: prev.Total})
		a.drainPendingContinue()
		return
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		a.setAct(id, activity{})
		if a.ctx != nil {
			a.ctx.Toast("已取消更新 Farrier")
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
		a.setAct(id, activity{Stage: "failed", Err: friendlyError(msg), RawErr: msg, CanContinue: canContinue})
		a.drainPendingContinue()
		return
	}
	if res.UpToDate {
		a.selfUpdate.Set(selfUpdateState{Checked: true, Latest: res.To})
		a.setAct(id, activity{})
		if a.ctx != nil {
			a.ctx.Toast("Farrier 已是最新")
		}
		a.drainPendingContinue()
		return
	}
	// The helper normally relaunches Farrier after this process quits; if
	// it reported success before the quit landed, keep the UI consistent.
	a.selfUpdate.Set(selfUpdateState{Checked: true, Latest: res.To})
	a.setAct(id, activity{})
	if a.ctx != nil {
		a.ctx.Toast("已更新 Farrier → " + res.To)
	}
	a.drainPendingContinue()
}

// selfUpdateFailed reports whether the last self-update attempt failed.
func (a *app) selfUpdateFailed() bool {
	return a.lookupActValue(engine.SelfBundleID).Stage == "failed"
}

// selfUpdateIdle reports whether the top-level action button should show.
func (a *app) selfUpdateIdle() bool {
	switch a.lookupActValue(engine.SelfBundleID).Stage {
	case "", "done", "canceled":
		return true
	default:
		return false
	}
}

// selfUpdateActive reports whether an upgrade is in progress (not failed).
func (a *app) selfUpdateActive() bool {
	switch a.lookupActValue(engine.SelfBundleID).Stage {
	case "queued", "downloading", "pausing", "paused", "verifying", "installing", "canceling":
		return true
	default:
		return false
	}
}

func (a *app) selfUpdateActionAvailable() bool {
	return a.selfUpdate.Get().Available && strings.TrimSpace(a.version) != ""
}

// selfUpdateSummary is the quiet one-line status appended to the About
// subtitle. Available updates get a compact badge beside the title instead,
// and errors, failures and active progress have their own inline row below
// the header so this line stays short.
func (a *app) selfUpdateSummary() string {
	if strings.TrimSpace(a.version) == "" {
		return "开发构建不支持自更新"
	}
	if a.selfChecking.Get() || a.selfUpdateActive() || a.selfUpdateFailed() {
		return ""
	}
	st := a.selfUpdate.Get()
	if st.Err != "" || st.Available {
		return ""
	}
	if st.Checked {
		return "已是最新"
	}
	return ""
}

// selfUpdateBadge marks an available update right beside the version number,
// leaving the license/status caption short enough never to truncate.
func (a *app) selfUpdateBadge() {
	ui.Show(func() bool { return a.selfUpdateIdle() && a.selfUpdateActionAvailable() }, func() {
		ui.Row().Style(s.Of(
			s.Height(22), s.Padding(0, 8), s.Radius(999), s.Align(s.Center),
			s.Background(cPositiveFill), s.TextColor(cPositiveOn),
		)).Children(func() {
			ui.Text(func() string { return "可更新 " + a.selfUpdate.Get().Latest }).
				Style(s.Of(s.FontSize(lucentType.Caption), s.FontWeight(s.Medium), s.NoWrap(true)))
		})
	})
}

// selfUpdateError is the check failure shown below the About header; the
// header action stays available so the user can retry immediately.
func (a *app) selfUpdateError() string {
	st := a.selfUpdate.Get()
	if a.selfChecking.Get() || st.Err == "" {
		return ""
	}
	return "检查失败：" + friendlyError(st.Err)
}

// selfUpdateHeaderButton is the last action in the About header: a quiet
// "检查更新" pill normally, a single primary "立即更新" when a new release is
// known, and the state placeholder ("更新中…" / "重试") during an upgrade.
// Keeping the slot filled with one fixed-width pill stops the neighbouring
// diagnostics buttons from jumping as the state changes.
func (a *app) selfUpdateHeaderButton() {
	ui.Show(func() bool { return a.selfUpdateIdle() && a.selfUpdateActionAvailable() }, func() {
		ui.Button("").Label("立即更新").Tooltip("下载并安装 Farrier 新版本，完成后自动重新打开").
			Disabled(func() bool { return a.busy.Get() || a.checking.Get() || a.selfChecking.Get() }).
			Style(btnPrimaryStyle, s.Height(30), s.Width(100)).OnClick(a.startSelfUpgrade).Children(func() {
			ui.Icon(icoTray).Style(s.Width(13), s.Height(13))
			ui.Text("立即更新").Style(s.NoWrap(true))
		})
	})
	ui.Show(func() bool { return a.selfUpdateIdle() && !a.selfUpdateActionAvailable() }, func() {
		ui.Button("").Label(func() string {
			if a.selfChecking.Get() {
				return "检查中…"
			}
			return "检查更新"
		}).Tooltip("检查 Farrier 自己的新版本").
			Disabled(func() bool {
				return a.selfChecking.Get() || a.busy.Get() || strings.TrimSpace(a.version) == ""
			}).
			Style(btnSecondary, s.Height(30), s.Width(100)).
			OnClick(func() { a.startSelfCheck(true) }).Children(func() {
			ui.Show(func() bool { return a.selfChecking.Get() },
				func() { ui.Spinner().Style(s.Width(13), s.Height(13)) },
				func() { ui.Icon(icoRefresh).Style(s.Width(13), s.Height(13)) })
			ui.Text(func() string {
				if a.selfChecking.Get() {
					return "检查中…"
				}
				return "检查更新"
			}).Style(s.NoWrap(true))
		})
	})
	ui.Show(func() bool { return !a.selfUpdateIdle() }, func() {
		id := engine.SelfBundleID
		ui.Button("").Label(func() string { return a.selfUpdateActiveLabel() }).
			Disabled(func() bool {
				return !a.selfUpdateFailed() || a.busy.Get() || a.checking.Get() || a.selfChecking.Get()
			}).
			Style(btnSecondary, s.Height(30), s.Width(100)).
			OnClick(a.startSelfUpgrade).Children(func() {
			ui.Show(func() bool {
				return !a.selfUpdateFailed() && a.actStage(id) != "paused"
			}, func() { ui.Spinner().Style(s.Width(13), s.Height(13)) })
			ui.Show(a.selfUpdateFailed, func() {
				ui.Icon(icoRefresh).Style(s.Width(13), s.Height(13))
			})
			ui.Show(func() bool {
				return !a.selfUpdateFailed() && a.actStage(id) == "paused"
			}, func() {
				ui.Icon(icoPause).Style(s.Width(13), s.Height(13))
			})
			ui.Text(func() string { return a.selfUpdateActiveLabel() }).Style(s.NoWrap(true))
		})
	})
}

// selfUpdateActiveLabel names the header pill while an update is running or
// has failed: paused reads as paused instead of spinning, failed offers retry.
func (a *app) selfUpdateActiveLabel() string {
	if a.selfUpdateFailed() {
		return "重试"
	}
	if a.actStage(engine.SelfBundleID) == "paused" {
		return "已暂停"
	}
	return "更新中…"
}

// selfUpdateStatus is the inline detail beneath the About header. It only
// appears for real feedback—download progress, a failed check or a failed
// install—and uses no extra card or title row, so the About surface stays
// one piece.
func (a *app) selfUpdateStatus() {
	id := engine.SelfBundleID
	ui.Show(a.selfUpdateActive, func() {
		ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(8))).Children(func() {
			ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))).Children(func() {
				ui.Text(func() string { return a.actStageText(id) }).
					Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cInkSecondary), s.Grow(1)))
				ui.Show(func() bool { return a.actPercentOnly(id) != "" }, func() {
					ui.Text(func() string { return a.actPercentText(id) }).
						Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cInkSecondary), s.NoWrap(true), s.FontFeatures("tnum")))
				})
			})
			ui.ProgressBar(func() float64 { return a.actFraction(id) }).
				Style(s.Of(s.Width(s.Fill), s.Height(6), s.Radius(3), s.Background(cHairline))).
				Label("Farrier 更新进度")
			ui.Show(func() bool {
				switch a.actStage(id) {
				case "downloading", "paused", "queued", "verifying":
					return true
				}
				return false
			}, func() {
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))).Children(func() {
					ui.Show(func() bool { return a.actStage(id) == "downloading" }, func() {
						ui.Button("暂停").Tooltip("暂停下载，已下载的部分会保留").
							Style(btnSecondary, s.Height(30)).OnClick(func() { a.pauseUpgrade(id) })
					})
					ui.Show(func() bool { return a.actStage(id) == "paused" }, func() {
						ui.Button("继续下载").Tooltip("从上次停下的位置继续下载").
							Style(btnSecondary, s.Height(30)).OnClick(func() { a.resumeUpgrade(id) })
					})
					ui.Button("取消更新").Tooltip("取消这次更新并清理临时文件").
						Style(btnSecondary, s.Height(30)).OnClick(func() { a.cancelUpgrade(id) })
					ui.Spacer()
				})
			})
		})
	})

	ui.Show(func() bool {
		return !a.selfUpdateActive() && !a.selfUpdateFailed() && a.selfUpdateError() != ""
	}, func() {
		ui.Text(func() string { return a.selfUpdateError() }).
			Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cNegative)))
	})

	ui.Show(a.selfUpdateFailed, func() {
		ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(8))).Children(func() {
			ui.Text(func() string {
				msg := friendlyError(a.actErr(id))
				if msg == "" {
					msg = "更新没有完成，请稍后重试。"
				}
				return msg
			}).Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cNegative)))
			ui.Show(func() bool { return a.actCanContinue(id) }, func() {
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))).Children(func() {
					ui.Button("继续安装…").Tooltip("跳过身份连续性检查，继续安装 Farrier 更新").
						Style(btnSecondary, s.Height(30)).OnClick(func() { a.askContinueUpgrade(id) })
					ui.Spacer()
				})
			})
		})
	})
}
