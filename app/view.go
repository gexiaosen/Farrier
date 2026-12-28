// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/gexiaosen/farrier/internal/model"
)

type markdownOptions = markdown.Options

const (
	filterTabAll = iota
	filterTabSkipped
	filterTabUpdates
)

var filterLabels = [3]string{"全部", "已跳过", "可更新"}

// sidebarContentWidth is the inner width of the sidebar: its 304 DIP width
// minus the 1 DIP right border and the 16 DIP left/right page padding. The
// filter lens and list rows share this exact width so their edges line up.
const (
	sidebarContentWidth float32 = sidebarWidth - 1 - 32
	filterSegmentWidth  float32 = sidebarContentWidth / 3
)

// rowTrailWidth reserves a fixed column for the row's right-hand status
// ("下载 58%", "可更新", …) so progress updates never shift the name column.
const rowTrailWidth float32 = 78

// view is the window's whole content: a static Air layer, a Control-layer
// sidebar, and the current page in the main area. It reads no signal
// directly: everything that changes is a binding, a Show, a For or a Dynamic.
func (a *app) view() {
	c := ui.Current()
	a.ctx = c
	a.applyThemeForAppearance()
	a.watchState()
	ui.Shortcut(ui.Cmd, ui.KeyR, a.startCheck)
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyU, a.startUpgradeAll)

	ui.Box().Style(styleRoot).Children(func() {
		a.air()
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0)).Children(func() {
			a.sidebar()
			ui.Column().Style(s.Of(s.Grow(1), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0))).Children(func() {
				ui.Dynamic(func() {
					switch a.page.Get() {
					case pageHistory:
						a.historyPage()
					case pageSettings:
						a.settingsPage()
					default:
						a.mainPage()
					}
				})
			})
		})
		title, body := continueConfirmCopy()
		ui.AlertDialog(a.forceAsk,
			title,
			body,
			ui.AlertButton{Label: "取消"},
			ui.AlertButton{Label: "仍然继续安装", Destructive: true, OnClick: a.confirmContinueUpgrade},
		)
	})
}

// watchState keeps the selection and the history cards in step with the
// filters and the chosen app.
func (a *app) watchState() {
	ui.Watch(a.tab.Get, func(_, _ int) { a.ensureSelection() })
	ui.Watch(a.query.Get, func(_, _ string) { a.ensureSelection() })
	ui.Watch(a.sortBy.Get, func(_, _ int) { a.ensureSelection() })
	ui.Watch(a.selected.Get, func(id, prev string) {
		a.loadSelectedHistory()
		// prev == "" is the watcher's initial registration call, not a user
		// selection: ignore it so the onboarding settings page stays open.
		if id != prev && id != "" && prev != "" {
			switch a.page.Peek() {
			case pageHistory, pageSettings:
				a.page.Set(pageMain)
			}
		}
	})
}

// air paints the Air layer: one soft diagonal gradient and three bounded
// glows. It never animates; the only continuous motion is the hero metric's
// local ambience.
func (a *app) air() {
	ui.Box().Style(styleAir).Children(func() {
		ui.Box().Style(s.Of(s.Position(s.Absolute), s.Left(-160), s.Bottom(-170), s.Width(500), s.Height(440), ui.GradientFill(airWarmGlow)))
		ui.Box().Style(s.Of(s.Position(s.Absolute), s.Right(-140), s.Top(-170), s.Width(520), s.Height(460), ui.GradientFill(airIceGlow)))
		ui.Box().Style(s.Of(s.Position(s.Absolute), s.Right(160), s.Bottom(-220), s.Width(460), s.Height(420), ui.GradientFill(airMintGlow)))
	})
}

// sidebar is the Control-layer navigation column: translucent over the Air
// layer, opaque when the desktop asks for Reduce Transparency.
func (a *app) sidebar() {
	// DragWindow lets a press on empty sidebar space (top inset included)
	// move the window; rows, buttons and fields keep their own presses.
	// Top inset 48 clears the native traffic lights (16 DIP margin + ~14 DIP
	// controls) now that the brand header is gone; the hero card starts below.
	ui.Column().DragWindow().Style(styleSidebar, a.pagePadding(48, 16, 12, 16), s.Background(a.material(cOverlay, cOverlay.Alpha(0.72)))).Children(func() {
		a.heroCard()
		a.searchField()
		a.filterTabs()
		a.listToolbar()
		a.appList()
		a.sidebarFooter()
	})
}

