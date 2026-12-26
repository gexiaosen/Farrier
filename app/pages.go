// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gexiaosen/farrier/internal/engine"
	"github.com/gexiaosen/farrier/internal/store"
)

// bigEmptyCard is the calm empty state of a whole page.
func (a *app) bigEmptyCard(title, hint string) {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(32), s.Gap(10),
		s.Radius(lucentRadius.Hero), s.Background(cSurface.Alpha(0.94)), s.BorderWidth(1), s.BorderColor(cHairline),
	)).Children(func() {
		ui.Box().Style(s.Of(s.Width(56), s.Height(56), s.Radius(18), s.Background(cSurfaceSoft), s.Align(s.Center), s.Justify(s.Center))).Children(func() {
			ui.Icon(icoHistory).Style(s.Width(26), s.Height(26), s.TextColor(cInkTertiary))
		})
		ui.Text(title).Style(styleSection)
		ui.Text(hint).Style(styleCaption)
	})
}

// pageSubHeader is the shared title + back button header of the secondary
// pages.
func (a *app) pageSubHeader(title string, subtitle func() string, back string) {
	ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(stylePageTitle)
			ui.Text(subtitle).Style(s.Of(styleCaption, s.SingleLine(true)))
		})
		ui.Button(back).Style(btnSecondary).OnClick(func() { a.openPage(pageMain) })
	})
}

// historyPage lists recent upgrade attempts across every app.
func (a *app) historyPage() {
	ui.Column().Style(stylePageBody).Children(func() {
		a.pageSubHeader("更新记录", a.historySummary, "返回更新")
		a.banner()
		ui.Show(func() bool { return len(a.allHist.Get()) == 0 }, func() {
			a.bigEmptyCard("还没有更新记录", "用 Farrier 更新过的 App 会记录在这里，方便回看版本与排查失败原因。")
		}, func() {
			ui.ScrollView().Style(s.Of(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))).Children(func() {
				ui.Column().Style(styleCardQuiet, s.Padding(6), s.Gap(0)).Children(func() {
					ui.For(func() []store.HistoryEntry { return a.allHist.Get() },
						func(h store.HistoryEntry) int64 { return h.ID },
						func(h store.HistoryEntry) { a.historyPageRow(h) })
				})
			})
		})
	})
}

func (a *app) historyPageRow(h store.HistoryEntry) {
	t, glyph := historyTone(h.Status)
	ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Padding(10), s.Gap(10), s.Align(s.Center), s.Radius(lucentRadius.Tile),
	)).Children(func() {
		ui.Box().Style(s.Of(
			s.Width(24), s.Height(24), s.Radius(999), s.Align(s.Center), s.Justify(s.Center),
			s.Background(t.fill()),
		)).Children(func() {
			ui.Text(glyph).Style(s.Of(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(t.onFill())))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(func() string { return a.appName(h.BundleID) }).Style(s.Of(
					s.FontSize(lucentType.Body), s.FontWeight(s.Semibold), s.TextColor(cInkPrimary), s.SingleLine(true),
				))
				ui.Text(h.From + " → " + h.To).Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cInkSecondary), s.NoWrap(true)))
			})
			ui.Text(h.BundleID).Style(s.Of(styleMeta, s.SingleLine(true)))
			if h.Error != "" {
				ui.Text(h.Error).Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cNegative)))
			}
		})
		ui.Column().Style(s.Gap(1), s.Align(s.End)).Children(func() {
			ui.Text(historyStatus(h.Status)).Style(s.Of(s.FontSize(lucentType.Caption), s.FontWeight(s.Medium), s.TextColor(t.text()), s.NoWrap(true)))
			ui.Text(formatWhen(h.At)).Style(styleMeta)
		})
	})
}

