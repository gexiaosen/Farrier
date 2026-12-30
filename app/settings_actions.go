// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"time"

	"github.com/gexiaosen/farrier/internal/engine"
	"github.com/gexiaosen/farrier/internal/settings"
)

// autoCheckDelay is how long after the window opens the launch check runs.
// A variable so tests can shorten it.
var autoCheckDelay = 600 * time.Millisecond

// scheduleAutoCheck queues one update check after startup when the user
// kept "启动后自动检查更新" on. Called from setupWindow on the main thread.
func (a *app) scheduleAutoCheck() {
	if a.b == nil || !a.b.Settings().AutoCheckOnLaunch {
		return
	}
	time.AfterFunc(autoCheckDelay, func() {
		a.post(func() {
			if a.b == nil || a.busy.Peek() {
				return
			}
			a.startCheck()
		})
	})
}

// syncPreferences copies the persisted settings into the page signals.
func (a *app) syncPreferences() {
	if a.b == nil {
		a.applyPrefs(settings.Default())
		return
	}
	a.applyPrefs(a.b.Settings())
}

func (a *app) applyPrefs(p settings.Settings) {
	p = p.Normalized()
	a.autoCheck.Set(p.AutoCheckOnLaunch)
	a.relaunch.Set(p.RelaunchAfterUpgrade)
	a.cacheDir.Set(p.CacheDir)
	a.cachePath.Set(p.EffectiveCacheDir())
	a.keepBackups.Set(p.KeepBackups)
	a.dlConcurrency.Set(p.ConcurrentDownloads())
	a.dlConnections.Set(p.DownloadThreads())
	a.appearance.Set(appearanceIndex(p.Appearance))
	a.useSystemProxy.Set(p.UseSystemProxy)
	a.appearanceMode = p.Appearance
}

// appearanceLabels are the segmented control's choices, in signal order.
var appearanceLabels = [3]string{"跟随系统", "白天", "黑夜"}

func appearanceIndex(m settings.Appearance) int {
	switch m {
	case settings.AppearanceLight:
		return 1
	case settings.AppearanceDark:
		return 2
	default:
		return 0
	}
}

func appearanceFromIndex(i int) settings.Appearance {
	switch i {
	case 1:
		return settings.AppearanceLight
	case 2:
		return settings.AppearanceDark
	default:
		return settings.AppearanceSystem
	}
}

// applyThemeForAppearance switches the live MyGo theme to the active
// appearance: an explicit light/dark theme, or following the OS.
func (a *app) applyThemeForAppearance() {
	if a.ctx == nil {
		return
	}
	switch a.appearanceMode {
	case settings.AppearanceLight:
		a.ctx.SetTheme(lucentTheme(false))
	case settings.AppearanceDark:
		a.ctx.SetTheme(lucentTheme(true))
	default:
		a.ctx.SetThemes(lucentThemes())
	}
}

// applyAppearance applies the active appearance both to the live view and
// to native window chrome.
func (a *app) applyAppearance(mode settings.Appearance) {
	a.appearanceMode = mode
	if a.sys != nil {
		a.sys.SetAppearance(mode)
	}
	a.applyThemeForAppearance()
}

// onAppearanceChange persists the segmented appearance choice and applies it
// immediately, reverting to the saved value if saving fails.
func (a *app) onAppearanceChange() {
	if a.b == nil {
		a.applyAppearance(appearanceFromIndex(a.appearance.Peek()))
		return
	}
	a.savePreferenceToggle()
	a.applyAppearance(a.appearanceMode)
}

// onUseSystemProxyChange persists the proxy switch; the engine reads the
// saved preference on the next check or download.
func (a *app) onUseSystemProxyChange() {
	a.savePreferenceToggle()
}

// syncLaunchAtLogin reads the system login item state when available.
func (a *app) syncLaunchAtLogin() {
	if a.sys == nil {
		return
	}
	a.launchAtLogin.Set(a.sys.OpenAtLogin())
}