// emblem is Farrier's mark: a horseshoe drawn for this app on an iris brand
// tile.
func (a *app) emblem(size float32) {
	ui.Box().Style(s.Of(
		s.Width(size), s.Height(size), s.Radius(lucentRadius.Tile),
		s.Align(s.Center), s.Justify(s.Center),
		ui.GradientFill(emblemGradient),
		s.Shadow(s.BoxShadow{Y: 2, Blur: 6, Color: cShadow.Alpha(0.18)}),
	)).Children(func() {
		ui.Icon(icoMark).Style(s.Width(size*0.56), s.Height(size*0.56), s.TextColor(cBrandOnFill))
	})
}

// heroCard is the summary metric card at the top of the sidebar. Its surface
// carries a full-bleed two-layer wash (horizontal tint + radial halo) clipped
// to the card shape, so the brand light blends into the card instead of
// sitting on it as a separate patch. Only the halo's opacity breathes
// (paint-only, bounded, resting under Reduce Motion).
func (a *app) heroCard() {
	loop := ui.Loop(seconds(lucentMotionMs.AmbientMs), ui.EaseInOut)
	ui.Box().Style(s.Of(
		s.Width(s.Fill),
		s.Padding(14, 14, 12, 14),
		s.Radius(lucentRadius.Panel),
		s.Background(cSurface.Alpha(0.94)),
		s.BorderWidth(1), s.BorderColor(cHairline),
		s.Shadow(s.BoxShadow{Y: lucentElevation.ContentShadowY, Blur: lucentElevation.ContentShadowBlur, Color: cShadow.Alpha(0.08)}),
		s.Overflow(s.Clip),
	)).Children(func() {
		ui.Box().Style(s.Of(
			s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill),
			s.Radius(lucentRadius.Panel), ui.GradientFill(heroWash),
		))
		ui.Box().Style(
			s.Of(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill),
				s.Radius(lucentRadius.Panel), ui.GradientFill(heroHalo),
			),
			ui.LiveOpacity(ambientPulse(loop)),
		)
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			ui.Text("待更新").Style(s.Of(s.FontSize(lucentType.Caption), s.FontWeight(s.Medium), s.TextColor(cInkSecondary)))
			ui.Row().Style(s.Gap(6), s.Align(s.Baseline)).Children(func() {
				ui.Text(func() string { return fmt.Sprintf("%d", a.pendingCount()) }).
					Style(s.Of(s.FontSize(lucentType.Metric), s.FontWeight(lucentWeight.Metric), s.LineHeight(lucentLineHeight.Metric), s.TextColor(cInkPrimary), s.FontFeatures("tnum"))).
					ContentTransition(contentNumeric)
				ui.Text(func() string { return a.heroUnit() }).Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cInkSecondary)))
			})
			ui.Text(func() string { return a.heroSub() }).Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cInkTertiary), s.SingleLine(true), s.FontFeatures("tnum")))
		})
	})
}

func (a *app) heroUnit() string {
	if a.pendingCount() == 1 {
		return "个 App 有新版本"
	}
	return "个 App 有新版本"
}

func (a *app) heroSub() string {
	parts := []string{fmt.Sprintf("已装 %d 个 App", a.totalCount())}
	if ts := a.checkedAt.Get(); ts > 0 {
		parts = append(parts, "上次检查 "+formatWhen(ts))
	} else if a.totalCount() > 0 {
		parts = append(parts, "尚未检查")
	}
	return strings.Join(parts, " · ")
}

func (a *app) searchField() {
	ui.SearchField(a.query).
		Placeholder("搜索 App、Bundle ID 或来源").
		Label("搜索 App").
		Style(s.Of(
			s.Width(s.Fill), s.Height(36), s.Radius(10),
			s.Background(cSurfaceSoft), s.BorderWidth(1), s.BorderColor(cHairline),
		))
}

