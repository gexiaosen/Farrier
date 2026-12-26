// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/gexiaosen/farrier/internal/engine"
	"github.com/gexiaosen/farrier/internal/settings"
)

// TestGallery renders the Lucent UI state gallery headlessly through
// ui.Tester (CPU raster of the real view, no window, no desktop control).
//
//	FARRIER_GALLERY_DIR=../docs/ui/gallery go test -run TestGallery .
//
// The images are review artifacts, not pixel-exact cross-machine goldens:
// font rasterization differs between macOS and CI Linux.
func TestGallery(t *testing.T) {
	dir := os.Getenv("FARRIER_GALLERY_DIR")
	if dir == "" {
		t.Skip("set FARRIER_GALLERY_DIR to render the state gallery")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	snap := func(tt *ui.Tester, name string) {
		t.Helper()
		tt.Frame()
		img := tt.Image()
		w, h := img.Bounds().Dx(), img.Bounds().Dy()
		if w == 0 || h == 0 {
			t.Fatalf("%s: empty image", name)
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
			t.Fatalf("%s: encode: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".jpg"), buf.Bytes(), 0o644); err != nil {
			t.Fatalf("%s: write: %v", name, err)
		}
	}

	// 1. Updates list, light, default 1060x700 window.
	{
		a := newApp(fixture())
		tt := ui.NewTester(a.view, 1060, 700)
		snap(tt, "01-updates-light")
	}
	// 2. Updates list, dark.
	{
		a := newApp(fixture())
		tt := ui.NewTesterWith(a.view, 1060, 700, ui.TesterOptions{Dark: true})
		snap(tt, "02-updates-dark")
	}
	// 3. Selected app with a download in progress (numeric morph state).
	{
		a := newApp(fixture())
		a.busy.Set(true)
		a.setAct("io.github.tancheng33.tingo", activity{Stage: "downloading", Done: 7_300_000, Total: 14_600_000})
		tt := ui.NewTester(a.view, 1060, 700)
		snap(tt, "03-upgrade-progress")
	}
	// 4. Selected app whose upgrade failed.
	{
		a := newApp(fixture())
		a.setAct("io.github.tancheng33.tingo", activity{Stage: "failed", Err: "helper exited with status 1"})
		tt := ui.NewTester(a.view, 1060, 700)
		snap(tt, "04-upgrade-failed")
	}
	// 5. Empty skipped tab (start on it so the lens is settled).
	{
		a := newApp(fixture())
		a.tab.Set(filterTabSkipped)
		tt := ui.NewTester(a.view, 1060, 700)
		snap(tt, "05-skipped-empty")
	}
	// 6. Search with no match.
	{
		a := newApp(fixture())
		tt := ui.NewTester(a.view, 1060, 700)
		if err := tt.Focus("搜索 App"); err != nil {
			t.Fatalf("focus search: %v", err)
		}
		tt.Type("zzz")
		snap(tt, "06-search-empty")
	}
	// 7. History page.
	{
		a := newApp(fixture())
		tt := ui.NewTester(a.view, 1060, 700)
		mustClick(t, tt, "更新记录")
		snap(tt, "07-history")
	}
	// 8. Settings page first: App Management missing shows the compact hint.
	{
		fb := fixture()
		setCheck(fb, engine.AppManagementCheck, engine.CheckFail, "cannot modify /Applications: permission denied")
		a := newApp(fb)
		tt := ui.NewTester(a.view, 1060, 700)
		snap(tt, "08-settings-permission")
	}
	// 9. Settings with the full self-check expanded (all ready).
	{
		fb := fixture()
		setCheck(fb, engine.BackupsCheck, engine.CheckOK, "backups directory is writable")
		a := newApp(fb)
		tt := ui.NewTester(a.view, 1060, 700)
		mustClick(t, tt, "设置")
		tt.Scroll(ui.Point{X: 680, Y: 480}, 0, 900)
		tt.Frame()
		mustClick(t, tt, "展开")
		tt.Scroll(ui.Point{X: 680, Y: 480}, 0, 700)
		snap(tt, "09-settings-diagnostics")
	}
	// 10. Reduce Motion: same information, static ambience.
	{
		a := newApp(fixture())
		tt := ui.NewTesterWith(a.view, 1060, 700, ui.TesterOptions{ReduceMotion: true})
		snap(tt, "10-reduce-motion")
	}
	// 11. Ad-hoc identity refusal with the explicit "continue" choice.
	{
		a := newApp(fixture())
		a.setAct("io.github.tancheng33.tingo", activity{Stage: "failed", Err: "verification failed: identity: " + adhocRefusal, CanContinue: true})
		tt := ui.NewTester(a.view, 1060, 700)
		snap(tt, "11-upgrade-adhoc-continue")
	}
	// 12. The confirmation alert before installing without identity proof.
	{
		a := newApp(fixture())
		a.setAct("io.github.tancheng33.tingo", activity{Stage: "failed", Err: "verification failed: identity: " + adhocRefusal, CanContinue: true})
		tt := ui.NewTester(a.view, 1060, 700)
		mustClick(t, tt, "继续安装…")
		snap(tt, "12-settings-adhoc-confirm")
	}
	// 13. Settings with a custom temp directory and cache usage.
	{
		fb := fixture()
		fb.prefs = settings.Default()
		fb.prefs.RelaunchAfterUpgrade = false
		fb.prefs.CacheDir = "/Volumes/External/FarrierCache"
		fb.cacheBytes = 24_600_000
		fb.backupCount = 3
		fb.backupBytes = 356_000_000
		a := newApp(fb)
		tt := ui.NewTester(a.view, 1060, 700)
		mustClick(t, tt, "设置")
		waitFor(t, tt, "cache usage", func() bool {
			return tt.HasText("占用 24.6 MB") && tt.HasText("3 份 · 356.0 MB")
		})
		snap(tt, "13-settings-storage-custom")
	}

	// 14. HTML release notes (inline-styled fragment) render as clean headings
	// and bullet lists, never as raw tags or CSS.
	{
		fb := fixture()
		st := fb.states["io.github.tancheng33.tingo"]
		st.LatestNotes = `<p style="margin:16px 0 6px 0;font-size:13px;font-weight:500;color:#111">新增</p><ul style="margin:0 0 12px 0;padding-left:20px"><li style="margin:0 0 5px 0">「数据与权限」支持导出、合并恢复备忘、文本片段、网址别名和稿纸；恢复前预览新增数量，重复恢复不会重复导入</li><li style="margin:0 0 5px 0">网址、文本片段和屏幕提醒收进对应功能详情；普通内容备份、OTP 加密备份与系统权限集中管理</li></ul><p style="margin:16px 0 6px 0;font-size:13px;font-weight:500;color:#111">变更</p><ul style="margin:0 0 12px 0;padding-left:20px"><li style="margin:0 0 5px 0">设置重新分为通用、启动器、功能、快捷键、数据与权限、关于，侧栏图标去掉底色</li><li style="margin:0 0 5px 0">OTP 移除换钥提醒和彩色字母标，保留账户、验证码、回收站与独立加密备份</li></ul><p style="margin:16px 0 6px 0;font-size:13px;font-weight:500;color:#111">修复</p><ul style="margin:0 0 12px 0;padding-left:20px"><li style="margin:0 0 5px 0">文本片段只在实际复制时读取剪贴板，搜索和预览不再读取</li></ul>`
		fb.states["io.github.tancheng33.tingo"] = st
		a := newApp(fb)
		tt := ui.NewTester(a.view, 1060, 700)
		if !tt.HasText("「数据与权限」支持导出") {
			t.Fatalf("html notes did not render: %q", tt.Texts())
		}
		snap(tt, "14-notes-html")
	}
	// 15. Sparkle release-notes link: the note is a URL to a web page.
	{
		fb := fixture()
		st := fb.states["io.github.tancheng33.tingo"]
		st.LatestNotes = "https://www.drbuho.com/zh-tw/buholaunchpad/release-notes?client=app_sparkle"
		fb.states["io.github.tancheng33.tingo"] = st
		a := newApp(fb)
		tt := ui.NewTester(a.view, 1060, 700)
		snap(tt, "15-notes-url-link")
	}
	// 16. Plain-text release notes keep their line breaks.
	{
		fb := fixture()
		st := fb.states["io.github.tancheng33.tingo"]
		st.LatestNotes = "Save and reuse your favorite Camera Raw looks with presets, including local adjustments.\nTabs and buttons stay put when you resize the window, and the timeline keeps its scroll position."
		fb.states["io.github.tancheng33.tingo"] = st
		a := newApp(fb)
		tt := ui.NewTester(a.view, 1060, 700)
		snap(tt, "16-notes-plain-text")
	}
	// 17. Settings in dark appearance: the appearance picker, the proxy
	// switch, and the dark sidebar hero with the iris brand glow.
	{
		a := newApp(fixture())
		tt := ui.NewTesterWith(a.view, 1060, 700, ui.TesterOptions{Dark: true})
		mustClick(t, tt, "设置")
		snap(tt, "17-settings-dark-appearance")
	}
	// 18. A single paused download: continue/cancel controls and the kept
	// progress percentage.
	{
		a := newApp(fixture())
		a.setAct("io.github.tancheng33.tingo", activity{Stage: "paused", Done: 7_300_000, Total: 14_600_000})
		tt := ui.NewTester(a.view, 1060, 700)
		snap(tt, "18-upgrade-paused")
	}
	// 19. A paused batch queue: header shows continue-all and cancel-all,
	// the selected paused app keeps its progress and explains how to resume.
	{
		a := newApp(fixture())
		a.busy.Set(true)
		a.batchState.Set("paused")
		a.setAct("io.github.tancheng33.tingo", activity{Stage: "paused", Done: 7_300_000, Total: 14_600_000})
		a.setAct("com.follow.clash", activity{Stage: "queued"})
		tt := ui.NewTester(a.view, 1060, 700)
		snap(tt, "19-batch-paused")
	}
	// 20. Sort control showing the chosen rule and a descending-direction
	// icon after choosing the same rule a second time.
	{
		a := newApp(fixture())
		a.chooseSort(sortName)
		a.chooseSort(sortName)
		tt := ui.NewTester(a.view, 1060, 700)
		snap(tt, "20-sort-descending")
	}
}
