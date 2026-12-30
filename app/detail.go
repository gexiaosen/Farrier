// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/gexiaosen/farrier/internal/changelog"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/store"
)

func formatWhen(ts int64) string { return time.Unix(ts, 0).Format("01-02 15:04") }

// detailBody builds the inspector cards for the selected row. It runs inside
// a Dynamic, so r is a snapshot of that build. Anything that can change
// while the selection stays the same — a running upgrade — reads the
// activity signal through bindings.
func (a *app) detailBody(r row) {
	a.detailHero(r)
	a.progressArea(r)
	a.notesCard(r)
	a.historyCard(r)
}

func (a *app) detailHero(r row) {
	ui.Column().Style(styleCard, s.Radius(lucentRadius.Hero), s.Padding(20, 20, 18, 20), s.Gap(14)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(14), s.Align(s.Center)).Children(func() {
			a.heroTile(r, 64)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				// Hero continuity: the title keeps one Match identity across
				// selection changes and morphs its characters into the next
				// app's name instead of reappearing from nothing.
				ui.Text(r.Name).
					Style(s.Of(
						s.FontSize(lucentType.ScreenTitle), s.FontWeight(lucentWeight.ScreenTitle),
						s.TextColor(cInkPrimary), s.SingleLine(true),
						ui.Animate(detailTitleTransition),
					)).
					ContentTransition(contentHero)
				ui.Text(r.BundleID).Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cInkTertiary), s.SingleLine(true)))
			})
			a.statusBadge(r)
		})

		// Both version columns share one width and centre their contents;
		// normal versions keep the compact 120pt columns, while rare long
		// versions widen both columns (and shrink the value font only when
		// even the widest column cannot hold them) so the text never runs
		// into the arrow. Equal widths keep the arrow at the visual midpoint
		// of the two version blocks and switching apps never shifts it.
		colW, valueSize := versionLayout(r.Installed, latestOrDash(r.Latest))
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Of(s.Width(colW), s.Height(versionBlockHeight))).Children(func() {
				a.versionMetric("已安装", r.Installed, valueSize)
			})
			ui.Box().Style(s.Of(
				s.Width(versionArrowWidth), s.Height(versionBlockHeight),
				s.Align(s.Center), s.Justify(s.Center),
			)).Label("版本更新方向").Children(func() {
				ui.Icon(icoArrow).Style(s.Width(18), s.Height(18), s.TextColor(cInkTertiary))
			})
			ui.Box().Style(s.Of(s.Width(colW), s.Height(versionBlockHeight))).Children(func() {
				a.versionMetric("最新版本", latestOrDash(r.Latest), valueSize)
			})
			ui.Spacer()
		})

		// Source labels are implementation detail: keep the meta row to the
		// package size and last check in normal states, and only name the
		// source when it is an explicit override or explains a failed check.
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			switch {
			case r.ManagedBy != "":
				a.metaChip(icoSource, "由 "+r.ManagedBy+" 管理")
			case r.Overridden && r.Source != "":
				a.metaChip(icoSource, "手动指定 · "+r.Source)
			case r.Err != "" && r.Source != "":
				a.metaChip(icoSource, sourceText(r.Source))
			}
			if sz := sizeLabel(r.Size); sz != "" {
				a.metaChip(icoArchive, "更新包 "+sz)
			}
			if r.CheckedAt > 0 {
				a.metaChip(icoClock, "上次检查 "+formatWhen(r.CheckedAt))
			} else {
				a.metaChip(icoClock, "尚未检查")
			}
		})

		if r.Err != "" {
			ui.Row().Style(s.Of(
				s.Width(s.Fill), s.Gap(10), s.Padding(10, 12), s.Align(s.Start), s.Radius(lucentRadius.Tile),
				s.Background(cNegative.Alpha(0.10)), s.BorderWidth(1), s.BorderColor(cNegative.Alpha(0.28)),
			)).Children(func() {
				ui.Icon(icoAlert).Style(s.Width(15), s.Height(15), s.TextColor(cNegative))
				ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
					ui.Text("检查失败").Style(s.Of(s.FontSize(lucentType.CardTitle), s.FontWeight(s.Semibold), s.TextColor(cNegative)))
					ui.Text(friendlyError(r.Err)).Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cNegative)))
				})
			})
		}

		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			if r.ManagedBy != "" {
				ui.Text("由 " + r.ManagedBy + " 管理，请在 " + r.ManagedBy + " 中更新。").Style(styleCaption)
			} else {
				switch r.Status {
				case statusUpdate:
					label := updateButtonLabel(r)
					ui.PrimaryButton("").Label(label).Style(btnPrimaryStyle).
						Disabled(func() bool {
							// While a queue runs (batch or single-app), an app
							// outside it may still join; only its own task or
							// Farrier's own update running keeps the button off.
							st := a.actStage(r.BundleID)
							return a.checking.Get() || a.inBatch(r.BundleID) || stageInProgress(st) ||
								(a.busy.Get() && !a.queueActive())
						}).
						OnClick(func() { a.startUpgrade(r.BundleID) }).
						Children(func() {
							switch {
							case r.Kind == model.SourceAppStore:
								ui.Icon(icoArrow).Style(s.Width(14), s.Height(14))
							case r.Kind == model.SourceWinget:
								ui.Icon(icoCopy).Style(s.Width(14), s.Height(14))
							default:
								ui.Icon(icoTray).Style(s.Width(14), s.Height(14))
							}
							ui.Text(label).Style(s.NoWrap(true))
						})
					if r.Kind == model.SourceWinget {
						ui.Text("winget 只用于检查更新，不会自动安装；点击按钮复制升级命令。").Style(styleCaption)
					} else if !r.AutoInstall {
						ui.Text("此 Windows 安装程序不支持自动更新，请前往下载页手动安装。").Style(styleCaption)
					}
					ui.Button("跳过此版本").Style(btnSecondary).
						Disabled(func() bool {
							return a.checking.Get() || stageInProgress(a.actStage(r.BundleID))
						}).
						OnClick(func() { a.skipRow(r) })
				case statusSkipped:
					ui.Button("取消跳过").Style(btnSecondary).
						Disabled(func() bool { return a.checking.Get() }).
						OnClick(func() { a.clearSkipRow(r) })
					ui.Text("这个版本已被跳过，检查更新时不再提示。").Style(styleCaption)
				case statusUpToDate:
					ui.Text("已经是最新版本。").Style(styleCaption)
				case statusUnchecked:
					if r.Source == "" {
						ui.Text("没有可用的更新源。").Style(styleCaption)
					} else {
						ui.Text("还没有检查过这个 App 的更新源。").Style(styleCaption)
					}
				}
			}
		})
	})
}