// filterTabs is a segmented control built on SegmentedBase so that its
// selection lens is a real element: one shared highlight that slides between
// the three segments (Selection lens), instead of three separate highlights.
func (a *app) filterTabs() {
	lensX := ui.AnimateTo(func() float32 {
		return float32(a.tab.Get()) * filterSegmentWidth
	}, transLens)

	seg := ui.SegmentedBase(a.tab)
	seg.Group.Style(s.Of(
		s.Direction(s.Horizontal), s.Width(s.Fill), s.Height(38), s.Padding(4, 0), s.Gap(0),
		s.Radius(lucentRadius.Tile), s.Background(cSurfaceSoft),
	)).Label("列表筛选")

	seg.Group.Children(func() {
		// The lens paints under the segments and spans the full sidebar content
		// width at the two extremes (no horizontal inset), so the three-button
		// control's outer edges line up with the search field, cards and the
		// list's selected/hover rows to the pixel.
		ui.Box().Style(s.Of(
			s.Position(s.Absolute), s.Top(4), s.Left(0), s.Width(filterSegmentWidth), s.Height(30),
			s.Radius(lucentRadius.Small), s.Background(cSelFill),
			s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: cShadow.Alpha(0.16)}),
		), ui.LivePose(ui.AnimatedPose{X: lensX}))
		for i := range filterLabels {
			idx := i
			seg.Segment().Label(filterLabels[idx]).Style(s.Of(
				s.Grow(1), s.Height(30), s.Align(s.Center), s.Justify(s.Center), s.Gap(4),
				s.Cursor(s.CursorPointer), s.TextColor(cInkSecondary),
				ui.Animate(transHover),
				s.Hover(s.TextColor(cInkPrimary)),
				s.Checked(s.TextColor(cSelOnFill)),
			)).Children(func() {
				ui.Text(filterLabels[idx]).Style(s.Of(s.FontSize(12), s.FontWeight(s.Medium), s.NoWrap(true)))
				ui.Text(func() string { return fmt.Sprintf("%d", a.tabCount(idx)) }).Style(s.Of(s.FontSize(lucentType.DenseMetadata), s.Opacity(0.72), s.NoWrap(true), s.FontFeatures("tnum")))
			})
		}
	})
}

// listToolbar is the count line above the list and the sort control. The
// control itself names the chosen rule and shows the current direction;
// picking the same rule again flips between ascending and descending.
func (a *app) listToolbar() {
	ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(2, 2))).Children(func() {
		ui.Text(func() string { return a.listCaption() }).Style(s.Of(s.FontSize(lucentType.DenseMetadata), s.TextColor(cInkTertiary), s.Grow(1), s.SingleLine(true), s.FontFeatures("tnum")))
		ui.ButtonBase().
			Label(func() string {
				return fmt.Sprintf("排序方式：%s，%s", sortLabels[a.sortBy.Get()], sortDirectionLabel(a.sortDesc.Get()))
			}).
			Tooltip("选择排序规则；再次选择当前规则可切换升序或降序").
			Style(btnChipStyle, s.Width(92), s.Justify(s.Center), s.Background(cSurfaceSoft), s.BorderColor(cHairline)).
			PopoverMenuButton(func(m *ui.Menu) {
				cur := a.sortBy.Peek()
				for i, label := range sortLabels {
					idx := i
					m.Item(label).Checked(cur == idx).OnClick(func() { a.chooseSort(idx) })
				}
			}).Children(func() {
			ui.Icon(func() *ui.SVG {
				if a.sortDesc.Get() {
					return icoSortDesc
				}
				return icoSortAsc
			}).Style(s.Width(13), s.Height(13))
			ui.Text(func() string { return sortLabels[a.sortBy.Get()] }).Style(s.NoWrap(true))
		})
	})
}

// appList is the virtualised list of apps. List.Select gives the rows
// keyboard navigation; the row content flips its colours through
// lr.Selected() so the chosen row reads as one dark lens over the list.
func (a *app) appList() {
	ui.Show(func() bool { return len(a.visibleRows()) > 0 },
		func() {
			ui.List(func() []row { return a.visibleRows() }, func(r row) string { return r.BundleID }, a.appRow).
				Select(a.selected).
				RowHeight(58).
				EstimatedRowHeight(58).
				Overscan(4).
				// No horizontal row padding: the selection lens spans the
				// list's full width, flush with the cards above it. The list
				// scrolls by wheel, keyboard and accessibility actions with
				// its scrollbar thumb hidden.
				RowStyle(s.Of(s.Radius(lucentRadius.Tile))).
				SelectionColor(cSelFill).
				SelectionTextColor(cSelOnFill).
				RowLabel(func(r row) string { return r.Name + " " + versionLine(r) }).
				Style(s.Of(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))).
				Label("App 列表").
				Scrollbars(false)
		},
		func() {
			ui.Column().Style(s.Of(s.Grow(1), s.Width(s.Fill), s.Padding(14), s.Gap(8), s.Align(s.Center), s.Justify(s.Center))).Children(func() {
				ui.Icon(icoInbox).Style(s.Width(22), s.Height(22), s.TextColor(cInkTertiary))
				ui.Text(func() string { return a.emptyListText() }).Style(styleCaption)
			})
		},
	)
}

