// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// markdownOptions is what markdown.View reads its defaults from.
type markdownOptions = markdown.Options

var (
	pageStyle    = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background))
	headerStyle  = s.Of(s.Width(s.Fill), s.Padding(14, 16, 8, 16), s.Gap(4))
	titleStyle   = s.Of(s.FontSize(20), s.FontWeight(s.Bold))
	smallStyle   = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	bodyStyle    = s.Of(s.FontSize(13))
	headerRow    = s.Of(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))
	mainRow      = s.Of(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))
	sidebarStyle = s.Of(s.Width(300), s.Height(s.Fill), s.BorderWidth(0, 1, 0, 0), s.BorderColor(s.Palette.Border))
	rowCard      = s.Of(s.Width(s.Fill), s.Gap(3), s.Padding(9, 12), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.Palette.SurfaceHover)))
	rowName     = s.Of(s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true), s.Grow(1))
	rowVersion  = s.Of(s.FontSize(12), s.TextColor(s.Palette.Accent), s.NoWrap(true))
	detailPane  = s.Of(s.Grow(1), s.Height(s.Fill), s.MinWidth(0))
	detailStyle = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20, 20, 14, 20), s.Gap(10))
	cardStyle   = s.Of(s.Width(s.Fill), s.Padding(14), s.Gap(8), s.Radius(10), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
	bannerStyle = s.Of(s.Width(s.Fill), s.Padding(8, 16), s.Background(s.Palette.Surface), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border))

	emptyCard = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(24))
)

// view makes the window's interface. It runs once, as the window opens;
// what changes afterwards is bound to the app's signals.
func (a *app) view() {
	a.ctx = ui.Current()
	ui.Column().Style(pageStyle).Children(func() {
		ui.Show(func() bool { return a.page.Get() == pagePermission }, a.permissionView, a.mainView)
	})
}

func (a *app) mainView() {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
		// Pick a row to show whenever the tab changes.
		ui.Watch(a.tab.Get, func(int, int) { a.ensureSelection() })
		a.header()
		a.banner()
		ui.Row().Style(mainRow).Children(func() {
			a.sidebar()
			a.detailPane()
		})
	})
}

func (a *app) header() {
	ui.Column().Style(headerStyle).Children(func() {
		ui.Row().Style(headerRow).Children(func() {
			ui.Text("Farrier").Style(titleStyle)
			ui.Spacer()
			ui.Show(a.checking, func() {
				ui.Spinner().Style(s.Width(14), s.Height(14))
			})
			ui.Button(func() string {
				if a.checking.Get() {
					return "正在检查…"
				}
				return "检查更新"
			}).Disabled(func() bool { return a.checking.Get() || a.busy.Get() }).OnClick(a.startCheck)
			ui.Button("权限").OnClick(func() { a.page.Set(pagePermission) })
			ui.PrimaryButton(func() string {
				return fmt.Sprintf("全部更新 (%d)", a.pendingCount())
			}).Disabled(func() bool {
				return a.pendingCount() == 0 || a.checking.Get() || a.busy.Get()
			}).OnClick(a.startUpgradeAll)
		})
		ui.Text(func() string { return a.summary() }).Style(smallStyle)
	})
}

func (a *app) banner() {
	ui.Show(func() bool { return a.notice.Get() != "" }, func() {
		ui.Row().Style(bannerStyle).Children(func() {
			ui.Text(a.notice).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.Danger), s.Grow(1)))
			ui.Button("关闭").OnClick(func() { a.notice.Set("") })
		})
	})
}

func (a *app) sidebar() {
	ui.Column().Style(sidebarStyle).Children(func() {
		ui.Box().Style(s.Of(s.Padding(10, 10, 6, 10))).Children(func() {
			ui.Segmented(a.tab, "可更新", "已跳过", "全部").FillEqually().Label("列表筛选")
		})
		ui.Show(func() bool { return len(a.visibleRows()) == 0 }, func() {
			ui.Box().Style(s.Of(s.Padding(14))).Children(func() {
				ui.Text(func() string { return a.emptyListText() }).Style(smallStyle)
			})
		}, func() {
			ui.List(func() []row { return a.visibleRows() }, func(r row) string { return r.BundleID }, a.listRow).
				EstimatedRowHeight(56).Overscan(3).Style(s.Of(s.Grow(1), s.Width(s.Fill))).Label("应用列表")
		})
	})
}

