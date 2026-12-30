// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"runtime"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gexiaosen/farrier/internal/engine"
	"github.com/gexiaosen/farrier/internal/settings"
)

// settingsPage lays preferences out as a calm dashboard: General and
// Storage sit in a responsive two-column card grid, the permission/helper
// health strip follows, and About closes the page. The full doctor list is
// not shown; only checks that need attention surface, inside the About card.
func (a *app) settingsPage() {
	ui.Column().DragWindow().Style(stylePageBody, a.pagePadding(12, 20, 12, 20)).Children(func() {
		a.pageSubHeader("设置", nil, "返回更新")
		a.banner()
		ui.ScrollView().Style(s.Of(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))).Children(func() {
			ui.Column().Style(s.Of(s.Width(s.Fill), s.Padding(0, 0, 16, 0), s.Gap(lucentDensity.CardPadding))).Children(func() {
				ui.Box().Style(s.Of(
					s.Width(s.Fill),
					s.Columns(s.RepeatAutoFit(s.Fr(1).Min(320))),
					s.Gap(lucentDensity.CardPadding),
				)).Children(func() {
					a.settingsGeneralCard()
					a.settingsStorageCard()
				})
				a.settingsAccessCard()
				a.settingsAboutCard()
			})
		})
	})
}

var settingsCardStyle = s.Of(
	s.Width(s.Fill),
	s.Padding(20),
	s.Gap(14),
	s.Radius(lucentRadius.Card),
	s.Background(cSurface.Alpha(0.90)),
	s.BorderWidth(1), s.BorderColor(cHairline),
	s.Shadow(s.BoxShadow{Y: lucentElevation.ContentShadowY, Blur: lucentElevation.ContentShadowBlur, Color: cShadow.Alpha(0.06)}),
	s.Overflow(s.Clip),
)

// settingsCard is one titled settings group with a small section icon.
func settingsCard(icon *ui.SVG, title string, body func()) {
	ui.Column().Style(settingsCardStyle).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))).Children(func() {
			ui.Icon(icon).Style(s.Width(16), s.Height(16), s.TextColor(cInkSecondary))
			ui.Text(title).Style(styleCardTitle)
		})
		body()
	})
}

var settingsRowLabel = s.Of(s.FontSize(lucentType.Body), s.FontWeight(s.Medium), s.TextColor(cInkPrimary))

// settingsGeneralCard holds the appearance picker and behavior switches.
func (a *app) settingsGeneralCard() {
	settingsCard(icoGear, "通用", func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(lucentDensity.ContentGap)).Children(func() {
			a.settingsAppearanceRow()
			ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
				a.settingsToggleRow("登录时启动", a.launchAtLogin, "登录时启动", a.onLaunchAtLoginChange)
				a.settingsToggleRow("启动后自动检查更新", a.autoCheck, "启动后自动检查更新", a.onAutoCheckChange)
				a.settingsToggleRow("更新完成后重新打开 App", a.relaunch, "更新完成后重新打开 App", a.onRelaunchChange)
				a.settingsToggleRow("使用系统代理", a.useSystemProxy, "使用系统代理", a.onUseSystemProxyChange)
			})
			// Download preferences: how many apps fetch at once and the
			// total threads shared by all downloads.
			a.settingsDownloadTile()
		})
	})
}

// settingsSelectStyle is the compact dropdown trigger used inside settings
// tiles: the current value and a chevron in a small rounded field.
var settingsSelectStyle = s.Of(
	btnBase,
	s.Width(64), s.Height(30), s.Padding(0, 8), s.Radius(8), s.Gap(4),
	s.Justify(s.Center), s.Background(cSurface), s.BorderWidth(1), s.BorderColor(cHairline),
	s.TextColor(cInkPrimary),
	s.Hover(s.Background(cHover), s.BorderColor(cStroke)),
	s.Pressed(s.Background(cPressed), s.Y(0), s.Scale(0.97)),
)