// appRow is one row of the app list.
func (a *app) appRow(r row, lr ui.ListRow) {
	// A click on any row always lands on that app's detail, including a
	// row that is already selected while Settings or History is open.
	lr.Element().OnClick(func() {
		a.selected.Set(r.BundleID)
		if p := a.page.Peek(); p == pageSettings || p == pageHistory {
			a.page.Set(pageMain)
		}
	}).ContextMenu(func(m *ui.Menu) {
		if r.Status == statusUpdate {
			item := m.Item(updateButtonLabel(r)).Disabled(a.busy.Peek() || a.checking.Peek())
			item.OnClick(func() { a.startUpgrade(r.BundleID) })
			m.Item("跳过此版本").Disabled(a.busy.Peek()).OnClick(func() { a.skipRow(r) })
			m.Separator()
		} else if r.Status == statusSkipped {
			m.Item("取消跳过").Disabled(a.busy.Peek()).OnClick(func() { a.clearSkipRow(r) })
			m.Separator()
		}
		if r.CheckedAt > 0 {
			m.Item("上次检查 " + formatWhen(r.CheckedAt)).Disabled(true)
		}
		m.Item("复制 Bundle ID").OnClick(func() {
			if a.ctx != nil {
				a.ctx.WriteClipboard(r.BundleID)
				a.ctx.Toast("已复制 Bundle ID")
			}
		})
	})

	ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, 8), s.Gap(9), s.Align(s.Center),
	)).Children(func() {
		// Hover is a translucent layer above the selection lens, shown only
		// while the row is not selected so a selected row never gets a grey
		// wash from the pointer resting on it.
		ui.Show(func() bool { return !lr.Selected() }, func() {
			ui.Box().Style(s.Of(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill),
				s.Radius(lucentRadius.Tile),
				ui.Animate(transRow),
				s.Hover(s.Background(cHover.Alpha(0.45))),
			))
		})
		// The app's own icon when the bundle has one; otherwise a neutral
		// monogram tile (status is carried by the text trail in both cases).
		if ic := a.appIcon(r); ic != nil {
			ui.Image(ic).Fit(ui.FillBox).Style(s.Width(34), s.Height(34))
		} else {
			ui.Box().Style(s.Of(
				s.Width(34), s.Height(34), s.Radius(10),
				s.Align(s.Center), s.Justify(s.Center),
				s.Background(func() s.Color {
					if lr.Selected() {
						return cSelOnFill.Alpha(0.16)
					}
					return cSurfaceSoft
				}),
			)).Children(func() {
				ui.Text(firstLetter(r.Name)).Style(s.Of(
					s.FontSize(lucentType.CardTitle), s.FontWeight(s.Semibold),
					s.TextColor(func() s.Color {
						if lr.Selected() {
							return cSelOnFill
						}
						return cInkPrimary
					}),
				))
			})
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(r.Name).Style(s.Of(
					s.Grow(1), s.FontSize(lucentType.Body), s.FontWeight(s.Semibold),
					s.SingleLine(true),
					s.TextColor(func() s.Color {
						if lr.Selected() {
							return cSelOnFill
						}
						return cInkPrimary
					}),
				))
				ui.Box().Style(s.Of(s.Width(rowTrailWidth), s.Align(s.Center), s.Justify(s.End))).Children(func() {
					ui.Text(func() string { return a.rowTrailLabel(r) }).Style(s.Of(
						s.FontSize(lucentType.DenseMetadata), s.FontWeight(s.Medium), s.NoWrap(true),
						s.TextAlign(s.End), s.FontFeatures("tnum"),
						s.TextColor(func() s.Color {
							if lr.Selected() {
								return cSelOnFill
							}
							return a.rowTone(r).text()
						}),
					))
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
				ui.Text(versionLine(r)).Style(s.Of(
					s.FontSize(lucentType.Caption), s.SingleLine(true),
					s.TextColor(func() s.Color {
						if lr.Selected() {
							return cSelOnFill
						}
						if r.Status == statusUpdate || r.Status == statusSkipped {
							return cBrandText
						}
						return cInkSecondary
					}),
				))
				if meta := rowMeta(r); meta != "" {
					ui.Text("·").Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(func() s.Color {
						if lr.Selected() {
							return cSelOnFill
						}
						return cInkTertiary
					})))
					ui.Text(meta).Style(s.Of(s.FontSize(lucentType.Caption), s.SingleLine(true), s.TextColor(func() s.Color {
						if lr.Selected() {
							return cSelOnFill
						}
						return cInkTertiary
					})))
				}
			})
		})
	})
}