// heroTile shows the app's own icon in the inspector hero, exactly as the
// bundle provides it (no extra plate, frame or drop shadow), falling back to
// the ink monogram tile only when the bundle has no readable icon.
func (a *app) heroTile(r row, size float32) {
	if ic := a.appIcon(r); ic != nil {
		ui.Image(ic).Fit(ui.FillBox).Style(s.Width(size), s.Height(size))
		return
	}
	ui.Box().Style(s.Of(
		s.Width(size), s.Height(size), s.Radius(lucentRadius.Panel),
		s.Align(s.Center), s.Justify(s.Center),
		ui.GradientFill(tileUpdateGradient),
		s.Shadow(s.BoxShadow{Y: 3, Blur: 8, Color: cShadow.Alpha(0.18)}),
	)).Children(func() {
		ui.Text(firstLetter(r.Name)).Style(s.Of(
			s.FontSize(size*0.4), s.FontWeight(s.Bold), s.TextColor(cBrandOnFill),
		))
	})
}

// versionColumnWidth and versionBlockHeight reserve the same box for both
// version metrics and the arrow between them, so switching apps never shifts
// the layout and the arrow stays vertically centred. Long version strings
// may widen the columns up to versionColumnMaxWidth.
const (
	versionColumnWidth    float32 = 120
	versionColumnMaxWidth float32 = 220
	versionArrowWidth     float32 = 24
	versionBlockHeight    float32 = 40
)