// settingsMenuStyle is the floating panel of the download dropdowns: a
// compact rounded card that lines up with the trigger it opens from.
var settingsMenuStyle = s.Of(
	s.Width(64), s.Padding(4), s.Gap(2),
	s.Radius(10), s.Background(cSurface), s.BorderWidth(1), s.BorderColor(cHairline),
	s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: cShadow.Alpha(0.16)}),
)

// settingsMenuOptionStyle is one row of a settings dropdown: a compact
// rounded item whose focused (also hovered) row takes the soft hover fill.
var settingsMenuOptionStyle = s.Of(
	s.Width(s.Fill), s.Height(28), s.Padding(0, 6), s.Radius(6), s.Gap(5),
	s.Justify(s.Center), s.Align(s.Center), s.Background(s.Transparent),
	s.TextColor(cInkPrimary),
	s.Focused(s.Background(cHover)),
	s.Pressed(s.Background(cPressed)),
)

// settingsDownloadTile holds the two download preferences in one soft tile:
// 同时下载任务数 (1..5) and 下载线程数 (1..64), each chosen from a dropdown.
// The thread count is one total cap shared by every download running at
// once.
func (a *app) settingsDownloadTile() {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Padding(lucentDensity.ControlGap), s.Gap(lucentDensity.ControlGap),
		s.Radius(lucentRadius.Tile), s.Background(cSurfaceSoft),
	)).Children(func() {
		a.settingsSelectRow("同时下载任务数", a.dlConcurrency, a.dlTasksOpen, countOptions(settings.MaxDownloadConcurrency), a.onDownloadTasksPick)
		a.settingsSelectRow("下载线程数", a.dlConnections, a.dlThreadsOpen, settings.DownloadThreadOptions, a.onDownloadThreadsPick)
	})
}

// countOptions returns 1..max, the choices of the task-count dropdown.
func countOptions(max int) []int {
	out := make([]int, 0, max)
	for n := 1; n <= max; n++ {
		out = append(out, n)
	}
	return out
}

// settingsSelectRow is a tile row with its label on the left and a compact
// dropdown showing the current value on the right. Its menu is drawn in the
// window with the tile's own compact panel and option styles instead of the
// large default menu skin.
func (a *app) settingsSelectRow(title string, value *ui.Signal[int], open *ui.Signal[bool], options []int, onPick func(int)) {
	ui.Row().Style(s.Of(s.Width(s.Fill), s.Height(36), s.Gap(lucentDensity.ControlGap), s.Align(s.Center))).Children(func() {
		ui.Text(title).Style(s.Of(s.Grow(1), settingsRowLabel))
		m := ui.MenuBase(open)
		m.Trigger.
			Label(func() string { return fmt.Sprintf("%s：%d", title, value.Get()) }).
			Style(settingsSelectStyle).
			Children(func() {
				ui.Text(func() string { return strconv.Itoa(value.Get()) }).Style(s.Of(
					s.FontSize(lucentType.Body), s.FontWeight(s.Medium), s.TextColor(cInkPrimary),
					s.FontFeatures("tnum"), s.NoWrap(true),
				))
				ui.Icon(icoChevronDown).Style(s.Width(11), s.Height(11), s.TextColor(cInkSecondary))
			})
		m.Popup(func(panel ui.Element) {
			panel.Style(settingsMenuStyle)
			for _, n := range options {
				n := n
				m.Item().
					Label(strconv.Itoa(n)).
					Checked(func() bool { return value.Get() == n }).
					Style(settingsMenuOptionStyle).
					OnClick(func() { onPick(n) }).
					Children(func() {
						ui.Box().Style(s.Width(12), s.Height(12), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
							ui.Show(func() bool { return value.Get() == n }, func() {
								ui.Icon(icoCheck).Style(s.Width(11), s.Height(11), s.TextColor(cInkPrimary))
							})
						})
						ui.Text(strconv.Itoa(n)).Style(s.Of(
							s.FontSize(lucentType.Body), s.FontWeight(s.Medium),
							s.TextColor(cInkPrimary), s.FontFeatures("tnum"),
						))
					})
			}
		}, ui.Placement{Align: s.End, Offset: 6})
	})
}

