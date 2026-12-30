// SPDX-License-Identifier: GPL-3.0-or-later

// Package issue builds prefilled GitHub new-issue links for Farrier's
// user-initiated feedback buttons. Nothing here sends network requests or
// talks to GitHub: it only turns a small, sanitized report into a URL that
// opens the GitHub form in the user's browser, where the user can review,
// edit and submit it themselves.
package issue

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

const (
	// Repository is Farrier's public source repository.
	Repository   = "https://github.com/gexiaosen/Farrier"
	newIssueBase = Repository + "/issues/new"

	// MaxURLLength keeps the prefilled link comfortably below the query
	// length most browsers, proxies and GitHub accept.
	MaxURLLength = 7000

	detailRunelimit = 1000
	titleRuneLimit  = 120
)

// Report is the fixed, local-only shape of a failure report. Empty fields
// are omitted from the generated body; nothing outside these fields is
// ever placed in the draft.
type Report struct {
	AppName        string
	BundleID       string
	From           string
	To             string
	Source         string
	Format         string
	Stage          string
	Message        string
	Detail         string
	FarrierVersion string
	OS             string
	Arch           string
}

// Draft is a prefilled GitHub issue page. CopyBody is set when the encoded
// URL had to be shortened to a title-only link; the caller should put Body
// on the clipboard so the user can paste it into the page.
type Draft struct {
	Title    string
	Body     string
	URL      string
	CopyBody bool
}

// FailureDraft builds the prefilled issue for one failed upgrade attempt.
func FailureDraft(r Report) Draft {
	title := failureTitle(r)
	detail := SanitizeDetail(r.Detail)
	message := cutRunes(SanitizeDetail(r.Message), 300)
	if detail != "" && detail == message {
		detail = ""
	}
	body := failureBody(r, detail)
	if u := newIssueURL(title, body); len(u) <= MaxURLLength {
		return Draft{Title: title, Body: body, URL: u}
	}
	// The free-text error detail is the only unbounded field; drop it first.
	body = failureBody(r, "")
	if u := newIssueURL(title, body); len(u) <= MaxURLLength {
		return Draft{Title: title, Body: body, URL: u}
	}
	// Extremely long app names/errors: keep the title in the URL and copy
	// the body for the user to paste.
	body = failureBody(r, detail)
	return Draft{Title: title, Body: body, URL: titleOnlyURL(title), CopyBody: true}
}

// GeneralDraft builds the generic feedback issue opened from Settings. It
// contains only Farrier's version and the OS/architecture pair.
func GeneralDraft(farrierVersion, osName, arch string) Draft {
	title := "[问题反馈] 请简述问题"
	body := generalBody(farrierVersion, osName, arch)
	if u := newIssueURL(title, body); len(u) <= MaxURLLength {
		return Draft{Title: title, Body: body, URL: u}
	}
	return Draft{Title: title, Body: body, URL: titleOnlyURL(title), CopyBody: true}
}

func field(s string, limit int) string { return cutRunes(codeSafe(s), limit) }

func failureTitle(r Report) string {
	name := field(r.AppName, 80)
	if name == "" {
		name = field(r.BundleID, 128)
	}
	if name == "" {
		name = "App"
	}
	from := field(r.From, 64)
	to := field(r.To, 64)
	switch {
	case from != "" && to != "":
		name += " " + from + " → " + to
	case to != "":
		name += " → " + to
	case from != "":
		name += " " + from
	}
	return cutRunes("[更新失败] "+name, titleRuneLimit)
}

func failureBody(r Report, detail string) string {
	var b strings.Builder
	b.WriteString("## 问题描述\n<!-- 请说明发生了什么，可补充复现步骤 -->\n\n")
	b.WriteString("## 期望结果\n<!-- 你期望 Farrier 怎么处理？ -->\n\n")
	b.WriteString("<details>\n<summary>环境与诊断（自动生成，可删改）</summary>\n\n```text\n")
	writeEnv(&b, r.FarrierVersion, r.OS, r.Arch)

	app := field(r.AppName, 80)
	bundle := field(r.BundleID, 128)
	switch {
	case app != "" && bundle != "" && app != bundle:
		fmt.Fprintf(&b, "App: %s (%s)\n", app, bundle)
	case app != "":
		fmt.Fprintf(&b, "App: %s\n", app)
	case bundle != "":
		fmt.Fprintf(&b, "App: %s\n", bundle)
	}
	from, to := field(r.From, 64), field(r.To, 64)
	switch {
	case from != "" && to != "":
		fmt.Fprintf(&b, "Version: %s -> %s\n", from, to)
	case to != "":
		fmt.Fprintf(&b, "Version: -> %s\n", to)
	case from != "":
		fmt.Fprintf(&b, "Version: %s\n", from)
	}
	if v := field(r.Source, 40); v != "" {
		fmt.Fprintf(&b, "Source: %s\n", v)
	}
	if v := field(r.Format, 20); v != "" {
		fmt.Fprintf(&b, "Format: %s\n", v)
	}
	if v := field(r.Stage, 20); v != "" {
		fmt.Fprintf(&b, "Stage: %s\n", v)
	}
	if v := field(SanitizeDetail(r.Message), 300); v != "" {
		fmt.Fprintf(&b, "Message: %s\n", v)
	}
	if detail != "" {
		fmt.Fprintf(&b, "Detail: %s\n", field(detail, detailRunelimit+1))
	}
	b.WriteString("```\n\n</details>\n")
	return b.String()
}

