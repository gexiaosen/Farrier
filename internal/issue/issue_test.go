// SPDX-License-Identifier: GPL-3.0-or-later

package issue

import (
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"
)

func decodeDraft(t *testing.T, d Draft) (title, body string) {
	t.Helper()
	u, err := url.Parse(d.URL)
	if err != nil {
		t.Fatalf("parse URL %q: %v", d.URL, err)
	}
	if u.Scheme != "https" || u.Host != "github.com" || u.Path != "/gexiaosen/Farrier/issues/new" {
		t.Fatalf("unexpected issue endpoint: %s", d.URL)
	}
	q := u.Query()
	return q.Get("title"), q.Get("body")
}

func TestFailureDraftBuildsPrefilledIssue(t *testing.T) {
	r := Report{
		AppName:        "WorkBuddy",
		BundleID:       "com.tencent.workbuddy.mac",
		From:           "5.13.2",
		To:             "5.13.2.46730741",
		Source:         "GitHub",
		Format:         "DMG",
		Stage:          "安装",
		Message:        "安装助手异常退出，App 未被替换，请重试。",
		Detail:         "helper exited with status 1",
		FarrierVersion: "0.0.2",
		OS:             "darwin",
		Arch:           "arm64",
	}
	d := FailureDraft(r)
	if d.CopyBody {
		t.Fatal("normal failure draft fell back to clipboard copy")
	}
	if len(d.URL) > MaxURLLength {
		t.Fatalf("URL length = %d, want <= %d", len(d.URL), MaxURLLength)
	}
	title, body := decodeDraft(t, d)
	if title != "[更新失败] WorkBuddy 5.13.2 → 5.13.2.46730741" {
		t.Errorf("title = %q", title)
	}
	for _, want := range []string{
		"## 问题描述", "## 期望结果", "环境与诊断（自动生成，可删改）",
		"Farrier: 0.0.2", "OS: darwin/arm64",
		"App: WorkBuddy (com.tencent.workbuddy.mac)",
		"Version: 5.13.2 -> 5.13.2.46730741",
		"Source: GitHub", "Format: DMG", "Stage: 安装",
		"Message: 安装助手异常退出，App 未被替换，请重试。",
		"Detail: helper exited with status 1",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q:\n%s", want, body)
		}
	}
	if body != d.Body || title != d.Title {
		t.Error("Draft fields do not match decoded URL")
	}
}

func TestSanitizeDetailRemovesPrivateShapes(t *testing.T) {
	raw := `helper exited with status 1; open /Users/alice/Library/Caches/Farrier/x.dmg failed; ` +
		`fallback /home/bob/.cache/y.part; win C:\Users\carol\AppData\Local\Zed\cache.bin; ` +
		`feed https://user:pass@example.com/update?token=urlsecret; proxy 127.0.0.1:7897; ` +
		`Authorization: Bearer abc.def; token=abc123 sig="xyz"; remote [2001:db8::1]; ` +
		`logs ~/Library/Logs/Farrier/helper.log and /var/folders/ab/T/helper.log; ` +
		`proxy myproxy.internal:7897`
	got := SanitizeDetail(raw)
	for _, leaked := range []string{
		"alice", "bob", "carol", "example.com", "urlsecret", "127.0.0.1", "7897",
		"abc.def", "abc123", "xyz", "2001:db8", "Library", "var/folders", "myproxy.internal",
	} {
		if strings.Contains(got, leaked) {
			t.Errorf("sanitized detail still contains %q: %q", leaked, got)
		}
	}
	for _, want := range []string{
		"helper exited with status 1",
		"<路径已省略>", "<链接已省略>", "<地址已省略>",
		"Authorization:<已省略>", "token=<已省略>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("sanitized detail missing %q: %q", want, got)
		}
	}
	if strings.TrimSpace(SanitizeDetail("")) != "" {
		t.Error("empty detail should stay empty")
	}
}