func (a *app) listRow(r row, _ ui.ListRow) {
	ui.Column().Style(rowCard, s.When(func() bool { return a.selected.Get() == r.BundleID },
		s.Background(s.Palette.Selection), s.Hover(s.Background(s.Palette.Selection)))).
		OnClick(func() { a.selectRow(r.BundleID) }).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(6), s.Align(s.Center))).Children(func() {
			ui.Text(r.Name).Style(rowName)
			ui.Text(versionLine(r)).Style(rowVersion)
		})
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(6), s.Align(s.Center))).Children(func() {
			ui.Text(rowMeta(r)).Style(smallStyle)
			ui.Spacer()
			ui.Text(func() string {
				t, _ := a.rowTrail(r)
				return t
			}).Style(s.Of(s.FontSize(12), s.TextColor(func() s.Color {
				if _, danger := a.rowTrail(r); danger {
					return s.Palette.Danger
				}
				return s.Palette.TextMuted
			})))
		})
	})
}

// rowMeta is the muted line under a list row's name.
func rowMeta(r row) string {
	parts := []string{sourceText(r.Source)}
	if sz := sizeLabel(r.Size); sz != "" {
		parts = append(parts, sz)
	}
	return strings.Join(parts, " · ")
}

func (a *app) detailPane() {
	ui.Column().Style(detailPane).Children(func() {
		ui.Dynamic(a.detailBody)
	})
}

// detailBody is the right-hand pane for the selected row. It runs inside
// ui.Dynamic, so it is built again when the selection or the rows change;
// progress reads the act signal through bindings of its own.
func (a *app) detailBody() {
	r, ok := a.selectedRow()
	if !ok {
		ui.Column().Style(emptyCard).Children(func() {
			ui.Text("从左侧选择一个 App 查看详情").Style(smallStyle)
		})
		return
	}
	ui.Column().Style(detailStyle).Children(func() {
		ui.Row().Style(headerRow).Children(func() {
			ui.Text(r.Name).Style(s.Of(s.FontSize(18), s.FontWeight(s.Bold), s.SingleLine(true), s.Grow(1)))
			ui.Badge(func() string { return a.badgeText(r) })
		})
		ui.Row().Style(s.Of(s.Gap(6), s.Align(s.Center), s.Width(s.Fill))).Children(func() {
			ui.Text(versionLine(r)).Style(bodyStyle)
			ui.Text("·").Style(smallStyle)
			ui.Text(sourceText(r.Source)).Style(smallStyle)
			if sz := sizeLabel(r.Size); sz != "" {
				ui.Text("·").Style(smallStyle)
				ui.Text(sz).Style(smallStyle)
			}
		})
		if r.Err != "" {
			ui.Text(r.Err).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.Danger)))
		}
		ui.Row().Style(s.Of(s.Gap(8), s.Align(s.Center), s.Width(s.Fill))).Children(func() {
			ui.PrimaryButton(func() string {
				if r.Latest != "" {
					return "更新到 " + r.Latest
				}
				return "更新"
			}).Disabled(func() bool {
				return r.Status != statusUpdate || a.busy.Get() || a.checking.Get()
			}).OnClick(func() { a.startUpgrade(r.BundleID) })
			ui.Show(r.Status == statusUpdate, func() {
				ui.Button("跳过此版本").Disabled(func() bool {
					return a.busy.Get() || a.checking.Get()
				}).OnClick(func() { a.skipRow(r) })
			})
			ui.Show(r.Status == statusSkipped, func() {
				ui.Button("取消跳过").Disabled(func() bool {
					return a.busy.Get() || a.checking.Get()
				}).OnClick(func() { a.clearSkipRow(r) })
			})
		})
		a.progressArea(r)
		ui.Divider()
		ui.Show(r.Notes != "", func() {
			ui.ScrollView().Style(s.Of(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))).Children(func() {
				markdown.View(r.Notes, &a.md)
			})
		}, func() {
			ui.Text(noNotesText(r)).Style(smallStyle)
		})
	})
}

