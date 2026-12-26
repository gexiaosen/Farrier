// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gexiaosen/farrier/internal/engine"
)

// settingsPage groups the preferences that used to live under 权限与自检
// into four compact cards: general switches, temp storage, permissions and
// the about / diagnostics block. The full doctor report is folded away.
func (a *app) settingsPage() {
	ui.Column().Style(stylePageBody, a.pagePadding(12, 20, 12, 20)).Children(func() {
		a.pageSubHeader("设置", func() string {
			return "外观、更新行为、权限与存储清理"
		}, "返回更新")
		a.banner()
		ui.ScrollView().Style(s.Of(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))).Children(func() {
			// While a permission blocks upgrades, bring its card directly
			// under General so its actions stay on the first screen at the
			// default window height; otherwise storage comes first.
			ui.Column().Style(s.Of(s.Width(s.Fill), s.Padding(0), s.Gap(8))).Children(func() {
				a.settingsGeneralCard()
				ui.Show(func() bool { return a.permStatus.Get() == engine.CheckFail }, func() {
					a.settingsAccessCard()
					a.settingsStorageCard()
				}, func() {
					a.settingsStorageCard()
					a.settingsAccessCard()
				})
				a.settingsAboutCard()
			})
		})
	})
}

// settingsCard is one titled settings group.
func settingsCard(title string, body func()) {
	ui.Column().Style(s.Of(
		s.Width(s.Fill),
		s.Padding(11, 14),
		s.Gap(7),
		s.Radius(lucentRadius.Panel),
		s.Background(cSurface.Alpha(0.94)),
		s.BorderWidth(1), s.BorderColor(cHairline),
		s.Overflow(s.Clip),
	)).Children(func() {
		ui.Text(title).Style(s.Of(s.FontSize(lucentType.CardTitle), s.FontWeight(s.Semibold), s.TextColor(cInkPrimary)))
		body()
	})
}

func settingsDivider() {
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(cHairline))
}

// settingsGeneralCard holds the appearance picker and behavior switches.
func (a *app) settingsGeneralCard() {
	settingsCard("通用", func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(7)).Children(func() {
			a.settingsAppearanceRow()
			settingsDivider()
			a.settingsToggleRow(
				"登录时启动",
				"登录 macOS 后在后台启动 Farrier，由系统「登录项」管理。",
				a.launchAtLogin, "登录时启动", a.onLaunchAtLoginChange,
			)
			settingsDivider()
			a.settingsToggleRow(
				"启动后自动检查更新",
				"打开 Farrier 时自动扫描并检查一次更新源。",
				a.autoCheck, "启动后自动检查更新", a.onAutoCheckChange,
			)
			settingsDivider()
			a.settingsToggleRow(
				"更新完成后重新打开 App",
				"替换成功后自动启动新版本；关闭时只完成替换，不自动打开。",
				a.relaunch, "更新完成后重新打开 App", a.onRelaunchChange,
			)
			settingsDivider()
			a.settingsToggleRow(
				"使用系统代理",
				"检查与下载走系统代理（HTTP / HTTPS / SOCKS）；关闭后直接连接。",
				a.useSystemProxy, "使用系统代理", a.onUseSystemProxyChange,
			)
		})
	})
}

// settingsAppearanceRow chooses light, dark or follow-system appearance.
// The segmented control uses a sliding brand lens like the sidebar filter,
// so selection reads the same across the app.
func (a *app) settingsAppearanceRow() {
	ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(14), s.Align(s.Center))).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text("外观").Style(s.Of(s.FontSize(lucentType.Body), s.FontWeight(s.Medium), s.TextColor(cInkPrimary)))
			ui.Text("选择明暗，或跟随系统外观。").Style(styleCaption)
		})
		const segW float32 = 74
		lensX := ui.AnimateTo(func() float32 {
			return 3 + float32(a.appearance.Get())*segW
		}, transLens)
		seg := ui.SegmentedBase(a.appearance)
		seg.Group.Style(s.Of(
			s.Direction(s.Horizontal), s.Width(3*segW+6), s.Height(34), s.Padding(3), s.Gap(0), s.Align(s.Center),
			s.Radius(lucentRadius.Tile), s.Background(cSurfaceSoft), s.BorderWidth(1), s.BorderColor(cHairline),
		)).Label("外观").OnChange(a.onAppearanceChange)
		seg.Group.Children(func() {
			ui.Box().Style(s.Of(
				s.Position(s.Absolute), s.Top(3), s.Left(0), s.Width(segW), s.Height(28), s.Radius(9),
				s.Background(cSelFill),
				s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: cShadow.Alpha(0.16)}),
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

func (a *app) settingsToggleRow(title, desc string, on *ui.Signal[bool], label string, onChange func()) {
	ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(14), s.Align(s.Center))).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.Of(s.FontSize(lucentType.Body), s.FontWeight(s.Medium), s.TextColor(cInkPrimary)))
			ui.Text(desc).Style(styleCaption)
		})
		ui.Switch(on, "").Label(label).OnChange(onChange)
	})
}