func TestFailureDraftSanitizesMessageToo(t *testing.T) {
	r := Report{
		AppName:        "Tingo",
		BundleID:       "io.github.tancheng33.tingo",
		From:           "0.6.1",
		To:             "0.8.1",
		Message:        "更新失败：无法读取 /Users/alice/Secret/app.dmg，连接 10.0.0.5:8080",
		Detail:         "更新失败：无法读取 /Users/alice/Secret/app.dmg，连接 10.0.0.5:8080",
		FarrierVersion: "0.0.2",
	}
	d := FailureDraft(r)
	_, body := decodeDraft(t, d)
	for _, leaked := range []string{"alice", "Secret", "/Users", "10.0.0.5", "8080"} {
		if strings.Contains(body, leaked) {
			t.Errorf("body leaked %q from message:\n%s", leaked, body)
		}
	}
	if strings.Contains(body, "Detail:") {
		t.Errorf("detail identical to message should not be repeated:\n%s", body)
	}
}

func TestSanitizeDetailTruncates(t *testing.T) {
	got := SanitizeDetail(strings.Repeat("错", 3000))
	if n := utf8.RuneCountInString(got); n > detailRunelimit+1 {
		t.Fatalf("rune count = %d, want <= %d", n, detailRunelimit+1)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatal("truncated detail should end with ellipsis")
	}
}

func TestFailureDraftDropsDetailWhenURLLong(t *testing.T) {
	r := Report{
		AppName:        "Tingo",
		BundleID:       "io.github.tancheng33.tingo",
		From:           "0.6.1",
		To:             "0.8.1",
		Stage:          "校验",
		Message:        "安装包摘要与更新源提供的不一致，文件可能不完整。",
		Detail:         strings.Repeat("错", 1200),
		FarrierVersion: "0.0.2",
		OS:             "darwin",
		Arch:           "arm64",
	}
	d := FailureDraft(r)
	if d.CopyBody {
		t.Fatal("long detail should be dropped instead of falling back to clipboard")
	}
	if len(d.URL) > MaxURLLength {
		t.Fatalf("URL length = %d, want <= %d", len(d.URL), MaxURLLength)
	}
	_, body := decodeDraft(t, d)
	if strings.Contains(body, "Detail:") {
		t.Errorf("overlong detail should be omitted:\n%s", body)
	}
	if !strings.Contains(body, "Message: 安装包摘要与更新源提供的不一致") {
		t.Errorf("structured fields should remain:\n%s", body)
	}
}

func TestFailureDraftEscapesFenceAndExpandsPlaceholder(t *testing.T) {
	r := Report{
		AppName:        "My```App\nName",
		BundleID:       "com.example.app",
		From:           "1.0\n",
		To:             "1.1",
		Detail:         "bad ```fence``` here",
		FarrierVersion: "0.0.2",
	}
	d := FailureDraft(r)
	title, body := decodeDraft(t, d)
	if strings.ContainsAny(title, "\n`") {
		t.Errorf("title should be one plain line: %q", title)
	}
	if strings.Count(body, "```") != 2 {
		t.Errorf("body should keep only the template's code fences:\n%s", body)
	}
	if !strings.Contains(body, "Detail: bad '''fence''' here") ||
		!strings.Contains(body, "App: My'''App Name (com.example.app)") {
		t.Errorf("fields were not sanitized for the code block:\n%s", body)
	}
}

func TestGeneralDraftHasOnlyEnvironment(t *testing.T) {
	d := GeneralDraft("0.0.2", "darwin", "arm64")
	title, body := decodeDraft(t, d)
	if title != "[问题反馈] 请简述问题" {
		t.Errorf("title = %q", title)
	}
	for _, want := range []string{
		"## 问题描述", "## 复现步骤", "## 期望结果",
		"Farrier: 0.0.2", "OS: darwin/arm64",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{"Tingo", "Bundle", "/Applications", "Detail:", "Token", "Users"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("general draft should not contain %q:\n%s", unwanted, body)
		}
	}
	if d.CopyBody {
		t.Fatal("short general draft should not copy to clipboard")
	}
}

func TestStageForError(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"", ""},
		{"get \"https://example.com/x\": EOF", "下载"},
		{"context deadline exceeded", "下载"},
		{"verification failed: sha256", "校验"},
		{"unpack failed: invalid archive", "校验"},
		{"helper exited with status 1", "安装"},
		{"app is still running", "安装"},
		{"permission denied", "安装"},
		{"no asset matches current platform", "检查更新"},
		{"something odd happened", "更新"},
	}
	for _, c := range cases {
		if got := StageForError(c.raw); got != c.want {
			t.Errorf("StageForError(%q) = %q, want %q", c.raw, got, c.want)
		}
	}
}