// progressArea shows what the upgrade of r is doing, while it runs or
// after it failed.
func (a *app) progressArea(r row) {
	id := r.BundleID
	ui.Show(func() bool {
		_, ok := a.lookupAct(id)
		return ok
	}, func() {
		ui.Column().Style(cardStyle).Children(func() {
			ui.Row().Style(headerRow).Children(func() {
				ui.Text(func() string { return a.actStageText(id) }).Style(s.Of(s.FontSize(13), s.FontWeight(s.Medium)))
				ui.Spacer()
				ui.Text(func() string { return a.actPercentText(id) }).Style(smallStyle)
			})
			ui.Show(func() bool {
				st := a.actStage(id)
				return st != "failed" && st != "done"
			}, func() {
				ui.ProgressBar(func() float64 { return a.actFraction(id) }).
					Style(s.Of(s.Height(6), s.Radius(3))).Label("进度")
			})
			ui.Show(func() bool { return a.actStage(id) == "failed" }, func() {
				ui.Text(func() string { return a.actErr(id) }).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.Danger)))
			})
		})
	})
}

// permissionView is the onboarding page: App Management permission and
// the helper binary, with their live doctor status.
func (a *app) permissionView() {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
		ui.Column().Style(headerStyle).Children(func() {
			ui.Row().Style(headerRow).Children(func() {
				ui.Text("权限与自检").Style(titleStyle)
				ui.Spacer()
				ui.Button("返回").OnClick(func() { a.page.Set(pageMain) })
			})
			ui.Text("替换 App 需要下面两项条件；状态来自刚刚运行的自检。").Style(smallStyle)
		})
		ui.ScrollView().Style(s.Of(s.Grow(1), s.Width(s.Fill))).Children(func() {
			ui.Column().Style(s.Of(s.Width(s.Fill), s.Padding(16, 16, 16, 16), s.Gap(12), s.Align(s.Start))).Children(func() {
				ui.Column().Style(cardStyle).Children(func() {
					ui.Row().Style(headerRow).Children(func() {
						ui.Text("App 管理权限").Style(s.Of(s.FontSize(14), s.FontWeight(s.Semibold)))
						ui.Spacer()
						ui.Badge(func() string { return checkBadge(a.permStatus.Get()) })
					})
					ui.Text("要用新版本替换「应用程序」文件夹里的 App，macOS 需要你允许 Farrier 修改这些 App。").Style(bodyStyle)
					ui.Text("1. 点「打开系统设置」，进入「隐私与安全性」→「App 管理」。").Style(smallStyle)
					ui.Text("2. 打开 Farrier 的开关（如果从终端运行，打开终端 App 的开关）。").Style(smallStyle)
					ui.Text("3. 回到这里点「重新检查」。").Style(smallStyle)
					ui.Text(func() string { return "自检结果：" + a.permDetail.Get() }).Style(smallStyle)
					ui.Row().Style(s.Of(s.Gap(8), s.Align(s.Center))).Children(func() {
						ui.Button("打开系统设置").OnClick(a.openSettings)
						ui.Button("重新检查").OnClick(a.recheckPermissions)
					})
				})
				ui.Column().Style(cardStyle).Children(func() {
					ui.Row().Style(headerRow).Children(func() {
						ui.Text("安装助手 farrier-helper").Style(s.Of(s.FontSize(14), s.FontWeight(s.Semibold)))
						ui.Spacer()
						ui.Badge(func() string { return checkBadge(a.helperStatus.Get()) })
					})
					ui.Text("farrier-helper 负责在 App 退出后把旧版本移到备份、换上新版本，失败时自动回滚。它需要和 Farrier 放在一起，或在 PATH 里。").Style(bodyStyle)
					ui.Text(func() string { return "自检结果：" + a.helperDetail.Get() }).Style(smallStyle)
				})
			})
		})
	})
}

// openSettings opens System Settings at Privacy & Security.
func (a *app) openSettings() {
	if a.ctx == nil {
		return
	}
	a.ctx.OpenURL(appSettingsURL)
}