// relaunchEnabled reads the current relaunch preference.
func (a *app) relaunchEnabled() bool {
	if a.b == nil {
		return true
	}
	return a.b.Settings().RelaunchAfterUpgrade
}

// savePreferenceToggle persists the two in-app switches.
func (a *app) savePreferenceToggle() {
	if a.b == nil {
		return
	}
	p := a.b.Settings()
	p.AutoCheckOnLaunch = a.autoCheck.Peek()
	p.RelaunchAfterUpgrade = a.relaunch.Peek()
	p.KeepBackups = a.keepBackups.Peek()
	p.DownloadConcurrency = a.dlConcurrency.Peek()
	p.DownloadConnections = a.dlConnections.Peek()
	p.Appearance = appearanceFromIndex(a.appearance.Peek())
	p.UseSystemProxy = a.useSystemProxy.Peek()
	if err := a.b.SaveSettings(p); err != nil {
		a.notice.Set("保存设置失败：" + err.Error())
		a.applyPrefs(a.b.Settings())
		return
	}
	a.appearanceMode = p.Appearance
	a.applyPrefs(p)
	a.clearSettingsNotice()
}

func (a *app) clearSettingsNotice() {
	if len(a.notice.Peek()) >= len("保存设置失败") && a.notice.Peek()[:len("保存设置失败")] == "保存设置失败" {
		a.notice.Set("")
	}
}

func (a *app) onAutoCheckChange() { a.savePreferenceToggle() }

// onDownloadTasksPick saves the concurrent-download count picked from the
// dropdown (1..MaxDownloadConcurrency).
func (a *app) onDownloadTasksPick(n int) {
	if n < 1 || n > settings.MaxDownloadConcurrency || n == a.dlConcurrency.Peek() {
		return
	}
	a.dlConcurrency.Set(n)
	a.savePreferenceToggle()
}

// onDownloadThreadsPick saves the total thread count picked from the
// dropdown: the cap shared by all downloads running at once.
func (a *app) onDownloadThreadsPick(n int) {
	if n == a.dlConnections.Peek() {
		return
	}
	a.dlConnections.Set(n)
	a.savePreferenceToggle()
}
func (a *app) onRelaunchChange()    { a.savePreferenceToggle() }
func (a *app) onKeepBackupsChange() { a.savePreferenceToggle() }
func (a *app) onLaunchAtLoginChange() {
	want := a.launchAtLogin.Peek()
	if a.sys == nil {
		a.launchAtLogin.Set(false)
		a.notice.Set("登录时启动只在桌面应用中可用")
		return
	}
	if err := a.sys.SetOpenAtLogin(want); err != nil {
		a.launchAtLogin.Set(a.sys.OpenAtLogin())
		a.notice.Set("设置登录时启动失败：" + err.Error())
		return
	}
	a.launchAtLogin.Set(a.sys.OpenAtLogin())
	if a.ctx != nil {
		if a.launchAtLogin.Peek() {
			a.ctx.Toast("已开启登录时启动")
		} else {
			a.ctx.Toast("已关闭登录时启动")
		}
	}
}

// chooseCacheDir asks for a new temp directory and switches to it.
func (a *app) chooseCacheDir() {
	if a.b == nil || a.busy.Peek() || a.checking.Peek() {
		return
	}
	if a.sys == nil {
		a.notice.Set("当前环境无法打开目录选择器")
		return
	}
	dir, err := a.sys.ChooseFolder("选择临时文件目录", a.cachePath.Peek())
	if err != nil {
		a.notice.Set("选择目录失败：" + err.Error())
		return
	}
	if dir == "" {
		return // cancelled
	}
	a.applyCacheDir(dir)
}

// resetCacheDir switches back to the default temp directory.
func (a *app) resetCacheDir() {
	if a.b == nil || a.busy.Peek() || a.checking.Peek() {
		return
	}
	a.applyCacheDir("")
}