// permissionPage shows the App Management onboarding when needed, and the
// complete doctor report either way.
func (a *app) permissionPage() {
	ui.Column().Style(stylePageBody).Children(func() {
		a.pageSubHeader("权限与自检", func() string {
			return "替换 App 需要 App 管理权限与安装助手；下面是最近一次自检的结果。"
		}, "返回更新")
		a.banner()
		ui.ScrollView().Style(s.Of(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))).Children(func() {
			ui.Column().Style(s.Of(s.Width(s.Fill), s.Padding(0, 2, 4, 0), s.Gap(14))).Children(func() {
				ui.Show(func() bool { return a.permStatus.Get() == engine.CheckFail }, a.permissionOnboarding, a.permissionReady)
				a.helperCard()
				a.checksCard()
				a.aboutCard()
			})
		})
	})
}

func (a *app) permissionOnboarding() {
	ui.Column().Style(styleCard, s.Radius(lucentRadius.Hero), s.Padding(20), s.Gap(12)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Icon(icoShield).Style(s.Width(20), s.Height(20), s.TextColor(cNegative))
			ui.Text("开启 App 管理权限").Style(styleSection)
			ui.Spacer()
			staticBadge("!", "需要处理", toneNegative)
		})
		ui.Text("Farrier 需要把新版本替换进 /Applications。开启 App 管理权限后，系统可能会要求输入密码或退出正在运行的 App。").Style(styleBody)
		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			onboardingStep("1", "打开系统设置 → 隐私与安全性 → App 管理")
			onboardingStep("2", "打开 Farrier 的开关")
			onboardingStep("3", "回到这里点「重新检查」")
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text("自检详情").Style(s.Of(s.FontSize(lucentType.Caption), s.FontWeight(s.Medium), s.TextColor(cInkSecondary)))
			ui.Text(func() string { return a.permDetail.Get() }).Style(styleCaption)
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.PrimaryButton("").Label("打开系统设置").Style(btnPrimaryStyle).OnClick(a.openSettings).Children(func() {
				ui.Icon(icoExternal).Style(s.Width(14), s.Height(14))
				ui.Text("打开系统设置").Style(s.NoWrap(true))
			})
			ui.Button("").Label("重新检查").Style(btnSecondary).OnClick(a.recheckPermissions).Children(func() {
				ui.Icon(icoRefresh).Style(s.Width(14), s.Height(14))
				ui.Text("重新检查").Style(s.NoWrap(true))
			})
		})
	})
}

func onboardingStep(num, text string) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Box().Style(s.Of(s.Width(20), s.Height(20), s.Radius(999), s.Background(cSurfaceSoft), s.Align(s.Center), s.Justify(s.Center))).Children(func() {
			ui.Text(num).Style(s.Of(s.FontSize(lucentType.DenseMetadata), s.FontWeight(s.Bold), s.TextColor(cInkSecondary)))
		})
		ui.Text(text).Style(s.Of(s.FontSize(lucentType.Body), s.TextColor(cInkPrimary), s.Grow(1)))
	})
}

func (a *app) permissionReady() {
	ui.Column().Style(styleCardQuiet).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Icon(icoShield).Style(s.Width(18), s.Height(18), s.TextColor(func() s.Color {
				return checkTone(a.permStatus.Get()).text()
			}))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text("App 管理权限").Style(s.Of(s.FontSize(lucentType.CardTitle), s.FontWeight(s.Semibold), s.TextColor(cInkPrimary)))
				ui.Text(func() string { return a.permDetail.Get() }).Style(styleCaption)
			})
			ui.Row().Style(
				badgeBase,
				s.Background(func() s.Color { return checkTone(a.permStatus.Get()).fill() }),
				s.TextColor(func() s.Color { return checkTone(a.permStatus.Get()).onFill() }),
				s.BorderColor(func() s.Color { return checkTone(a.permStatus.Get()).border() }),
			).Children(func() {
				ui.Text(func() string { return checkGlyph(a.permStatus.Get()) }).Style(s.Of(s.FontSize(11), s.FontWeight(s.Bold)))
				ui.Text(func() string { return checkBadge(a.permStatus.Get()) }).Style(s.Of(s.FontSize(lucentType.Caption), s.FontWeight(s.Medium), s.NoWrap(true)))
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Button("").Label("打开系统设置").Style(btnSecondary).OnClick(a.openSettings).Children(func() {
				ui.Icon(icoExternal).Style(s.Width(14), s.Height(14))
				ui.Text("打开系统设置").Style(s.NoWrap(true))
			})
			ui.Button("").Label("重新检查").Style(btnSecondary).OnClick(a.recheckPermissions).Children(func() {
				ui.Icon(icoRefresh).Style(s.Width(14), s.Height(14))
				ui.Text("重新检查").Style(s.NoWrap(true))
			})
		})
	})
}