func generalBody(farrierVersion, osName, arch string) string {
	var b strings.Builder
	b.WriteString("## 问题描述\n<!-- 请说明遇到了什么问题 -->\n\n")
	b.WriteString("## 复现步骤\n1. \n2. \n\n")
	b.WriteString("## 期望结果\n<!-- 你期望 Farrier 怎么处理？ -->\n\n")
	b.WriteString("<details>\n<summary>环境（自动生成，可删改）</summary>\n\n```text\n")
	writeEnv(&b, farrierVersion, osName, arch)
	b.WriteString("```\n\n</details>\n")
	return b.String()
}

func writeEnv(b *strings.Builder, farrierVersion, osName, arch string) {
	ver := field(farrierVersion, 64)
	if ver == "" {
		ver = "dev"
	}
	osPart := field(osName, 32)
	if osPart == "" {
		osPart = "unknown"
	}
	archPart := field(arch, 32)
	if archPart == "" {
		archPart = "unknown"
	}
	fmt.Fprintf(b, "Farrier: %s\nOS: %s/%s\n", ver, osPart, archPart)
}

func newIssueURL(title, body string) string {
	q := url.Values{}
	q.Set("title", title)
	q.Set("body", body)
	return newIssueBase + "?" + q.Encode()
}

func titleOnlyURL(title string) string {
	q := url.Values{}
	q.Set("title", title)
	return newIssueBase + "?" + q.Encode()
}

// StageForError maps a raw engine/helper error string to the rough upgrade
// stage shown in the report. It is a label only and never changes behavior.
func StageForError(raw string) string {
	l := strings.ToLower(raw)
	containsAny := func(needles ...string) bool {
		for _, n := range needles {
			if strings.Contains(l, n) {
				return true
			}
		}
		return false
	}
	switch {
	case raw == "":
		return ""
	case containsAny("no asset matches", "has no update source", "rate limit"):
		return "检查更新"
	case containsAny("verification", "checksum", "digest", "signature", "identity",
		"bundle id", "bundle_id", "min_os", "unpack", "not a valid", "invalid archive",
		"code_sign", "codesign"):
		return "校验"
	case containsAny("helper", "install", "rollback", "still running", "permission denied",
		"operation not permitted", "app management", "target app not found",
		"staged app is missing"):
		return "安装"
	case containsAny("download", "http ", "timeout", "timed out", "context deadline",
		"dial ", "no such host", "connection", "eof", "network", "only https"):
		return "下载"
	default:
		return "更新"
	}
}

var (
	reURL          = regexp.MustCompile(`(?i)\b(?:https?|ftp|file)://[^\s"'<>]+`)
	reBearer       = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/\-=]+`)
	reSecretParam  = regexp.MustCompile(`(?i)\b(token|access_token|refresh_token|sig|signature|key|secret|password|authorization|cookie)\s*([=:])\s*("[^"]*"|'[^']*'|[^\s,;&]+)`)
	reWinUserPath  = regexp.MustCompile(`(?i)\b[A-Za-z]:\\Users\\[^\\\s"'<>]+(?:\\[^\s"'<>]*)*`)
	reWinPath      = regexp.MustCompile(`(?i)\b[A-Za-z]:\\[^\s"'<>|]+`)
	reUnixUserPath = regexp.MustCompile(`(?i)/(?:Users|home)/[^/\s"'<>:]+(?:/[^\s"'<>:]*)*`)
	reHomePath     = regexp.MustCompile(`(^|[\s"'(\[=:,])~/[^\s"'<>:,]+`)
	reUnixPath     = regexp.MustCompile(`(^|[\s"'(\[=:,])(/(?:[^\s"'<>:,]+/)*[^\s"'<>:,]+)`)
	reIPv4         = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?::\d+)?\b`)
	reIPv6Bracket  = regexp.MustCompile(`\[[0-9A-Fa-f:]{2,}\]`)
	reHostPort     = regexp.MustCompile(`(?i)\b(?:localhost|(?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}):\d{1,5}\b`)
)

// SanitizeDetail removes local paths, URLs, addresses, credentials and
// control characters from a raw error string before it can enter a draft.
// It is deliberately conservative: unknown junk is kept as short text, but
// known sensitive shapes become placeholders.
func SanitizeDetail(raw string) string {
	s := strings.Join(strings.Fields(raw), " ")
	if s == "" {
		return ""
	}
	s = reURL.ReplaceAllString(s, "<链接已省略>")
	s = reBearer.ReplaceAllString(s, "Bearer <已省略>")
	s = reSecretParam.ReplaceAllString(s, "${1}${2}<已省略>")
	s = reWinUserPath.ReplaceAllString(s, "<路径已省略>")
	s = reWinPath.ReplaceAllString(s, "<路径已省略>")
	s = reUnixUserPath.ReplaceAllString(s, "<路径已省略>")
	s = reHomePath.ReplaceAllString(s, "${1}<路径已省略>")
	s = reUnixPath.ReplaceAllString(s, "${1}<路径已省略>")
	s = reIPv4.ReplaceAllString(s, "<地址已省略>")
	s = reIPv6Bracket.ReplaceAllString(s, "<地址已省略>")
	s = reHostPort.ReplaceAllString(s, "<地址已省略>")
	s = strings.Join(strings.Fields(s), " ")
	return cutRunes(s, detailRunelimit)
}

func codeSafe(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	// A literal fence inside a fenced code block would close it early.
	s = strings.ReplaceAll(s, "```", "'''")
	s = strings.ReplaceAll(s, "`", "'")
	return s
}

func cutRunes(s string, limit int) string {
	rs := []rune(s)
	if len(rs) <= limit {
		return s
	}
	return string(rs[:limit]) + "…"
}