func (a *app) applyCacheDir(dir string) {
	if a.b == nil {
		return
	}
	if dir != "" {
		if err := settings.ValidateCacheDir(dir); err != nil {
			a.notice.Set("不能使用这个目录：" + err.Error())
			return
		}
	}
	p := a.b.Settings()
	p.CacheDir = dir
	if err := a.b.SaveSettings(p); err != nil {
		a.notice.Set("保存临时文件目录失败：" + err.Error())
		return
	}
	a.applyPrefs(p)
	a.refreshCacheUsage()
	a.refreshBackupUsage()
	if a.ctx != nil {
		if dir == "" {
			a.ctx.Toast("已恢复默认临时文件目录")
		} else {
			a.ctx.Toast("临时文件目录已更新")
		}
	}
}

// openCacheDir shows the active temp directory in the file manager.
func (a *app) openCacheDir() {
	if a.sys == nil {
		return
	}
	if err := a.sys.OpenPath(a.cachePath.Peek()); err != nil {
		a.notice.Set("打开临时文件目录失败：" + err.Error())
	}
}

// cleanCache removes downloaded archives and staged copies in the
// background.
func (a *app) cleanCache() {
	if a.b == nil || a.busy.Peek() || a.checking.Peek() {
		return
	}
	go func() {
		n, err := a.b.CleanCache()
		a.post(func() {
			if err != nil {
				a.notice.Set("清理临时文件失败：" + err.Error())
				return
			}
			a.cacheBytes.Set(0)
			if a.ctx != nil {
				if n > 0 {
					a.ctx.Toast("已清理临时文件 " + sizeLabel(n))
				} else {
					a.ctx.Toast("没有临时文件需要清理")
				}
			}
		})
	}()
}

// refreshCacheUsage measures the temp directory in the background.
func (a *app) refreshCacheUsage() {
	if a.b == nil {
		a.cacheBytes.Set(0)
		return
	}
	go func() {
		n, err := a.b.CacheUsage()
		if err == nil {
			a.post(func() { a.cacheBytes.Set(n) })
		}
	}()
}

func (a *app) cacheUsageText() string {
	n := a.cacheBytes.Get()
	if n <= 0 {
		return "没有临时文件"
	}
	return "占用 " + sizeLabel(n)
}

// cleanBackups removes every previous-version backup in the background.
func (a *app) cleanBackups() {
	if a.b == nil || a.busy.Peek() || a.checking.Peek() {
		return
	}
	go func() {
		n, err := a.b.CleanBackups()
		a.post(func() {
			if err != nil {
				a.notice.Set("清理旧版本备份失败：" + err.Error())
				return
			}
			a.backupCount.Set(0)
			a.backupBytes.Set(0)
			if a.ctx != nil {
				if n > 0 {
					a.ctx.Toast("已清理旧版本备份 " + sizeLabel(n))
				} else {
					a.ctx.Toast("没有旧版本备份需要清理")
				}
			}
		})
	}()
}

// refreshBackupUsage measures previous-version backups in the background.
func (a *app) refreshBackupUsage() {
	if a.b == nil {
		a.backupCount.Set(0)
		a.backupBytes.Set(0)
		return
	}
	go func() {
		count, bytes := a.b.BackupUsage()
		a.post(func() {
			a.backupCount.Set(count)
			a.backupBytes.Set(bytes)
		})
	}()
}

func (a *app) backupUsageText() string {
	count := a.backupCount.Get()
	if count <= 0 {
		return "暂无备份"
	}
	return fmt.Sprintf("%d 份 · %s", count, sizeLabel(a.backupBytes.Get()))
}

// settingsNeedsAttention reports whether the sidebar settings button should
// show a warning dot. Use it inside bindings only.
func (a *app) settingsNeedsAttention() bool {
	if a.appManagementBlocked() {
		return true
	}
	st := a.helperStatus.Get()
	return st == engine.CheckFail || st == engine.CheckWarn
}