func (a *app) helperCard() {
	ui.Column().Style(styleCardQuiet).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Icon(icoTray).Style(s.Width(18), s.Height(18), s.TextColor(func() s.Color {
				return checkTone(a.helperStatus.Get()).text()
			}))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text("安装助手").Style(s.Of(s.FontSize(lucentType.CardTitle), s.FontWeight(s.Semibold), s.TextColor(cInkPrimary)))
				ui.Text(func() string { return a.helperDetail.Get() }).Style(styleCaption)
			})
			ui.Row().Style(
				badgeBase,
				s.Background(func() s.Color { return checkTone(a.helperStatus.Get()).fill() }),
				s.TextColor(func() s.Color { return checkTone(a.helperStatus.Get()).onFill() }),
				s.BorderColor(func() s.Color { return checkTone(a.helperStatus.Get()).border() }),
			).Children(func() {
				ui.Text(func() string { return checkGlyph(a.helperStatus.Get()) }).Style(s.Of(s.FontSize(11), s.FontWeight(s.Bold)))
				ui.Text(func() string { return checkBadge(a.helperStatus.Get()) }).Style(s.Of(s.FontSize(lucentType.Caption), s.FontWeight(s.Medium), s.NoWrap(true)))
			})
		})
		ui.Text("farrier-helper 负责退出正在运行的 App、原子替换并在失败时回滚。").Style(styleCaption)
	})
}

func (a *app) checksCard() {
	ui.Column().Style(styleCardQuiet).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Icon(icoShield).Style(s.Width(15), s.Height(15), s.TextColor(cInkSecondary))
			ui.Text("自检明细").Style(styleSection)
			ui.Spacer()
			ui.Text(func() string {
				if n := len(a.checks.Get()); n > 0 {
					return fmt.Sprintf("%d 项", n)
				}
				return ""
			}).Style(styleMeta)
		})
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

func (a *app) aboutCard() {
	ui.Column().Style(styleCardQuiet).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
			a.emblem(30)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Text(a.aboutTitle()).Style(s.Of(s.FontSize(lucentType.CardTitle), s.FontWeight(s.Semibold), s.TextColor(cInkPrimary)))
				ui.Text("GPL-3.0-or-later · 本机软件更新器 · 开源在 GitHub").Style(s.Of(styleCaption, s.SingleLine(true)))
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Button("").Label("复制诊断信息").Style(btnSecondary).OnClick(a.copyDiagnostics).Children(func() {
				ui.Icon(icoCopy).Style(s.Width(14), s.Height(14))
				ui.Text("复制诊断信息").Style(s.NoWrap(true))
			})
			ui.Button("").Label("打开 GitHub 仓库").Style(btnSecondary).OnClick(func() {
				if a.ctx != nil {
					a.ctx.OpenURL(repoURL)
				}
			}).Children(func() {
				ui.Icon(icoExternal).Style(s.Width(14), s.Height(14))
				ui.Text("GitHub 仓库").Style(s.NoWrap(true))
			})
			ui.Spacer()
		})
		ui.Text("Lucent UI tokens " + shortToken()).Style(styleMeta)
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