// rowTrailLabel is the glyph + short status trail at the right of a row.
func (a *app) rowTrailLabel(r row) string {
	trail, _ := a.rowTrail(r)
	if trail == "" {
		return ""
	}
	return a.badgeGlyph(r) + " " + trail
}

// rowMeta is the second line's secondary text. Keep it quiet: only the
// action-relevant "App Store" tag, the package size, and the reason an app
// has no source at all; technical channel names are not repeated in the list.
func rowMeta(r row) string {
	if r.ManagedBy != "" {
		return "由 " + r.ManagedBy + " 管理"
	}
	var parts []string
	if r.Status == statusUpdate && r.Kind == model.SourceAppStore {
		parts = append(parts, "App Store")
	} else if r.Status == statusUpdate && r.Kind == model.SourceWinget {
		parts = append(parts, "winget 仅检查")
	} else if r.Status == statusUpdate && !r.AutoInstall {
		parts = append(parts, "需手动安装")
	} else if r.Source == "" && r.Status != statusUpdate && r.Status != statusSkipped {
		parts = append(parts, "没有更新源")
	}
	if sz := sizeLabel(r.Size); sz != "" {
		parts = append(parts, sz)
	}
	return strings.Join(parts, " · ")
}

func (a *app) sidebarFooter() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(cHairline))
		ui.Row().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			a.navButton(pageHistory, "更新记录", icoHistory)
			a.navButton(pageSettings, "设置", icoGear)
		})
	})
}

func (a *app) navButton(p page, label string, ic *ui.SVG) {
	ui.ButtonBase().Label(label).OnClick(func() { a.toggleNav(p) }).Style(s.Of(
		btnNavStyle,
		s.Background(func() s.Color {
			if a.page.Get() == p {
				return cSurfaceSoft
			}
			return s.Transparent
		}),
		s.TextColor(func() s.Color {
			if a.page.Get() == p {
				return cInkPrimary
			}
			return cInkSecondary
		}),
		s.BorderColor(func() s.Color {
			if a.page.Get() == p {
				return cHairline
			}
			return s.Transparent
		}),
	)).Tooltip(label + "（再次点击返回更新）").Children(func() {
		ui.Icon(ic).Style(s.Width(14), s.Height(14))
		ui.Text(label).Style(s.NoWrap(true))
		if p == pageSettings {
			// The dot only appears when something on the settings page needs
			// attention: App Management denied, or the helper is missing.
			ui.Show(func() bool { return a.settingsNeedsAttention() }, func() {
				ui.Box().Style(s.Of(
					s.Width(6), s.Height(6), s.Radius(999),
					s.Background(func() s.Color {
						if a.appManagementBlocked() {
							return cNegative
						}
						return checkTone(a.helperStatus.Get()).text()
					}),
				))
			})
		}
	})
}

// mainPage is the updates page: header actions, notice banner, and the
// selected app's inspector.
func (a *app) mainPage() {
	ui.Column().DragWindow().Style(stylePageBody, a.pagePadding(14, 20, 14, 20)).Children(func() {
		a.mainHeader()
		a.banner()
		ui.Show(func() bool { return a.totalCount() > 0 }, a.detailPane, a.emptyDetail)
	})
}