// versionFontSteps are the font sizes tried, largest first, when even the
// widest version column cannot hold a version string at full size.
var versionFontSteps = [...]float32{lucentType.Section, lucentType.CardTitle, lucentType.Body, lucentType.Caption, lucentType.DenseMetadata}

// versionLayout picks the shared column width and value font size that fit
// both version strings. Ordinary versions return the compact default; long
// ones widen the columns together, and only an extreme version shrinks the
// font and finally ellipsizes inside versionColumnMaxWidth.
func versionLayout(installed, latest string) (width, size float32) {
	for _, size := range versionFontSteps {
		need := max(estimateVersionWidth(installed, size), estimateVersionWidth(latest, size)) + 6
		if need <= versionColumnWidth {
			return versionColumnWidth, size
		}
		if need <= versionColumnMaxWidth {
			return float32(math.Ceil(float64(need))), size
		}
	}
	return versionColumnMaxWidth, versionFontSteps[len(versionFontSteps)-1]
}

// estimateVersionWidth approximates the rendered width of a version string
// in a tabular-numeral font, weighting digits, letters and punctuation.
func estimateVersionWidth(v string, size float32) float32 {
	var em float32
	for _, r := range v {
		switch {
		case r >= '0' && r <= '9':
			em += 0.60
		case r >= 'A' && r <= 'Z':
			em += 0.66
		case r >= 'a' && r <= 'z':
			em += 0.52
		case r == '.' || r == ',' || r == ':' || r == '-' || r == '_' || r == '+':
			em += 0.32
		default:
			em += 0.62
		}
	}
	return em * size
}

// Fixed columns for the download progress meta (percent and sizes), so the
// numbers update in place without moving the stage title.
const (
	progressMetaWidth    float32 = 160
	progressPercentWidth float32 = 30
	progressSizeWidth    float32 = 118
)

func (a *app) versionMetric(label, value string, valueSize float32) {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Height(versionBlockHeight),
		s.Align(s.Center), s.Justify(s.Center), s.Gap(1),
	)).Children(func() {
		ui.Text(label).Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cInkSecondary), s.TextAlign(s.Center)))
		ui.Text(value).
			Style(s.Of(
				s.FontSize(valueSize), s.FontWeight(lucentWeight.Section),
				s.TextColor(cInkPrimary), s.TextAlign(s.Center), s.SingleLine(true), s.FontFeatures("tnum"),
			)).
			ContentTransition(contentNumeric)
	})
}

func latestOrDash(v string) string {
	if v == "" {
		return "—"
	}
	return v
}

func (a *app) metaChip(ic *ui.SVG, text string) {
	ui.Row().Style(chipBase).Children(func() {
		ui.Icon(ic).Style(s.Width(12), s.Height(12), s.TextColor(cInkSecondary))
		ui.Text(text).Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cInkSecondary), s.NoWrap(true), s.FontFeatures("tnum")))
	})
}

// progressSteps are the four stages of one upgrade, in order.
var progressSteps = [...]struct {
	label string
	rank  int
}{
	{"下载", 1},
	{"校验", 2},
	{"安装", 3},
	{"完成", 4},
}

func stepRank(stage string) int {
	switch stage {
	case "queued", "checking":
		return 0
	case "downloading", "pausing", "paused":
		return 1
	case "verifying", "ready":
		return 2
	case "installing":
		return 3
	case "done":
		return 4
	default:
		return 0
	}
}

// stepState reads one app's activity through the tracked signal; use it in
// bindings only.
func (a *app) stepState(id string, rank int) (active, done bool) {
	act := a.lookupActValue(id)
	if act.Stage == "failed" {
		return false, false
	}
	r := stepRank(act.Stage)
	return r == rank, r > rank
}