// settingsAppearanceRow chooses light, dark or follow-system appearance.
// The segmented control uses the same capsule track and sliding ink lens as
// the sidebar filter, so selection reads the same across the app.
func (a *app) settingsAppearanceRow() {
	ui.Row().Style(s.Of(s.Width(s.Fill), s.Height(lucentDensity.ControlRow), s.Gap(lucentDensity.ControlGap), s.Align(s.Center))).Children(func() {
		ui.Text("外观").Style(s.Of(s.Grow(1), settingsRowLabel))
		const segW float32 = 74
		lensX := ui.AnimateTo(func() float32 {
			return 3 + float32(a.appearance.Get())*segW
		}, transLens)
		seg := ui.SegmentedBase(a.appearance)
		seg.Group.Style(s.Of(
			s.Direction(s.Horizontal), s.Width(3*segW+6), s.Height(34), s.Padding(3), s.Gap(0), s.Align(s.Center),
			s.Radius(999), s.Background(cSurfaceSoft), s.BorderWidth(1), s.BorderColor(cHairline),
		)).Label("外观").OnChange(a.onAppearanceChange)
		seg.Group.Children(func() {
			ui.Box().Style(s.Of(
				s.Position(s.Absolute), s.Top(3), s.Left(0), s.Width(segW), s.Height(28), s.Radius(999),
				s.Background(cSelFill), s.BorderWidth(1), s.BorderColor(cSelRim),
				s.Shadow(s.BoxShadow{Y: 2, Blur: 8, Color: cShadow.Alpha(0.12)}),
			), ui.LivePose(ui.AnimatedPose{X: lensX}))
			for i := range appearanceLabels {
				idx := i
				seg.Segment().Label(appearanceLabels[idx]).Style(s.Of(
					s.Grow(1), s.Height(28), s.Align(s.Center), s.Justify(s.Center),
					s.Cursor(s.CursorPointer), s.TextColor(cInkSecondary),
					ui.Animate(transHover),
					s.Hover(s.TextColor(cInkPrimary)),
					s.Checked(s.TextColor(cSelOnFill)),
				)).Children(func() {
					ui.Text(appearanceLabels[idx]).Style(s.Of(s.FontSize(12), s.FontWeight(s.Medium), s.NoWrap(true)))
				})
			}
		})
	})
}

func (a *app) settingsToggleRow(title string, on *ui.Signal[bool], label string, onChange func()) {
	ui.Row().Style(s.Of(s.Width(s.Fill), s.Height(lucentDensity.ControlRow), s.Gap(lucentDensity.ControlGap), s.Align(s.Center))).Children(func() {
		ui.Text(title).Style(s.Of(s.Grow(1), settingsRowLabel))
		ui.Switch(on, "").Label(label).OnChange(onChange)
	})
}