// settingsStorageCard shows and moves the temp directory used for
// downloads and staging, and controls cleanup of leftovers and old-version
// backups so they never pile up.
func (a *app) settingsStorageCard() {
	settingsCard("存储与清理", func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
				ui.Text("临时文件目录").Style(s.Of(s.FontSize(lucentType.Body), s.FontWeight(s.Medium), s.TextColor(cInkPrimary)))
				ui.Text("下载的安装包与解压后的暂存副本放在这里；更新成功、失败或校验未通过后会自动清理。").Style(styleCaption)
			})
			ui.Row().Style(s.Of(
				s.Width(s.Fill), s.Height(36), s.Padding(0, 10), s.Gap(7), s.Align(s.Center),
				s.Radius(lucentRadius.Small), s.Background(cSurfaceSoft), s.BorderWidth(1), s.BorderColor(cHairline),
			)).Children(func() {
				ui.Icon(icoFolder).Style(s.Width(14), s.Height(14), s.TextColor(cInkSecondary))
				ui.Text(func() string { return a.cachePath.Get() }).Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cInkPrimary), s.SingleLine(true), s.Grow(1)))
				ui.Text(func() string {
					if a.cacheDir.Get() != "" {
						return "自定义"
					}
					return "默认"
				}).Style(styleMeta)
			})
			ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))).Children(func() {
				ui.Button("更改…").Tooltip("选择新的临时文件目录").Style(btnSecondary, s.Height(32)).
					Disabled(func() bool { return a.busy.Get() || a.checking.Get() }).
					OnClick(a.chooseCacheDir)
				ui.Show(func() bool { return a.cacheDir.Get() != "" }, func() {
					ui.Button("恢复默认").Style(btnSecondary, s.Height(32)).
						Disabled(func() bool { return a.busy.Get() || a.checking.Get() }).
						OnClick(a.resetCacheDir)
				})
				ui.Button("打开").Tooltip("在访达中打开临时文件目录").Style(btnSecondary, s.Height(32)).
					OnClick(a.openCacheDir)
				ui.Spacer()
				ui.Text(func() string { return a.cacheUsageText() }).Style(s.Of(styleMeta, s.FontFeatures("tnum")))
				ui.Button("清理").Tooltip("删除已下载的安装包与暂存副本").Style(btnSecondary, s.Height(32)).
					Disabled(func() bool { return a.busy.Get() || a.checking.Get() || a.cacheBytes.Get() == 0 }).
					OnClick(a.cleanCache)
			})
			settingsDivider()
			ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(12), s.Align(s.Center))).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text("保留旧版本备份").Style(s.Of(s.FontSize(lucentType.Body), s.FontWeight(s.Medium), s.TextColor(cInkPrimary)))
					ui.Text(func() string { return a.backupUsageText() }).Style(s.Of(styleMeta, s.SingleLine(true), s.FontFeatures("tnum")))
				})
				ui.Button("清理备份").Tooltip("删除所有旧版本备份").Style(btnSecondary, s.Height(28)).
					Disabled(func() bool { return a.busy.Get() || a.checking.Get() || a.backupCount.Get() == 0 }).
					OnClick(a.cleanBackups)
				ui.Switch(a.keepBackups, "").Label("保留旧版本备份").OnChange(a.onKeepBackupsChange)
			})
		})
	})
}

// settingsAccessCard keeps only the two checks that gate a real upgrade:
// App Management permission and the install helper.
func (a *app) settingsAccessCard() {
	settingsCard("权限与助手", func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			a.settingsStatusRow(icoShield, "App 管理权限", func() string {
				if a.permStatus.Get() == engine.CheckFail {
					return "需要允许 Farrier 修改 /Applications，才能替换已安装的 App。"
				}
				return a.permDetail.Get()
			}, a.permStatus)
			ui.Show(func() bool { return a.permStatus.Get() == engine.CheckFail }, func() {
				ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(6), s.Padding(8, 10), s.Radius(lucentRadius.Small), s.Background(cSurfaceSoft), s.BorderWidth(1), s.BorderColor(cHairline))).Children(func() {
					ui.Text("前往 系统设置 → 隐私与安全性 → App 管理，打开 Farrier 的开关，再回来点「重新检查」。").Style(styleCaption)
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Button("").Label("打开系统设置").Style(btnSecondary, s.Height(32)).OnClick(a.openSettings).Children(func() {
							ui.Icon(icoExternal).Style(s.Width(13), s.Height(13))
							ui.Text("打开系统设置").Style(s.NoWrap(true))
						})
						ui.Button("").Label("重新检查").Style(btnSecondary, s.Height(32)).OnClick(a.recheckPermissions).Children(func() {
							ui.Icon(icoRefresh).Style(s.Width(13), s.Height(13))
							ui.Text("重新检查").Style(s.NoWrap(true))
						})
					})
				})
			})
			settingsDivider()
			a.settingsStatusRow(icoTray, "安装助手", a.helperDetail.Get, a.helperStatus)
		})
	})
}

