// SPDX-License-Identifier: GPL-3.0-or-later

package changelog

import (
	"strings"
	"testing"
)

func TestPrepareKinds(t *testing.T) {
	htmlFragment := `<p style="margin:16px 0 6px 0;font-size:13px;font-weight:500;color:#111">新增</p><ul style="margin:0 0 12px 0;padding-left:20px"><li style="margin:0 0 5px 0">「数据与权限」支持导出、合并恢复备忘</li><li style="margin:0 0 5px 0">网址、文本片段收进对应功能详情</li></ul><p style="margin:16px 0 6px 0;font-size:13px;font-weight:500;color:#111">修复</p><ul><li>文本片段只在实际复制时读取剪贴板</li></ul>`
	htmlDoc := "<meta charset=\"utf-8\">\n<style>\n  body { color: red; }\n  h3 { font-weight: 600; }\n</style>\n<div><ul><li><b>Faster sync.</b> Single pass parsing.</li><li>Close panels with Esc.</li></ul></div>"
	escaped := "&lt;p&gt;新增&lt;/p&gt;&lt;ul&gt;&lt;li&gt;支持导出&lt;/li&gt;&lt;/ul&gt;"

	tests := []struct {
		name string
		raw  string
		kind Kind
		want []string
		not  []string
	}{
		{"empty", " \n\t", KindEmpty, nil, nil},
		{"url", "https://www.drbuho.com/release-notes?client=app_sparkle", KindURL, nil, nil},
		{"bracketed url", "<https://example.com/notes>", KindURL, nil, nil},
		{"markdown", "## 更新\r\n\r\n- 修复了若干问题", KindMarkdown, []string{"## 更新", "- 修复了若干问题"}, []string{"\r"}},
		{"markdown with html block", "## 更新\n\n<details><summary>更多</summary>\n\n- 细节\n</details>", KindMarkdown, []string{"## 更新", "<details>"}, nil},
		{"plain text", "Save and reuse your favorite Camera Raw looks with presets.\nTabs and buttons stay put when you resize the window.", KindText, []string{"Tabs and buttons stay put"}, nil},
		{"html fragment", htmlFragment, KindHTML, []string{"**新增**", "- 「数据与权限」支持导出、合并恢复备忘", "- 文本片段只在实际复制时读取剪贴板", "**修复**"}, []string{"<p", "<ul", "<li", "style=", "margin:"}},
		{"html document", htmlDoc, KindHTML, []string{"- **Faster sync.** Single pass parsing.", "- Close panels with Esc."}, []string{"<style", "color: red", "<meta", "<div", "<b>"}},
		{"escaped html", escaped, KindHTML, []string{"新增", "- 支持导出"}, []string{"&lt;p", "<p>"}},
		{"inline html", "<b>New</b><br>Faster sync &amp; cleaner layout", KindHTML, []string{"**New**", "Faster sync & cleaner layout"}, []string{"<b>", "<br>"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind, body := Prepare(tt.raw)
			if kind != tt.kind {
				t.Fatalf("kind = %v, want %v (body %q)", kind, tt.kind, body)
			}
			for _, w := range tt.want {
				if !strings.Contains(body, w) {
					t.Errorf("body missing %q:\n%s", w, body)
				}
			}
			for _, n := range tt.not {
				if strings.Contains(body, n) {
					t.Errorf("body should not contain %q:\n%s", n, body)
				}
			}
		})
	}
}

func TestHTMLToMarkdownStructures(t *testing.T) {
	src := `<h2>Highlights</h2>
<p>Read <a href="https://example.com/docs">the docs</a> and <code>farrier check</code>.
Bad <a href="javascript:alert(1)">link</a> and <a href="mailto:hi@example.com">mail</a>.</p>
<ol><li>First<br>second line</li><li>Second <em>emph</em> and <s>old</s><ul><li>Nested item</li></ul></li></ol>
<blockquote><p>Quoted note</p></blockquote>
<pre><code class="language-go">package main
fmt.Println("hi")</code></pre>
<table><thead><tr><th>Name</th><th>Note</th></tr></thead><tbody><tr><td>A | B</td><td>ok</td></tr></tbody></table>
<details><summary>More</summary><p>Hidden body</p></details>
<hr>
<p><span style="font-weight:600">Inline bold</span> <kbd>Cmd</kbd> &amp; &lt;tag&gt;</p>`
	got := HTMLToMarkdown(src)
	for _, want := range []string{
		"## Highlights",
		"[the docs](https://example.com/docs)",
		"`farrier check`",
		"Bad link and [mail](mailto:hi@example.com).",
		"1. First\n   second line",
		"2. Second *emph* and ~~old~~",
		"  - Nested item",
		"> Quoted note",
		"```go\npackage main\nfmt.Println(\"hi\")\n```",
		"| Name | Note |",
		"| --- | --- |",
		`| A \| B | ok |`,
		"**More**",
		"Hidden body",
		"\n---",
		"**Inline bold** <kbd>Cmd</kbd> & &lt;tag&gt;",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "javascript:") {
		t.Errorf("unsafe javascript URL survived:\n%s", got)
	}
}

func TestHTMLToMarkdownDoesNotExecuteOrKeepStyles(t *testing.T) {
	src := `<style>.x{color:red}</style><script>alert(1)</script><meta charset="utf-8"><p>Hello&nbsp;world</p><!-- comment -->`
	got := HTMLToMarkdown(src)
	if got != "Hello world" {
		t.Fatalf("got %q, want %q", got, "Hello world")
	}
}

func TestCodeFencesAreNotClassifiedAsHTML(t *testing.T) {
	raw := "## Notes\n\n```html\n<p>example</p>\n```\n"
	kind, body := Prepare(raw)
	if kind != KindMarkdown {
		t.Fatalf("kind = %v, want Markdown (body %q)", kind, body)
	}
}