// settingsStorageCard shows and moves the temp directory used for
// downloads and staging, and controls cleanup of leftovers and old-version
// backups so they never pile up.
func (a *app) settingsStorageCard() {
	settingsCard(icoArchive, "存储与清理", func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(lucentDensity.ContentGap)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))).Children(func() {
					ui.Text("临时文件目录").Style(s.Of(s.Grow(1), settingsRowLabel))
					ui.Text(func() string { return a.cacheUsageText() }).Style(s.Of(styleMeta, s.SingleLine(true), s.FontFeatures("tnum")))
				})
				ui.Row().Style(s.Of(
					s.Width(s.Fill), s.Height(lucentDensity.ControlRow), s.Padding(0, lucentDensity.ControlGap), s.Gap(8), s.Align(s.Center),
					s.Radius(lucentRadius.Tile), s.Background(cSurfaceSoft),
				)).Children(func() {
					ui.Icon(icoFolder).Style(s.Width(15), s.Height(15), s.TextColor(cInkSecondary))
					ui.Text(func() string { return a.cachePath.Get() }).Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cInkPrimary), s.SingleLine(true), s.Grow(1)))
					ui.Text(func() string {
						if a.cacheDir.Get() != "" {
							return "自定义"
						}
						return "默认"
					}).Style(styleMeta)
				})
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(6), s.Align(s.Center))).Children(func() {
					ui.Button("更改…").Tooltip("选择新的临时文件目录").Style(btnSecondary).
						Disabled(func() bool { return a.busy.Get() || a.checking.Get() }).
						OnClick(a.chooseCacheDir)
					ui.Show(func() bool { return a.cacheDir.Get() != "" }, func() {
						ui.Button("恢复默认").Style(btnSecondary).
							Disabled(func() bool { return a.busy.Get() || a.checking.Get() }).
							OnClick(a.resetCacheDir)
					})
					ui.Button("打开").Tooltip("打开临时文件目录").Style(btnSecondary).
						OnClick(a.openCacheDir)
					ui.Spacer()
					ui.Button("清理").Tooltip("删除已下载的安装包与暂存副本").Style(btnSecondary).
						Disabled(func() bool { return a.busy.Get() || a.checking.Get() || a.cacheBytes.Get() == 0 }).
						OnClick(a.cleanCache)
				})
			})
			// Backup is a secondary group: a filled tile separates it from
			// the temp directory without hairline rules.
			ui.Column().Style(s.Of(
				s.Width(s.Fill), s.Padding(lucentDensity.ControlGap), s.Gap(8),
				s.Radius(lucentRadius.Tile), s.Background(cSurfaceSoft),
			)).Children(func() {
				ui.Row().Style(s.Of(s.Width(s.Fill), s.MinHeight(28), s.Gap(lucentDensity.ControlGap), s.Align(s.Center))).Children(func() {
					ui.Text("保留旧版本备份").Style(s.Of(s.Grow(1), settingsRowLabel))
					ui.Switch(a.keepBackups, "").Label("保留旧版本备份").OnChange(a.onKeepBackupsChange)
				})
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))).Children(func() {
					ui.Text(func() string { return a.backupUsageText() }).Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cInkSecondary), s.Grow(1), s.SingleLine(true), s.FontFeatures("tnum")))
					ui.Button("清理备份").Tooltip("删除所有旧版本备份").Style(btnSecondary).
						Disabled(func() bool { return a.busy.Get() || a.checking.Get() || a.backupCount.Get() == 0 }).
						OnClick(a.cleanBackups)
				})
			})
		})
	})
}

// settingsAccessCard keeps only the two checks that gate a real upgrade:
// App Management permission and the install helper. A healthy row shows
// just the name and its ready badge; technical detail appears only when a
// check needs attention.
func (a *app) settingsAccessCard() {
	settingsCard(icoShield, "权限与助手", func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			ui.Box().Style(s.Of(
				s.Width(s.Fill),
				s.Columns(s.RepeatAutoFit(s.Fr(1).Min(230))),
				s.Gap(lucentDensity.ContentGap),
			)).Children(func() {
				// App Management is a macOS gate; Linux AppImage updates
				// live in user-writable folders, so only the helper row shows.
				if runtime.GOOS == "darwin" {
					a.settingsStatusItem(icoShield, "App 管理权限", func() string {
						if a.permStatus.Get() == engine.CheckFail {
							return "需要允许 Farrier 修改 /Applications，才能替换已安装的 App。"
						}
						return a.permDetail.Get()
					}, a.permStatus)
				}
				a.settingsStatusItem(icoTray, "安装助手", a.helperDetail.Get, a.helperStatus)
			})
			ui.Show(func() bool { return a.appManagementBlocked() }, func() {
				ui.Row().Style(s.Of(
					s.Width(s.Fill), s.Padding(10, lucentDensity.ControlGap), s.Gap(lucentDensity.ContentGap), s.Align(s.Center),
					s.Radius(lucentRadius.Tile), s.Background(cSurfaceSoft),
				)).Children(func() {
					ui.Text("在系统设置 → 隐私与安全性 → App 管理里打开 Farrier 的开关。").Style(s.Of(styleCaption, s.Grow(1), s.MinWidth(0)))
					ui.Row().Style(s.Of(s.Gap(6), s.Align(s.Center))).Children(func() {
						ui.Button("").Label("打开系统设置").Style(btnSecondary, s.Height(30)).OnClick(a.openSettings).Children(func() {
							ui.Icon(icoExternal).Style(s.Width(13), s.Height(13))
							ui.Text("打开系统设置").Style(s.NoWrap(true))
						})
						ui.Button("").Label("重新检查").Style(btnSecondary, s.Height(30)).OnClick(a.recheckPermissions).Children(func() {
							ui.Icon(icoRefresh).Style(s.Width(13), s.Height(13))
							ui.Text("重新检查").Style(s.NoWrap(true))
						})
					})
				})
			})
		})
	})
}