func (a *app) mainHeader() {
	ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))).Children(func() {
		ui.Column().DragWindow().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text("更新中心").Style(stylePageTitle)
			ui.Text(func() string { return a.summary() }).Style(s.Of(styleCaption, s.SingleLine(true), s.FontFeatures("tnum")))
		})
		ui.Button("").Label(func() string {
			if a.checking.Get() {
				return "正在检查更新"
			}
			return "检查更新"
		}).Tooltip("检查更新（"+ui.ShortcutText(ui.Cmd, ui.KeyR)+"）").
			Style(btnSecondary, s.Width(118)).
			Disabled(func() bool { return a.checking.Get() || a.busy.Get() }).
			OnClick(a.startCheck).
			Children(func() {
				ui.Show(func() bool { return a.checking.Get() },
					func() { ui.Spinner().Style(s.Width(13), s.Height(13)) },
					func() { ui.Icon(icoRefresh).Style(s.Width(14), s.Height(14)) })
				ui.Text(func() string {
					if a.checking.Get() {
						return "检查中…"
					}
					return "检查更新"
				}).Style(s.NoWrap(true))
			})
		ui.Show(func() bool { return a.batchState.Get() != "" }, func() {
			ui.Row().Style(s.Of(s.Gap(8), s.Align(s.Center))).Children(func() {
				ui.Show(func() bool { return a.batchState.Get() == "paused" }, func() {
					ui.PrimaryButton("").Label("继续全部").
						Tooltip("继续批量更新，已下载的部分会断点续传").
						Style(btnPrimaryStyle).
						OnClick(a.resumeUpgradeAll).
						Children(func() {
							ui.Icon(icoPlay).Style(s.Width(13), s.Height(13))
							ui.Text("继续全部").Style(s.NoWrap(true))
						})
				}, func() {
					ui.Button("").Label(func() string {
						if a.batchState.Get() == "pausing" {
							return "暂停中…"
						}
						return "暂停全部"
					}).Tooltip("暂停批量更新；下载中的文件会保留已下载的部分").
						Style(btnSecondary).
						Disabled(func() bool { return a.batchState.Get() != "running" }).
						OnClick(a.pauseUpgradeAll).
						Children(func() {
							ui.Show(func() bool { return a.batchState.Get() == "running" }, func() {
								ui.Icon(icoPause).Style(s.Width(13), s.Height(13))
							})
							ui.Text(func() string {
								if a.batchState.Get() == "pausing" {
									return "暂停中…"
								}
								return "暂停全部"
							}).Style(s.NoWrap(true))
						})
				})
				ui.Button("").Label(func() string {
					if a.batchState.Get() == "canceling" {
						return "取消中…"
					}
					return "取消全部"
				}).Tooltip("取消批量更新；安装中的 App 会先完成，其余不再继续").
					Style(btnSecondary).
					Disabled(func() bool { return a.batchState.Get() == "canceling" }).
					OnClick(a.cancelUpgradeAll).
					Children(func() {
						ui.Icon(icoStop).Style(s.Width(13), s.Height(13))
						ui.Text(func() string {
							if a.batchState.Get() == "canceling" {
								return "取消中…"
							}
							return "取消全部"
						}).Style(s.NoWrap(true))
					})
			})
		}, func() {
			ui.PrimaryButton("").Label("全部更新").
				Tooltip("更新全部可由 Farrier 安装的 App，App Store 应用请在详情中更新（"+ui.ShortcutText(ui.Cmd|ui.Shift, ui.KeyU)+"）").
				Style(btnPrimaryStyle, s.Width(134)).
				Disabled(func() bool { return a.upgradableCount() == 0 || a.busy.Get() || a.checking.Get() }).
				OnClick(a.startUpgradeAll).
				Children(func() {
					ui.Icon(icoBolt).Style(s.Width(14), s.Height(14))
					ui.Text(func() string { return fmt.Sprintf("全部更新 (%d)", a.upgradableCount()) }).Style(s.Of(s.NoWrap(true), s.FontFeatures("tnum")))
				})
		})
	})
}

// banner is the quiet error notice. It stays until dismissed or replaced by
// the next action.
func (a *app) banner() {
	ui.Show(func() bool { return a.notice.Get() != "" }, func() {
		ui.Row().Style(s.Of(
			s.Width(s.Fill), s.Gap(9), s.Padding(9, 12), s.Align(s.Center), s.Radius(lucentRadius.Tile),
			s.Background(cNegative.Alpha(0.10)), s.BorderWidth(1), s.BorderColor(cNegative.Alpha(0.28)),
		)).Children(func() {
			ui.Icon(icoAlert).Style(s.Width(15), s.Height(15), s.TextColor(cNegative))
			ui.Text(func() string { return a.notice.Get() }).Style(s.Of(s.FontSize(lucentType.Body), s.TextColor(cNegative), s.Grow(1)))
			ui.Button("关闭").Style(btnChipStyle, s.TextColor(cNegative)).OnClick(func() { a.notice.Set("") })
		})
	})
}