// settingsStatusRow is one named doctor check with its live status badge.
func (a *app) settingsStatusRow(ic *ui.SVG, title string, detail func() string, status *ui.Signal[string]) {
	ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(10), s.Align(s.Center))).Children(func() {
		ui.Icon(ic).Style(s.Width(18), s.Height(18), s.TextColor(func() s.Color {
			return checkTone(status.Get()).text()
		}))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.Of(s.FontSize(lucentType.Body), s.FontWeight(s.Medium), s.TextColor(cInkPrimary)))
			ui.Text(detail).Style(styleCaption)
		})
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
}

// settingsAboutCard holds the version, diagnostics actions and the folded
// full self-check report.
func (a *app) settingsAboutCard() {
	settingsCard("关于与诊断", func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
				a.emblem(32)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
					ui.Text(a.aboutTitle()).Style(s.Of(s.FontSize(lucentType.Body), s.FontWeight(s.Semibold), s.TextColor(cInkPrimary)))
					ui.Text("GPL-3.0-or-later · 本机软件更新器 · 开源在 GitHub").Style(s.Of(styleCaption, s.SingleLine(true)))
				})
				ui.Text("Lucent UI tokens " + shortToken()).Style(styleMeta)
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Button("").Label("复制诊断信息").Style(btnSecondary, s.Height(32)).OnClick(a.copyDiagnostics).Children(func() {
					ui.Icon(icoCopy).Style(s.Width(13), s.Height(13))
					ui.Text("复制诊断信息").Style(s.NoWrap(true))
				})
				ui.Button("").Label("GitHub 仓库").Style(btnSecondary, s.Height(32)).OnClick(func() {
					if a.ctx != nil {
						a.ctx.OpenURL(repoURL)
					}
				}).Children(func() {
					ui.Icon(icoExternal).Style(s.Width(13), s.Height(13))
					ui.Text("GitHub 仓库").Style(s.NoWrap(true))
				})
			})
			settingsDivider()
			ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Icon(icoShield).Style(s.Width(14), s.Height(14), s.TextColor(cInkSecondary))
					ui.Text(func() string { return fmt.Sprintf("完整自检明细（%d 项）", len(a.checks.Get())) }).Style(s.Of(s.FontSize(lucentType.Body), s.FontWeight(s.Medium), s.TextColor(cInkPrimary)))
					ui.Text(func() string { return a.checksSummary() }).Style(styleMeta)
					ui.Spacer()
					ui.Button(func() string {
						if a.checksOpen.Get() {
							return "收起"
						}
						return "展开"
					}).Tooltip("展开或收起完整自检明细").Style(btnChipStyle).
						OnClick(func() { a.checksOpen.Set(!a.checksOpen.Peek()) })
				})
				ui.Show(a.checksOpen, func() {
					ui.Show(func() bool { return len(a.checks.Get()) == 0 }, func() {
						ui.Text("自检还没有运行。").Style(styleCaption)
					}, func() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
							ui.For(func() []engine.DoctorCheck { return a.checks.Get() },
								func(c engine.DoctorCheck) string { return c.Name },
								func(c engine.DoctorCheck) { a.checkRow(c) })
						})
					})
				})
			})
		})
	})
}

func (a *app) checkRow(c engine.DoctorCheck) {
	t := checkTone(c.Status)
	ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
		ui.Box().Style(s.Of(
			s.Width(20), s.Height(20), s.Radius(999), s.Align(s.Center), s.Justify(s.Center),
			s.Background(t.fill()),
		)).Children(func() {
			ui.Text(checkGlyph(c.Status)).Style(s.Of(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(t.onFill())))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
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

func shortToken() string {
	if len(lucentTokensSHA256) > 12 {
		return lucentTokensSHA256[:12]
	}
	return lucentTokensSHA256
}

func (a *app) openSettings() {
	if a.ctx != nil {
		a.ctx.OpenURL(appSettingsURL)
	}
}
