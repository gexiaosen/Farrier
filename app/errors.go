// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

var (
	reStillRunning = regexp.MustCompile(`(?i)^(.+?\.(?:app|AppImage|exe)) is still running(?: after [^;]+)?;`)
	reHTTPStatus   = regexp.MustCompile(`\bHTTP (\d{3})\b`)
)

// friendlyError turns raw engine, helper and update-source errors into one
// short Chinese sentence that names the actual cause. The original error
// stays in the database history and diagnostics; the window only shows the
// concise explanation.
func friendlyError(raw string) string {
	msg := strings.TrimSpace(raw)
	if msg == "" {
		return ""
	}
	lower := strings.ToLower(msg)

	switch {
	case strings.Contains(msg, "AppImage update has no verifiable"):
		return "无法确认发布者身份：AppImage 更新源未提供可验证的签名或摘要。"
	case strings.Contains(msg, "Windows EXE update has no verifiable"):
		return "无法确认发布者身份：Windows 更新源未提供可验证的签名或摘要。"
	case strings.Contains(msg, "ad-hoc app") || strings.Contains(msg, "ad-hoc 签名"):
		return "无法确认发布者身份：App 为 ad-hoc 签名，更新源未提供可验证的签名或摘要。"
	case reStillRunning.MatchString(msg):
		m := reStillRunning.FindStringSubmatch(msg)
		name := m[1]
		if ext := filepath.Ext(name); strings.EqualFold(ext, ".app") || strings.EqualFold(ext, ".AppImage") || strings.EqualFold(ext, ".exe") {
			name = strings.TrimSuffix(name, ext)
		}
		if name == "" {
			name = "App"
		}
		return name + " 仍在运行，请先退出后再重试。"
	case strings.Contains(lower, "verification failed: ed_signature") || strings.Contains(lower, "verification failed: source_signature"):
		return "更新源的 Sparkle 签名校验未通过，安装包可能已被篡改。"
	case strings.Contains(lower, "verification failed: identity") || strings.Contains(lower, "signature mismatch"):
		return "App 的签名与已安装版本不一致，无法确认来自同一发布者。"
	case strings.Contains(lower, "rate limit"):
		return "更新源请求过于频繁，请稍后再试。"
	case strings.Contains(lower, "verification failed: signature"):
		return "更新源签名验证失败，安装包可能已被篡改。"
	case strings.Contains(lower, "verification failed: sha256") || strings.Contains(lower, "verification failed: digest") || strings.Contains(lower, "checksum mismatch") || strings.Contains(lower, "digest mismatch"):
		return "安装包摘要与更新源提供的不一致，文件可能不完整。"
	case strings.Contains(lower, "verification failed: codesign") || strings.Contains(lower, "verification failed: code_signature"):
		return "新版本代码签名校验未通过。"
	case strings.Contains(lower, "verification failed: bundle_id") || strings.Contains(lower, "verification failed: bundle id"):
		return "新版本的 Bundle ID 与已安装版本不一致。"
	case strings.Contains(lower, "verification failed: min_os") || strings.Contains(lower, "minimum system"):
		return "新版本要求更高的 macOS 版本。"
	case strings.Contains(lower, "verification failed: version"):
		return "新版本号不高于已安装版本。"
	case strings.Contains(lower, "has no update source"):
		return "没有可用的更新源。"
	case strings.Contains(lower, "still running"):
		return "App 仍在运行，请先退出后再重试。"
	case strings.Contains(lower, "permission denied") || strings.Contains(lower, "operation not permitted") ||
		strings.Contains(lower, "app management"):
		if runtime.GOOS == "windows" {
			return "没有修改安装目录的权限，请退出正在占用的程序、以管理员身份运行，或把便携 App 放到用户目录。"
		}
		if runtime.GOOS == "linux" {
			return "没有修改安装目录的权限，请检查文件和目录是否归当前用户所有。"
		}
		return "没有修改 /Applications 的权限，请在设置中允许 Farrier 的「App 管理」权限。"
	case strings.Contains(lower, "no space left on device"):
		return "磁盘空间不足，请清理后重试。"
	case strings.Contains(lower, "context deadline exceeded") || strings.Contains(lower, "timeout") ||
		strings.Contains(lower, "timed out"):
		return "连接更新源超时，请检查网络或代理后重试。"
	case strings.Contains(lower, "no such host") || strings.Contains(lower, "connection refused") ||
		strings.Contains(lower, "network is unreachable") || strings.Contains(lower, "dial tcp") ||
		strings.Contains(lower, "connection reset") || strings.Contains(lower, "only https"):
		return "无法连接更新源，请检查网络或代理后重试。"
	case strings.Contains(lower, "helper did not report back"):
		return "安装助手长时间没有响应，App 未被替换，请重试。"
	case strings.Contains(lower, "helper exited with status"):
		return "安装助手异常退出，App 未被替换，请重试。"
	case strings.Contains(lower, "staged app is missing"):
		return "暂存的安装副本已丢失，请重新更新。"
	case strings.Contains(lower, "target app not found"):
		return "找不到已安装的 App，可能已被移动或删除。"
	case strings.Contains(lower, "unpack ") || strings.Contains(lower, "not a valid") ||
		strings.Contains(lower, "invalid archive"):
		return "安装包解压失败，文件可能已损坏。"
	case strings.Contains(lower, "no asset matches"):
		return "更新源里没有适配当前系统的安装包。"
	}

	if m := reHTTPStatus.FindStringSubmatch(msg); len(m) == 2 {
		switch m[1] {
		case "404":
			return "更新文件不存在（HTTP 404）。"
		case "403", "401":
			return "更新源拒绝了请求（HTTP " + m[1] + "）。"
		case "429":
			return "请求过于频繁，请稍后再试（HTTP 429）。"
		default:
			return "更新源暂时不可用（HTTP " + m[1] + "）。"
		}
	}
	// Already a human-readable Chinese explanation: keep it as is.
	for _, r := range msg {
		if r >= 0x4e00 && r <= 0x9fff {
			return msg
		}
	}
	if strings.Contains(lower, "unsupported archive type") {
		return "这种更新包格式暂不支持自动安装，请前往官网下载。"
	}
	return "升级没有完成，请稍后重试。"
}

// continueConfirmCopy returns the title and body of the explicit override
// dialog shown when only the identity gate refused the update.
func continueConfirmCopy() (title, body string) {
	if runtime.GOOS == "windows" {
		return "仍然继续安装这个更新？",
			"这个 Windows 程序的更新源没有提供可验证的签名或摘要，无法确认发布者身份。\n\n继续安装会跳过身份检查；版本号、摘要和 Authenticode 状态等其余校验仍会执行。只在你信任该软件下载来源时继续。"
	}
	if runtime.GOOS == "linux" {
		return "仍然继续安装这个更新？",
			"这个 AppImage 的更新源没有提供可验证的签名或摘要，无法确认发布者身份。\n\n继续安装会跳过身份检查；版本号与摘要等其余校验仍会执行。只在你信任该软件下载来源时继续。"
	}
	return "仍然继续安装这个更新？",
		"这个 App 是 ad-hoc 签名，更新源也没有提供可验证的签名或摘要，无法确认发布者身份。\n\n继续安装会跳过身份连续性检查；bundle ID、版本号、系统版本和代码签名仍会校验。只在你信任该软件下载来源时继续。"
}