// detailPane is the inspector's scrolling region. The Dynamic rebuilds the
// cards when the selection or the underlying rows change; the progress card
// inside updates through bindings without a rebuild.
func (a *app) detailPane() {
	ui.ScrollView().Style(s.Of(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))).Children(func() {
		ui.Column().Style(s.Of(s.Width(s.Fill), s.Padding(0), s.Gap(14))).Children(func() {
			ui.Dynamic(func() {
				r, ok := a.selectedRow()
				if !ok {
					a.emptyDetail()
					return
				}
				a.detailBody(r)
			})
		})
	})
}

func (a *app) emptyDetail() {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(32), s.Gap(10),
		s.Radius(lucentRadius.Hero), s.Background(cSurface.Alpha(0.94)), s.BorderWidth(1), s.BorderColor(cHairline),
	)).Children(func() {
		ui.Box().Style(s.Of(s.Width(56), s.Height(56), s.Radius(18), s.Background(cSurfaceSoft), s.Align(s.Center), s.Justify(s.Center))).Children(func() {
			ui.Icon(icoInbox).Style(s.Width(26), s.Height(26), s.TextColor(cInkTertiary))
		})
		ui.Text(func() string { return a.emptyDetailTitle() }).Style(styleSection)
		ui.Text(func() string { return a.emptyDetailHint() }).Style(styleCaption)
		ui.Button("检查更新").Style(btnSecondary).Disabled(func() bool { return a.checking.Get() || a.busy.Get() }).OnClick(a.startCheck)
	})
}

func (a *app) emptyDetailTitle() string {
	switch {
	case a.totalCount() == 0:
		return "还没有扫描到 App"
	case strings.TrimSpace(a.query.Get()) != "" && len(a.visibleRows()) == 0:
		return "没有匹配的 App"
	case a.tab.Get() == filterTabUpdates:
		return "没有可更新的 App"
	case a.tab.Get() == filterTabSkipped:
		return "没有跳过的更新"
	default:
		return "从左侧选择一个 App"
	}
}

func (a *app) emptyDetailHint() string {
	switch {
	case a.totalCount() == 0:
		return "点一下「检查更新」，Farrier 会扫描本机 App 并检查更新源。"
	case strings.TrimSpace(a.query.Get()) != "" && len(a.visibleRows()) == 0:
		return "换个关键词试试，或者清空搜索框查看全部。"
	case a.tab.Get() == filterTabUpdates:
		return "可以切到「全部」查看已装 App，或者稍后再检查一次。"
	case a.tab.Get() == filterTabSkipped:
		return "在可更新列表里点「跳过此版本」的 App 会出现在这里。"
	default:
		return "查看它的版本、更新说明和历史记录。"
	}
}

// firstLetter is the monogram on an app tile.
func firstLetter(name string) string {
	r := []rune(strings.TrimSpace(name))
	if len(r) == 0 {
		return "?"
	}
	return strings.ToUpper(string(r[0]))
}

// statusBadge is the inspector's state badge: solid semantic fill with a
// glyph and a label, so status never depends on hue alone.
func (a *app) statusBadge(r row) {
	ui.Row().Style(
		badgeBase,
		s.Background(func() s.Color { return a.rowTone(r).fill() }),
		s.BorderColor(func() s.Color { return a.rowTone(r).border() }),
		s.TextColor(func() s.Color { return a.rowTone(r).onFill() }),
	).Children(func() {
		ui.Text(func() string { return a.badgeGlyph(r) }).Style(s.Of(s.FontSize(11), s.FontWeight(s.Bold), s.NoWrap(true)))
		ui.Text(func() string { return a.badgeText(r) }).Style(s.Of(s.FontSize(lucentType.Caption), s.FontWeight(s.Medium), s.NoWrap(true)))
	})
}

func staticBadge(glyph, label string, t tone) ui.Element {
	return ui.Row().Style(badgeBase, s.Background(t.fill()), s.BorderColor(t.border()), s.TextColor(t.onFill())).Children(func() {
		if glyph != "" {
			ui.Text(glyph).Style(s.Of(s.FontSize(11), s.FontWeight(s.Bold), s.NoWrap(true)))
		}
		ui.Text(label).Style(s.Of(s.FontSize(lucentType.Caption), s.FontWeight(s.Medium), s.NoWrap(true)))
	})
}
