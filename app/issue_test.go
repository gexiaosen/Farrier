// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"net/url"
	"runtime"
	"strings"
	"testing"

	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/store"
)

func lastIssueForm(t *testing.T, rawURL string) (title, body string) {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse opened URL %q: %v", rawURL, err)
	}
	if u.Scheme != "https" || u.Host != "github.com" || u.Path != "/gexiaosen/Farrier/issues/new" {
		t.Fatalf("opened URL is not the GitHub new-issue page: %s", rawURL)
	}
	q := u.Query()
	return q.Get("title"), q.Get("body")
}

func TestFailureCardFeedbackOpensPrefilledIssue(t *testing.T) {
	const id = "io.github.tancheng33.tingo"
	fb := fixture()
	fb.states[id] = store.AppState{
		LatestVersion: "0.8.1", LatestURL: "https://example.com/downloads/Tingo-0.8.1.dmg",
		LatestSize: 14_600_000, Source: "github", LastCheckedAt: testCheckedAt,
	}
	a := newApp(fb)
	a.version = "0.0.2"
	tt := newTestTester(a)

	raw := "helper exited with status 1; open /Users/alice/Library/Caches/Farrier/Tingo.dmg; token=secret123"
	a.setAct(id, activity{Stage: "failed", Err: friendlyError(raw), RawErr: raw})
	tt.Frame()

	mustClick(t, tt, "反馈问题")
	waitFor(t, tt, "failure issue opened", func() bool { return len(tt.OpenedURLs()) == 1 })
	title, body := lastIssueForm(t, tt.OpenedURLs()[0])
	if title != "[更新失败] Tingo 0.6.1 → 0.8.1" {
		t.Errorf("issue title = %q", title)
	}
	for _, want := range []string{
		"Farrier: 0.0.2", "OS: " + runtime.GOOS + "/" + runtime.GOARCH,
		"App: Tingo (io.github.tancheng33.tingo)",
		"Version: 0.6.1 -> 0.8.1",
		"Source: GitHub", "Format: DMG", "Stage: 安装",
		"Message: 安装助手异常退出，App 未被替换，请重试。",
		"Detail: helper exited with status 1",
		"<路径已省略>", "token=<已省略>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("issue body missing %q:\n%s", want, body)
		}
	}
	for _, leaked := range []string{"alice", "/Users", "Library/Caches", "secret123", "https://example.com"} {
		if strings.Contains(body, leaked) {
			t.Errorf("issue body leaked %q:\n%s", leaked, body)
		}
	}
}

func TestHistoryFeedbackOpensPrefilledIssue(t *testing.T) {
	fb := fixture()
	a := newApp(fb)
	a.version = "0.0.2"
	tt := newTestTester(a)

	mustClick(t, tt, "更新记录")
	waitFor(t, tt, "history page with feedback button", func() bool { return tt.HasText("反馈记录") })
	mustClick(t, tt, "反馈记录")
	waitFor(t, tt, "history issue opened", func() bool { return len(tt.OpenedURLs()) == 1 })
	title, body := lastIssueForm(t, tt.OpenedURLs()[0])
	if title != "[更新失败] FlClash 0.9.5 → 0.9.6" {
		t.Errorf("issue title = %q", title)
	}
	for _, want := range []string{
		"Farrier: 0.0.2", "App: FlClash (com.follow.clash)",
		"Version: 0.9.5 -> 0.9.6", "Stage: 校验",
		"Message: App 的签名与已安装版本不一致，无法确认来自同一发布者。",
		"Detail: signature mismatch",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("history issue body missing %q:\n%s", want, body)
		}
	}
	// History does not record source or package format; do not invent them.
	if strings.Contains(body, "Source:") || strings.Contains(body, "Format:") {
		t.Errorf("history issue should not claim source/format:\n%s", body)
	}
}

func TestSettingsFeedbackOpensGeneralIssue(t *testing.T) {
	fb := fixture()
	a := newApp(fb)
	a.version = "0.0.2"
	tt := newTestTester(a)

	mustClick(t, tt, "设置")
	scrollSettingsToBottom(tt)
	mustClick(t, tt, "反馈问题")
	waitFor(t, tt, "general issue opened", func() bool { return len(tt.OpenedURLs()) == 1 })
	title, body := lastIssueForm(t, tt.OpenedURLs()[0])
	if title != "[问题反馈] 请简述问题" {
		t.Errorf("issue title = %q", title)
	}
	for _, want := range []string{
		"## 问题描述", "## 复现步骤", "## 期望结果",
		"Farrier: 0.0.2", "OS: " + runtime.GOOS + "/" + runtime.GOARCH,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("general issue body missing %q:\n%s", want, body)
		}
	}
	for _, leaked := range []string{"Tingo", "FlClash", "com.follow.clash", "/Applications", "Detail:"} {
		if strings.Contains(body, leaked) {
			t.Errorf("general issue body should not include %q:\n%s", leaked, body)
		}
	}
}

func TestPackageFormat(t *testing.T) {
	cases := []struct {
		name string
		row  row
		want string
	}{
		{"dmg", row{LatestURL: "https://example.com/Tingo-0.8.1.dmg?download=1"}, "DMG"},
		{"zip", row{LatestURL: "https://example.com/app.zip"}, "ZIP"},
		{"unknown extension", row{LatestURL: "https://example.com/release"}, ""},
		{"app bundle", row{LatestURL: "https://apps.apple.com/app/id123"}, ""},
		{"appimage", row{Format: model.FormatAppImage}, "AppImage"},
		{"portable exe", row{Format: model.FormatExe}, "EXE"},
		{"msi installer", row{Format: model.FormatWin32, InstallKind: model.InstallKindMSI}, "MSI"},
		{"nsis installer", row{Format: model.FormatWin32, InstallKind: model.InstallKindNSIS}, "NSIS"},
	}
	for _, c := range cases {
		if got := packageFormat(c.row); got != c.want {
			t.Errorf("%s: packageFormat = %q, want %q", c.name, got, c.want)
		}
	}
}
