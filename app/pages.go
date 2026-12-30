// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/store"
)

// bigEmptyCard is the calm empty state of a whole page.
func (a *app) bigEmptyCard(title, hint string) {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(32), s.Gap(10),
		s.Radius(lucentRadius.Hero), s.Background(cSurface.Alpha(0.90)), s.BorderWidth(1), s.BorderColor(cHairline),
		s.Shadow(s.BoxShadow{Y: lucentElevation.ContentShadowY, Blur: lucentElevation.ContentShadowBlur, Color: cShadow.Alpha(0.06)}),
	)).Children(func() {
		ui.Box().Style(s.Of(s.Width(56), s.Height(56), s.Radius(lucentRadius.Panel), s.Background(cSurfaceSoft), s.Align(s.Center), s.Justify(s.Center))).Children(func() {
			ui.Icon(icoHistory).Style(s.Width(26), s.Height(26), s.TextColor(cInkTertiary))
		})
		ui.Text(title).Style(styleSection)
		ui.Text(hint).Style(styleCaption)
	})
}

// pageSubHeader is the shared title + back button header of the secondary
// pages. Its title block doubles as a drag handle for the hidden title bar.
func (a *app) pageSubHeader(title string, subtitle func() string, back string) {
	ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))).Children(func() {
		ui.Column().DragWindow().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(stylePageTitle)
			if subtitle != nil {
				ui.Text(subtitle).Style(s.Of(styleCaption, s.SingleLine(true)))
			}
		})
		ui.Button(back).Style(btnSecondary).OnClick(func() { a.openPage(pageMain) })
	})
}

// historyPage lists recent upgrade attempts across every app.
func (a *app) historyPage() {
	ui.Column().DragWindow().Style(stylePageBody, a.pagePadding(14, 20, 14, 20)).Children(func() {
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
		s.Width(s.Fill), s.MinHeight(56), s.Padding(12), s.Gap(12), s.Align(s.Center), s.Radius(lucentRadius.Tile),
	)).Children(func() {
		ui.Box().Style(s.Of(
			s.Width(26), s.Height(26), s.Radius(999), s.Align(s.Center), s.Justify(s.Center),
			s.Background(t.fill()),
		)).Children(func() {
			ui.Text(glyph).Style(s.Of(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(t.onFill())))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(func() string { return a.appName(h.BundleID) }).Style(s.Of(
					s.FontSize(lucentType.Body), s.FontWeight(s.Semibold), s.TextColor(cInkPrimary), s.SingleLine(true),
				))
				ui.Text(h.From + " → " + h.To).Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cInkSecondary), s.NoWrap(true), s.FontFeatures("tnum")))
			})
			ui.Text(h.BundleID).Style(s.Of(styleMeta, s.SingleLine(true)))
			if h.Error != "" {
				ui.Text(h.Error).Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cNegative)))
			}
		})
		ui.Column().Style(s.Gap(4), s.Align(s.End)).Children(func() {
			ui.Text(historyStatus(h.Status)).Style(s.Of(s.FontSize(lucentType.Caption), s.FontWeight(s.Medium), s.TextColor(t.text()), s.NoWrap(true)))
			ui.Text(formatWhen(h.At)).Style(s.Of(styleMeta, s.FontFeatures("tnum")))
			if h.Error != "" && h.Status != model.JobOK {
				ui.Button("").Label("反馈记录").Tooltip("在 GitHub 上预填这条失败记录，由你确认后提交").
					Style(btnSecondary, s.Height(28), s.Padding(0, 10), s.FontSize(lucentType.Caption)).
					OnClick(func() { a.reportHistoryFailure(h) }).Children(func() {
					ui.Text("反馈记录").Style(s.NoWrap(true))
				})
			}
		})
	})
}