// settingsStatusItem is one compact health item laid out in a soft tile:
// icon, title and badge share the same vertical center, and the detail line
// appears only when the check needs attention.
func (a *app) settingsStatusItem(ic *ui.SVG, title string, detail func() string, status *ui.Signal[string]) {
	ui.Row().Style(s.Of(
		s.Width(s.Fill), s.MinHeight(48), s.Padding(10, lucentDensity.ControlGap),
		s.Gap(10), s.Align(s.Center),
		s.Radius(lucentRadius.Tile), s.Background(cSurfaceSoft),
	)).Children(func() {
		ui.Box().Style(s.Of(
			s.Width(32), s.Height(32), s.Radius(10), s.Align(s.Center), s.Justify(s.Center),
			s.Background(func() s.Color { return checkTone(status.Get()).fill() }),
		)).Children(func() {
			ui.Icon(ic).Style(s.Width(17), s.Height(17), s.TextColor(func() s.Color { return checkTone(status.Get()).onFill() }))
		})
		ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(4))).Children(func() {
			ui.Row().Style(s.Of(s.Width(s.Fill), s.MinHeight(28), s.Gap(8), s.Align(s.Center))).Children(func() {
				ui.Text(title).Style(s.Of(s.FontSize(lucentType.Body), s.FontWeight(s.Medium), s.TextColor(cInkPrimary), s.NoWrap(true)))
				ui.Spacer()
				ui.Row().Style(
					badgeBase,
					s.Background(func() s.Color { return checkTone(status.Get()).fill() }),
					s.TextColor(func() s.Color { return checkTone(status.Get()).onFill() }),
					s.BorderColor(func() s.Color { return checkTone(status.Get()).border() }),
				).Children(func() {
					ui.Text(func() string { return checkGlyph(status.Get()) }).Style(s.Of(s.FontSize(11), s.FontWeight(s.Bold)))
					ui.Text(func() string { return checkBadge(status.Get()) }).Style(s.Of(s.FontSize(lucentType.Caption), s.FontWeight(s.Medium), s.NoWrap(true)))
				})
			})
			ui.Show(func() bool { return status.Get() != engine.CheckOK && detail() != "" }, func() {
				ui.Text(detail).Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cInkSecondary)))
			})
		})
	})
}