// progressArea shows the running or just-failed upgrade of the selected app.
// It rebuilds nothing while progress arrives: the stage text, stepper marks,
// bar and percent are all bindings.
func (a *app) progressArea(r row) {
	id := r.BundleID
	ui.Show(func() bool {
		_, ok := a.lookupAct(id)
		return ok
	}, func() {
		ui.Column().Style(
			styleCardQuiet,
			s.BorderColor(func() s.Color {
				if a.actStage(id) == "failed" {
					return cNegative.Alpha(0.40)
				}
				return cHairline
			}),
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(func() string { return a.actStageText(id) }).
					Style(s.Of(s.FontSize(lucentType.CardTitle), s.FontWeight(s.Semibold), s.TextColor(cInkPrimary), s.Grow(1))).
					ContentTransition(contentHero)
				// Percent and sizes each keep a fixed, right-aligned box with
				// tabular digits; the download meta updates several times a
				// second and must never nudge the title or its neighbours.
				ui.Row().Style(s.Of(
					s.Width(progressMetaWidth), s.Align(s.Center), s.Justify(s.End), s.Gap(3),
				)).Children(func() {
					ui.Show(func() bool { return a.actPercentOnly(id) != "" }, func() {
						ui.Text(func() string { return a.actPercentOnly(id) }).
							Style(s.Of(
								s.FontSize(lucentType.Caption), s.TextColor(cInkSecondary), s.NoWrap(true),
								s.Width(progressPercentWidth), s.TextAlign(s.End), s.FontFeatures("tnum"),
							)).
							ContentTransition(contentNumeric)
						ui.Text("·").Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cInkTertiary)))
						ui.Box().Style(s.Of(s.Width(progressSizeWidth), s.Align(s.Center), s.Justify(s.End))).Children(func() {
							ui.Text(func() string { return a.actSizeText(id) }).
								Style(s.Of(
									s.FontSize(lucentType.Caption), s.TextColor(cInkSecondary), s.NoWrap(true),
									s.TextAlign(s.End), s.FontFeatures("tnum"),
								)).
								ContentTransition(contentNumeric)
						})
					})
				})
			})

			ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
				for _, st := range progressSteps {
					a.stepChip(id, st.label, st.rank)
				}
			})

			ui.Show(func() bool {
				st := a.actStage(id)
				return st != "failed" && st != "done" && st != "canceled"
			}, func() {
				ui.ProgressBar(func() float64 { return a.actFraction(id) }).
					Style(s.Of(s.Width(s.Fill), s.Height(8), s.Radius(4), s.Background(cHairline))).
					Label("更新进度")
			})

			// Single-app upgrade controls: pause only while downloading,
			// resume once paused, cancel before the helper takes over.
			// Installing is not interruptible. Batch runs use the queue
			// controls in the page header instead.
			ui.Show(func() bool {
				return a.batchState.Get() == "" &&
					(a.actStage(id) == "downloading" || a.actStage(id) == "paused" ||
						a.actStage(id) == "queued" || a.actStage(id) == "verifying")
			}, func() {
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(8), s.Align(s.Center))).Children(func() {
					ui.Show(func() bool { return a.actStage(id) == "downloading" }, func() {
						ui.Button("暂停").Tooltip("暂停下载，已下载的部分会保留").Style(btnSecondary, s.Height(32)).
							OnClick(func() { a.pauseUpgrade(id) })
					})
					ui.Show(func() bool { return a.actStage(id) == "paused" }, func() {
						ui.Button("继续下载").Tooltip("从上次停下的位置继续下载").Style(btnSecondary, s.Height(32)).
							OnClick(func() { a.resumeUpgrade(id) })
					})
					ui.Button("取消更新").Tooltip("取消这次更新并清理临时文件").Style(btnSecondary, s.Height(32)).
						OnClick(func() { a.cancelUpgrade(id) })
					ui.Spacer()
				})
			})
			ui.Show(func() bool {
				return a.batchState.Get() == "" &&
					(a.actStage(id) == "pausing" || a.actStage(id) == "canceling" || a.actStage(id) == "installing")
			}, func() {
				ui.Text(func() string {
					switch a.actStage(id) {
					case "pausing":
						return "正在暂停，马上会保留已下载的部分…"
					case "canceling":
						return "正在取消并清理临时文件…"
					default:
						return "正在安装，这一步不能暂停或取消。"
					}
				}).Style(styleCaption)
			})
			ui.Show(func() bool {
				return a.batchState.Get() == "paused" && a.actStage(id) == "paused"
			}, func() {
				ui.Text("已暂停。点右上角「继续全部」恢复下载，或「取消全部」清理。").Style(styleCaption)
			})

			ui.Show(func() bool { return a.actStage(id) == "failed" }, func() {
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(10), s.Align(s.Center))).Children(func() {
					ui.Text(func() string {
						msg := friendlyError(a.actErr(id))
						if msg == "" {
							msg = "升级没有完成，请稍后重试。"
						}
						return msg
					}).Style(s.Of(s.FontSize(lucentType.Body), s.TextColor(cNegative), s.Grow(1), s.MinWidth(0)))
					ui.Button("").Label("反馈问题").Tooltip("在 GitHub 上预填问题，由你确认后提交").
						Style(btnSecondary, s.Height(30), s.NoShrink(true)).OnClick(func() { a.reportUpgradeFailure(id) }).Children(func() {
						ui.Icon(icoExternal).Style(s.Width(13), s.Height(13))
						ui.Text("反馈问题").Style(s.NoWrap(true))
					})
				})
			})

			ui.Show(func() bool { return a.actStage(id) == "failed" && a.actCanContinue(id) }, func() {
				ui.Column().Style(s.Of(
					s.Width(s.Fill), s.Gap(8), s.Padding(10, 12), s.Radius(lucentRadius.Small),
					s.Background(cSurfaceSoft), s.BorderWidth(1), s.BorderColor(cHairline),
				)).Children(func() {
					ui.Text("确认信任来源后可继续安装，其余校验仍会执行。").Style(styleCaption)
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Button("继续安装…").Tooltip("跳过身份连续性检查，继续安装这个更新").Style(btnSecondary).OnClick(func() { a.askContinueUpgrade(id) })
						ui.Spacer()
					})
				})
			})
		})
	})
}

func (a *app) stepChip(id, label string, rank int) {
	ui.Row().Style(s.Of(s.Grow(1), s.Gap(6), s.Align(s.Center))).Children(func() {
		ui.Box().Style(s.Of(
			s.Width(18), s.Height(18), s.Radius(999), s.Align(s.Center), s.Justify(s.Center),
			s.Background(func() s.Color {
				active, done := a.stepState(id, rank)
				if active || done {
					return cBrandFill
				}
				return cHairline
			}),
		)).Children(func() {
			ui.Text(func() string {
				active, done := a.stepState(id, rank)
				switch {
				case done:
					return "✓"
				case active:
					return "•"
				default:
					return ""
				}
			}).Style(s.Of(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(cBrandOnFill)))
		})
		ui.Text(label).Style(s.Of(
			s.FontSize(lucentType.Caption), s.NoWrap(true),
			s.TextColor(func() s.Color {
				active, done := a.stepState(id, rank)
				if active || done {
					return cInkPrimary
				}
				return cInkTertiary
			}),
			s.FontWeight(func() s.Weight {
				active, _ := a.stepState(id, rank)
				if active {
					return s.Semibold
				}
				return s.Regular
			}),
		))
	})
}

// renderHTMLNotes renders an HTML block embedded in Markdown notes by
// converting it to Markdown first, so mixed Markdown + HTML release notes
// look the same as pure Markdown ones.
func renderHTMLNotes(raw string) {
	md := changelog.HTMLToMarkdown(raw)
	if strings.TrimSpace(md) == "" {
		return
	}
	opts := markdownOptions{PreserveLineBreaks: true}
	markdown.View(md, &opts)
}