// settingsAboutCard holds the version, diagnostics actions and—only when
// something is wrong—the checks that need attention. Farrier's own update
// status and action live inline in the header instead of a separate inset
// card, so the About card stays a single calm surface. There is no full
// self-check list to expand.
func (a *app) settingsAboutCard() {
	settingsCard(icoMark, "关于与诊断", func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(12), s.Align(s.Center))).Children(func() {
				a.emblem(34)
				ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(2))).Children(func() {
					ui.Row().Style(s.Of(s.Gap(8), s.Align(s.Center))).Children(func() {
						ui.Text(a.aboutTitle()).Style(s.Of(s.FontSize(lucentType.Body), s.FontWeight(s.Semibold), s.TextColor(cInkPrimary)))
						a.selfUpdateBadge()
					})
					ui.Text(func() string { return a.aboutSubtitle() }).
						Style(s.Of(styleCaption, s.SingleLine(true)))
				})
				ui.Row().Style(s.Of(s.Gap(6), s.Align(s.Center), s.Wrap(true), s.Justify(s.End))).Children(func() {
					ui.Button("").Label("反馈问题").Tooltip("在 GitHub 上预填问题，由你确认后提交").
						Style(btnSecondary, s.Height(30)).OnClick(a.reportGeneralIssue).Children(func() {
						ui.Icon(icoExternal).Style(s.Width(13), s.Height(13))
						ui.Text("反馈问题").Style(s.NoWrap(true))
					})
					ui.Button("").Label("复制诊断信息").Style(btnSecondary, s.Height(30)).OnClick(a.copyDiagnostics).Children(func() {
						ui.Icon(icoCopy).Style(s.Width(13), s.Height(13))
						ui.Text("复制诊断信息").Style(s.NoWrap(true))
					})
					ui.Button("").Label("GitHub 仓库").Style(btnSecondary, s.Height(30)).OnClick(func() {
						if a.ctx != nil {
							a.ctx.OpenURL(repoURL)
						}
					}).Children(func() {
						ui.Icon(icoExternal).Style(s.Width(13), s.Height(13))
						ui.Text("GitHub 仓库").Style(s.NoWrap(true))
					})
					a.selfUpdateHeaderButton()
				})
			})
			a.selfUpdateStatus()
			ui.Show(func() bool { return len(a.settingsIssues()) > 0 }, func() {
				ui.Column().Style(s.Of(
					s.Width(s.Fill), s.Padding(10, lucentDensity.ControlGap), s.Gap(9),
					s.Radius(lucentRadius.Tile), s.Background(cSurfaceSoft),
				)).Children(func() {
					ui.Text("需要处理").Style(s.Of(s.FontSize(lucentType.Caption), s.FontWeight(s.Medium), s.TextColor(cInkSecondary)))
					ui.For(func() []engine.DoctorCheck { return a.settingsIssues() },
						func(c engine.DoctorCheck) string { return c.Name },
						func(c engine.DoctorCheck) { a.settingsIssueRow(c) })
				})
			})
		})
	})
}

// settingsIssues returns only doctor checks that need attention. App
// Management and the helper already have their own rows in 权限与助手, so
// they are not repeated here.
func (a *app) settingsIssues() []engine.DoctorCheck {
	checks := a.checks.Get()
	var out []engine.DoctorCheck
	for _, c := range checks {
		if c.Name == engine.AppManagementCheck || c.Name == engine.HelperCheck {
			continue
		}
		if c.Status == engine.CheckFail || c.Status == engine.CheckWarn {
			out = append(out, c)
		}
	}
	return out
}

func (a *app) settingsIssueRow(c engine.DoctorCheck) {
	t := checkTone(c.Status)
	ui.Row().Style(s.Width(s.Fill), s.Gap(9), s.Align(s.Start)).Children(func() {
		ui.Box().Style(s.Of(
			s.Width(20), s.Height(20), s.Radius(999), s.Align(s.Center), s.Justify(s.Center),
			s.Background(t.fill()),
		)).Children(func() {
			ui.Text(checkGlyph(c.Status)).Style(s.Of(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(t.onFill())))
		})
		ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(1))).Children(func() {
			ui.Text(checkName(c.Name)).Style(s.Of(s.FontSize(lucentType.Caption), s.FontWeight(s.Semibold), s.TextColor(cInkPrimary)))
			if c.Detail != "" {
				ui.Text(c.Detail).Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cInkSecondary)))
			}
		})
		ui.Text(checkBadge(c.Status)).Style(s.Of(s.FontSize(lucentType.DenseMetadata), s.FontWeight(s.Medium), s.TextColor(t.text()), s.NoWrap(true)))
	})
}

func (a *app) aboutTitle() string {
	if a.version == "" {
		return "Farrier 开发构建"
	}
	return "Farrier " + a.version
}

// aboutSubtitle keeps the license and the one-line self-update status on the
// same caption line, so update feedback never needs a second title row.
func (a *app) aboutSubtitle() string {
	line := "GPL-3.0-or-later"
	if summary := a.selfUpdateSummary(); summary != "" {
		line += " · " + summary
	}
	return line
}

func (a *app) openSettings() {
	if a.ctx != nil {
		a.ctx.OpenURL(appSettingsURL)
	}
}