func (a *app) notesCard(r row) {
	kind, body := changelog.Prepare(r.Notes)
	ui.Column().Style(styleCardQuiet).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Icon(icoDoc).Style(s.Width(15), s.Height(15), s.TextColor(cInkSecondary))
			ui.Text("更新说明").Style(styleSection)
		})
		switch kind {
		case changelog.KindMarkdown, changelog.KindHTML:
			// Markdown and HTML both arrive here as Markdown: HTML fragments
			// and whole HTML documents are converted first, so raw tags and
			// <style> sheets never show up as text.
			markdown.View(body, &a.md)
		case changelog.KindText:
			ui.Text(body).Style(s.Of(s.FontSize(lucentType.Body), s.TextColor(cInkPrimary)))
		case changelog.KindURL:
			a.notesURL(body)
		default:
			ui.Text(noNotesText(r)).Style(styleCaption)
		}
	})
}

// notesURL is the release-notes shape used by Sparkle feeds that link to a
// web page instead of embedding notes: show the page link with an action
// that opens it in the default browser.
func (a *app) notesURL(url string) {
	ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Gap(10), s.Align(s.Center), s.Padding(10, 12),
		s.Radius(lucentRadius.Small), s.Background(cSurfaceSoft), s.BorderWidth(1), s.BorderColor(cHairline),
	)).Children(func() {
		ui.Icon(icoExternal).Style(s.Width(15), s.Height(15), s.TextColor(cInkSecondary))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text("这个版本的更新说明发布在网页上").Style(styleCaption)
			ui.Text(url).Style(s.Of(styleMeta, s.SingleLine(true)))
		})
		ui.Button("查看更新说明").Style(btnSecondary, s.Height(30)).OnClick(func() {
			if a.ctx != nil {
				a.ctx.OpenURL(url)
			}
		})
	})
}

// historyCard is the selected app's own update history, newest first. The
// entries come from the store's history table; a fresh install simply shows
// an empty state.
func (a *app) historyCard(r row) {
	ui.Column().Style(styleCardQuiet).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Icon(icoHistory).Style(s.Width(15), s.Height(15), s.TextColor(cInkSecondary))
			ui.Text("更新记录").Style(styleSection)
			ui.Spacer()
			ui.Text(func() string {
				if n := len(a.hist.Get()); n > 0 {
					return fmt.Sprintf("最近 %d 条", n)
				}
				return ""
			}).Style(s.Of(styleMeta, s.FontFeatures("tnum")))
		})
		ui.Show(func() bool { return len(a.hist.Get()) == 0 }, func() {
			ui.Text("还没有这个 App 的更新记录。").Style(styleCaption)
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				ui.For(func() []store.HistoryEntry { return a.hist.Get() },
					func(h store.HistoryEntry) int64 { return h.ID },
					func(h store.HistoryEntry) { a.historyBlock(h) })
			})
		})
	})
}

func historyTone(st string) (tone, string) {
	switch st {
	case model.JobOK:
		return tonePositive, "✓"
	case model.JobRolledBack:
		return toneWarning, "–"
	default:
		return toneNegative, "×"
	}
}

func (a *app) historyBlock(h store.HistoryEntry) {
	t, glyph := historyTone(h.Status)
	ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
		ui.Box().Style(s.Of(
			s.Width(20), s.Height(20), s.Radius(999), s.Align(s.Center), s.Justify(s.Center),
			s.Background(t.fill()),
		)).Children(func() {
			ui.Text(glyph).Style(s.Of(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(t.onFill())))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(h.From + " → " + h.To).Style(s.Of(s.FontSize(lucentType.Caption), s.FontWeight(s.Medium), s.TextColor(cInkPrimary), s.FontFeatures("tnum")))
			if h.Error != "" {
				ui.Text(friendlyError(h.Error)).Style(s.Of(s.FontSize(lucentType.Caption), s.TextColor(cNegative)))
			}
		})
		ui.Column().Style(s.Gap(4), s.Align(s.End)).Children(func() {
			ui.Text(historyStatus(h.Status)).Style(s.Of(s.FontSize(lucentType.DenseMetadata), s.TextColor(t.text())))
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
