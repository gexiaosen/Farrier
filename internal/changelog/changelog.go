// SPDX-License-Identifier: GPL-3.0-or-later

// Package changelog normalizes the release notes Farrier collects from
// different update feeds before the UI shows them.
//
// Feeds in the wild send release notes as Markdown (GitHub releases),
// HTML fragments or whole HTML documents (Sparkle appcast descriptions,
// Electron/HTML changelog generators), plain text, or just a URL to a
// release-notes page. Prepare tells those apart and turns HTML into
// GitHub-flavored Markdown so one renderer shows every kind consistently.
package changelog

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	xhtml "golang.org/x/net/html"
)

// Kind is the shape of a release-notes string.
type Kind int

const (
	// KindEmpty means there are no notes at all.
	KindEmpty Kind = iota
	// KindURL means the notes are just a link to a page.
	KindURL
	// KindMarkdown means Markdown or plain text with Markdown syntax.
	KindMarkdown
	// KindHTML means an HTML document or fragment; Body is Markdown.
	KindHTML
	// KindText means plain text without Markdown syntax.
	KindText
)

// Prepare classifies raw release notes and returns the text to render:
// Markdown for KindMarkdown/KindHTML, the URL for KindURL, plain text for
// KindText and "" for KindEmpty.
func Prepare(raw string) (Kind, string) {
	s := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
	s = normalizeNewlines(s)
	if s == "" {
		return KindEmpty, ""
	}
	if u, ok := singleURL(s); ok {
		return KindURL, u
	}
	if looksEscapedHTML(s) {
		if u := strings.TrimSpace(html.UnescapeString(s)); hasHTMLBlocks(u) {
			s = normalizeNewlines(u)
		}
	}
	if isPureHTML(s) {
		return KindHTML, HTMLToMarkdown(s)
	}
	if !looksMarkdown(s) && tagInlineRe.MatchString(withoutCode(s)) {
		// Inline-only HTML such as "<b>New</b><br>Fix" is still HTML; convert
		// it so plain-text rendering never shows the tags literally.
		return KindHTML, HTMLToMarkdown(s)
	}
	if looksMarkdown(s) {
		return KindMarkdown, s
	}
	return KindText, s
}

// HTMLToMarkdown converts an HTML document or fragment into Markdown.
func HTMLToMarkdown(src string) string {
	src = normalizeNewlines(src)
	doc, err := xhtml.Parse(strings.NewReader(src))
	if err != nil {
		return strings.TrimSpace(html.UnescapeString(stripTags(src)))
	}
	body := findBody(doc)
	if body == nil {
		body = doc
	}
	r := &renderer{}
	return strings.TrimSpace(r.container(body, nil))
}

var (
	tagBlockRe  = regexp.MustCompile(`(?i)</?(?:p|div|ul|ol|li|h[1-6]|meta|style|section|article|header|footer|table|thead|tbody|tfoot|tr|td|th|blockquote|details|summary|pre|html|head|body|hr|dl|dt|dd|figure|figcaption|center)\b[^>]*>`)
	tagStartRe  = regexp.MustCompile(`(?i)^<(?:!doctype|html|head|body|meta|style|p|div|ul|ol|h[1-6]|table|section|article|blockquote|pre|details|center)\b`)
	tagInlineRe = regexp.MustCompile(`(?i)</?(?:a|b|strong|i|em|br|span|font|code|kbd|mark|sub|sup|u|s|del|strike|img)\b[^>]*>`)
	mdLineRe    = regexp.MustCompile(`(?m)^(?:#{1,6}[ \t]+\S|[-*+][ \t]+\S|[0-9]+[.)][ \t]+\S|>[ \t]?\S|\|.*\|)`)
	mdAnyRe     = regexp.MustCompile("(?m)(?:^#{1,6}[ \\t]+\\S|^\\s*[-*+][ \\t]+\\S|^\\s*[0-9]+[.)][ \\t]+\\S|^\\s*```|^\\s*>|\\*\\*[^*\\n]+\\*\\*|`[^`\\n]+`|\\[[^\\]\\n]+\\]\\([^)\\s]+\\))")
	inlineCode  = regexp.MustCompile("`[^`\\n]*`")
	stripTagRe  = regexp.MustCompile(`(?s)<[^>]*>`)
)

// normalizeNewlines turns CRLF/CR into LF and strips trailing spaces on lines
// that carry no Markdown hard break.
func normalizeNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.TrimSpace(s)
}

// singleURL reports whether s is just one http(s) URL (optionally wrapped in
// Markdown autolink angle brackets).
func singleURL(s string) (string, bool) {
	candidate := strings.TrimSpace(s)
	if strings.HasPrefix(candidate, "<") && strings.HasSuffix(candidate, ">") {
		candidate = strings.TrimSpace(candidate[1 : len(candidate)-1])
	}
	if candidate == "" || strings.ContainsAny(candidate, " \t\n") {
		return "", false
	}
	u, err := url.Parse(candidate)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return "", false
	}
	return candidate, true
}

func looksEscapedHTML(s string) bool {
	return strings.Contains(strings.ToLower(s), "&lt;") && strings.Contains(strings.ToLower(s), "&gt;")
}

// withoutCode removes fenced and inline code before looking for HTML or
// Markdown syntax, so code samples inside notes do not classify the notes.
func withoutCode(s string) string {
	var b strings.Builder
	inFence := false
	fence := ""
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			mark := trimmed[:3]
			if !inFence {
				inFence, fence = true, mark
			} else if strings.HasPrefix(trimmed, fence) {
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return inlineCode.ReplaceAllString(b.String(), "")
}

func hasHTMLBlocks(s string) bool {
	return tagBlockRe.MatchString(withoutCode(s))
}

// isPureHTML reports whether the notes are an HTML document/fragment rather
// than Markdown that happens to embed an HTML block. Markdown notes with HTML
// blocks are left as Markdown: MyGo's markdown view hands those blocks to
// Options.HTML, which converts them separately.
func isPureHTML(s string) bool {
	t := strings.TrimSpace(s)
	lower := strings.ToLower(t)
	if !tagBlockRe.MatchString(withoutCode(t)) {
		return false
	}
	// A whole HTML document or an HTML fragment that starts with a block
	// tag, with no Markdown block syntax of its own.
	startsHTML := tagStartRe.MatchString(t) || strings.Contains(lower, "<meta") || strings.Contains(lower, "<style")
	if !startsHTML {
		return false
	}
	return !mdLineRe.MatchString(withoutCode(t))
}

func looksMarkdown(s string) bool {
	return mdAnyRe.MatchString(withoutCode(s))
}

// findBody returns the body element of a parsed HTML document.
func findBody(n *xhtml.Node) *xhtml.Node {
	if n.Type == xhtml.ElementNode && n.Data == "body" {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if b := findBody(c); b != nil {
			return b
		}
	}
	return nil
}

func stripTags(s string) string { return stripTagRe.ReplaceAllString(s, " ") }

// renderer turns an HTML node tree into Markdown.
type renderer struct{}

func attr(n *xhtml.Node, name string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, name) {
			return a.Val
		}
	}
	return ""
}

func isElement(n *xhtml.Node, names ...string) bool {
	if n.Type != xhtml.ElementNode {
		return false
	}
	for _, name := range names {
		if n.Data == name {
			return true
		}
	}
	return false
}

var skipTags = map[string]bool{
	"script": true, "style": true, "head": true, "meta": true, "link": true,
	"title": true, "base": true, "noscript": true, "template": true, "svg": true,
	"canvas": true, "iframe": true, "object": true, "embed": true, "video": true,
	"audio": true, "map": true, "area": true, "source": true, "track": true,
	"input": true, "button": true, "select": true, "textarea": true, "option": true,
	"optgroup": true, "progress": true, "meter": true,
}

func shouldSkip(n *xhtml.Node) bool {
	switch n.Type {
	case xhtml.CommentNode, xhtml.DoctypeNode:
		return true
	case xhtml.ElementNode:
		if skipTags[n.Data] {
			return true
		}
		style := strings.ToLower(attr(n, "style"))
		if strings.Contains(style, "display:none") || strings.Contains(style, "display: none") ||
			strings.Contains(style, "visibility:hidden") || strings.Contains(style, "visibility: hidden") {
			return true
		}
	}
	return false
}

var inlineTags = map[string]bool{
	"a": true, "abbr": true, "b": true, "bdi": true, "bdo": true, "big": true,
	"br": true, "cite": true, "code": true, "del": true, "dfn": true, "em": true,
	"font": true, "i": true, "ins": true, "kbd": true, "label": true, "mark": true,
	"q": true, "s": true, "samp": true, "small": true, "span": true, "strike": true,
	"strong": true, "sub": true, "sup": true, "time": true, "u": true, "var": true,
	"wbr": true,
}

var blockTags = map[string]bool{
	"address": true, "article": true, "aside": true, "blockquote": true, "body": true,
	"center": true, "dd": true, "details": true, "dialog": true, "dir": true, "div": true,
	"dl": true, "dt": true, "fieldset": true, "figcaption": true, "figure": true,
	"footer": true, "form": true, "h1": true, "h2": true, "h3": true, "h4": true,
	"h5": true, "h6": true, "header": true, "hgroup": true, "hr": true, "html": true,
	"li": true, "main": true, "menu": true, "nav": true, "ol": true, "p": true,
	"pre": true, "section": true, "summary": true, "table": true, "tbody": true,
	"td": true, "tfoot": true, "th": true, "thead": true, "tr": true, "ul": true,
}

func isBlock(n *xhtml.Node) bool {
	if n.Type != xhtml.ElementNode {
		return false
	}
	if blockTags[n.Data] {
		return true
	}
	if inlineTags[n.Data] || skipTags[n.Data] {
		return false
	}
	// Unknown/custom elements behave as blocks when they wrap block content.
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if isBlock(c) {
			return true
		}
	}
	return false
}

// container renders the children of n as Markdown blocks, skipping skip.
func (r *renderer) container(n, skip *xhtml.Node) string {
	var blocks []string
	var inline strings.Builder
	flush := func() {
		if s := finalizeInline(inline.String()); s != "" {
			blocks = append(blocks, s)
		}
		inline.Reset()
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c == skip || shouldSkip(c) {
			continue
		}
		if isBlock(c) {
			flush()
			if b := strings.TrimSpace(r.block(c)); b != "" {
				blocks = append(blocks, b)
			}
		} else {
			inline.WriteString(r.inline(c))
		}
	}
	flush()
	return strings.Join(blocks, "\n\n")
}

func (r *renderer) block(n *xhtml.Node) string {
	switch n.Data {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		level := int(n.Data[1] - '0')
		text := oneLine(r.inlineChildren(n))
		if text == "" {
			return ""
		}
		return strings.Repeat("#", level) + " " + text
	case "p":
		text := finalizeInline(r.inlineChildren(n))
		return styledBlock(n, text)
	case "div", "section", "article", "header", "footer", "main", "aside", "center",
		"address", "nav", "fieldset", "form", "hgroup", "dialog", "dir", "menu":
		return styledBlock(n, strings.TrimSpace(r.container(n, nil)))
	case "blockquote":
		inner := strings.TrimSpace(r.container(n, nil))
		if inner == "" {
			return ""
		}
		lines := strings.Split(inner, "\n")
		for i, line := range lines {
			if line == "" {
				lines[i] = ">"
			} else {
				lines[i] = "> " + line
			}
		}
		return strings.Join(lines, "\n")
	case "ul":
		return r.list(n, false, 0)
	case "ol":
		return r.list(n, true, 0)
	case "li":
		return r.listItem(n, "- ", 0)
	case "pre":
		return r.codeBlock(n)
	case "hr":
		return "---"
	case "details":
		return r.details(n)
	case "summary":
		text := oneLine(r.inlineChildren(n))
		if text == "" {
			return ""
		}
		return "**" + text + "**"
	case "table":
		return r.table(n)
	case "dl":
		return r.definitionList(n)
	case "dt":
		text := oneLine(r.inlineChildren(n))
		if text == "" {
			return ""
		}
		return "**" + text + "**"
	case "dd", "figcaption", "caption":
		text := strings.TrimSpace(r.container(n, nil))
		if n.Data == "figcaption" && text != "" {
			if strings.HasPrefix(text, "[") && strings.Contains(text, "](") {
				return text
			}
			return "*" + text + "*"
		}
		return text
	case "figure":
		return strings.TrimSpace(r.container(n, nil))
	case "tr", "td", "th", "tbody", "thead", "tfoot":
		return strings.TrimSpace(r.container(n, nil))
	default:
		return strings.TrimSpace(r.container(n, nil))
	}
}

func (r *renderer) inline(n *xhtml.Node) string {
	switch n.Type {
	case xhtml.TextNode:
		return normalizeText(n.Data)
	case xhtml.ElementNode:
		switch n.Data {
		case "br":
			return "\n"
		case "b", "strong":
			return wrapInline("**", r.inlineChildren(n))
		case "i", "em":
			return wrapInline("*", r.inlineChildren(n))
		case "s", "del", "strike":
			return wrapInline("~~", r.inlineChildren(n))
		case "code":
			return inlineCodeSpan(rawText(n))
		case "a":
			inner := strings.TrimSpace(r.inlineChildren(n))
			href := safeURL(attr(n, "href"))
			if href == "" {
				return inner
			}
			if inner == "" {
				inner = href
			}
			// An anchor around just an image already is a link to the image;
			// keep the image link rather than nesting two links.
			if strings.HasPrefix(inner, "[") && strings.Contains(inner, "](") && strings.HasSuffix(inner, ")") && len(n.Attr) > 0 && onlyImageChild(n) {
				return inner
			}
			return "[" + strings.ReplaceAll(inner, "]", `\]`) + "](" + linkDest(href) + ")"
		case "img":
			alt := strings.TrimSpace(attr(n, "alt"))
			if alt == "" {
				alt = strings.TrimSpace(attr(n, "title"))
			}
			if alt == "" {
				alt = "图片"
			}
			src := safeURL(attr(n, "src"))
			if src == "" {
				return normalizeText(alt)
			}
			return "[" + strings.ReplaceAll(alt, "]", `\]`) + "](" + linkDest(src) + ")"
		case "u", "mark", "kbd", "sub", "sup":
			inner := r.inlineChildren(n)
			if strings.TrimSpace(inner) == "" {
				return ""
			}
			return "<" + n.Data + ">" + inner + "</" + n.Data + ">"
		}
		inner := r.inlineChildren(n)
		return applyInlineStyle(n, inner)
	default:
		return ""
	}
}

func (r *renderer) inlineChildren(n *xhtml.Node) string {
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if shouldSkip(c) {
			continue
		}
		b.WriteString(r.inline(c))
	}
	return b.String()
}

func onlyImageChild(n *xhtml.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == xhtml.TextNode && strings.TrimSpace(c.Data) == "" {
			continue
		}
		return c.Type == xhtml.ElementNode && c.Data == "img"
	}
	return false
}

// normalizeText collapses HTML whitespace to single spaces while keeping a
// boundary space next to inline tags (e.g. "see <b>this</b>").
func normalizeText(raw string) string {
	if raw == "" {
		return ""
	}
	var b strings.Builder
	pendingSpace := false
	emitted := false
	for _, r := range raw {
		if r == '\u00a0' {
			r = ' '
		}
		if unicode.IsSpace(r) {
			pendingSpace = true
			continue
		}
		if pendingSpace {
			b.WriteByte(' ')
			pendingSpace = false
		}
		emitted = true
		switch r {
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		default:
			b.WriteRune(r)
		}
	}
	if pendingSpace && (emitted || b.Len() == 0) {
		b.WriteByte(' ')
	}
	return b.String()
}

// finalizeInline cleans whitespace around <br> newlines and outside the
// whole inline run.
func finalizeInline(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			if len(out) == 0 || out[len(out)-1] == "" {
				continue
			}
		}
		out = append(out, line)
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

func oneLine(s string) string {
	lines := strings.Split(finalizeInline(s), "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.Join(lines, " ")
}

func wrapInline(mark, inner string) string {
	text := strings.TrimSpace(inner)
	if text == "" {
		return ""
	}
	if strings.HasPrefix(text, mark) && strings.HasSuffix(text, mark) && len(text) >= 2*len(mark) {
		return text
	}
	// Keep surrounding boundary spaces outside the markers.
	left := strings.HasPrefix(inner, " ")
	right := strings.HasSuffix(inner, " ")
	res := mark + text + mark
	if left {
		res = " " + res
	}
	if right {
		res += " "
	}
	return res
}

func styledBlock(n *xhtml.Node, text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if strings.Contains(text, "\n") || strings.HasPrefix(text, "#") || strings.HasPrefix(text, "- ") {
		return text
	}
	return applyInlineStyle(n, text)
}

var (
	fontWeightRe = regexp.MustCompile(`(?i)font-weight\s*:\s*([a-z]+|[0-9]+)`)
	fontStyleRe  = regexp.MustCompile(`(?i)font-style\s*:\s*([a-z]+)`)
	textDecRe    = regexp.MustCompile(`(?i)text-decoration(?:-line)?\s*:\s*([^;]+)`)
)

func applyInlineStyle(n *xhtml.Node, text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	style := attr(n, "style")
	if textDecRe.MatchString(style) {
		if m := textDecRe.FindStringSubmatch(style); len(m) == 2 && strings.Contains(strings.ToLower(m[1]), "line-through") {
			text = wrapInline("~~", text)
		}
	}
	if m := fontStyleRe.FindStringSubmatch(style); len(m) == 2 {
		switch strings.ToLower(m[1]) {
		case "italic", "oblique":
			text = wrapInline("*", text)
		}
	}
	if m := fontWeightRe.FindStringSubmatch(style); len(m) == 2 {
		v := strings.ToLower(m[1])
		bold := v == "bold" || v == "bolder"
		if num, err := strconv.Atoi(v); err == nil && num >= 500 {
			bold = true
		}
		if bold {
			text = wrapInline("**", text)
		}
	}
	return text
}

// list renders ul/ol children.
func (r *renderer) list(n *xhtml.Node, ordered bool, depth int) string {
	var items []string
	idx := 0
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if shouldSkip(c) {
			continue
		}
		if c.Type == xhtml.TextNode {
			if t := strings.TrimSpace(c.Data); t != "" {
				items = append(items, indent(depth)+t)
			}
			continue
		}
		if isElement(c, "li") {
			idx++
			prefix := "- "
			if ordered {
				prefix = fmt.Sprintf("%d. ", idx)
			}
			items = append(items, r.listItem(c, prefix, depth))
		} else if isBlock(c) {
			if b := strings.TrimSpace(r.block(c)); b != "" {
				items = append(items, b)
			}
		}
	}
	return strings.Join(items, "\n")
}

func (r *renderer) listItem(li *xhtml.Node, prefix string, depth int) string {
	var inline strings.Builder
	var blocks []string
	var nested []string
	flush := func() {
		if t := finalizeInline(inline.String()); t != "" {
			blocks = append(blocks, t)
		}
		inline.Reset()
	}
	for c := li.FirstChild; c != nil; c = c.NextSibling {
		if shouldSkip(c) {
			continue
		}
		if isElement(c, "ul", "ol") {
			flush()
			nested = append(nested, r.list(c, c.Data == "ol", depth+1))
		} else if isBlock(c) {
			flush()
			if t := strings.TrimSpace(r.block(c)); t != "" {
				blocks = append(blocks, oneLine(t))
			}
		} else {
			inline.WriteString(r.inline(c))
		}
	}
	flush()
	text := strings.Join(blocks, " ")
	ind := indent(depth)
	cont := ind + strings.Repeat(" ", len(prefix))
	if text == "" {
		if len(nested) == 0 {
			return strings.TrimRight(ind+prefix, " ")
		}
		text = ""
	}
	text = strings.ReplaceAll(text, "\n", "\n"+cont)
	line := ind + prefix + text
	if len(nested) > 0 {
		line += "\n" + strings.Join(nested, "\n")
	}
	return line
}

func indent(depth int) string { return strings.Repeat("  ", depth) }

// codeBlock renders <pre> (and inner <code>) as a fenced block.
func (r *renderer) codeBlock(n *xhtml.Node) string {
	text := strings.Trim(rawText(n), "\n")
	if strings.TrimSpace(text) == "" {
		return ""
	}
	lang := codeLanguage(n)
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if isElement(c, "code") {
			if l := codeLanguage(c); l != "" {
				lang = l
			}
		}
	}
	fenceLen := 3
	if m := maxBacktickRun(text); m >= fenceLen {
		fenceLen = m + 1
	}
	fence := strings.Repeat("`", fenceLen)
	return fence + lang + "\n" + text + "\n" + fence
}

var langRe = regexp.MustCompile(`(?i)(?:^|\s)(?:language|lang)-([a-z0-9_+.-]+)`)

func codeLanguage(n *xhtml.Node) string {
	if m := langRe.FindStringSubmatch(attr(n, "class")); len(m) == 2 {
		return strings.ToLower(m[1])
	}
	return ""
}

func maxBacktickRun(s string) int {
	max, run := 0, 0
	for _, r := range s {
		if r == '`' {
			run++
			if run > max {
				max = run
			}
		} else {
			run = 0
		}
	}
	return max
}

func inlineCodeSpan(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return ""
	}
	fence := strings.Repeat("`", maxBacktickRun(text)+1)
	if strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") || (strings.HasPrefix(text, " ") && strings.HasSuffix(text, " ")) {
		return fence + " " + text + " " + fence
	}
	return fence + text + fence
}

func rawText(n *xhtml.Node) string {
	var b strings.Builder
	var walk func(*xhtml.Node)
	walk = func(x *xhtml.Node) {
		switch x.Type {
		case xhtml.TextNode:
			b.WriteString(x.Data)
		case xhtml.ElementNode:
			if x.Data == "br" {
				b.WriteByte('\n')
				return
			}
			if skipTags[x.Data] {
				return
			}
			for c := x.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
	}
	walk(n)
	return b.String()
}

func (r *renderer) details(n *xhtml.Node) string {
	var summary *xhtml.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if isElement(c, "summary") {
			summary = c
			break
		}
	}
	var parts []string
	if summary != nil {
		if text := oneLine(r.inlineChildren(summary)); text != "" {
			parts = append(parts, "**"+text+"**")
		}
	}
	if body := strings.TrimSpace(r.container(n, summary)); body != "" {
		parts = append(parts, body)
	}
	return strings.Join(parts, "\n\n")
}

func (r *renderer) definitionList(n *xhtml.Node) string {
	var parts []string
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if shouldSkip(c) {
			continue
		}
		if isElement(c, "dt") {
			if t := oneLine(r.inlineChildren(c)); t != "" {
				parts = append(parts, "**"+t+"**")
			}
		} else if isElement(c, "dd") {
			if t := strings.TrimSpace(r.container(c, nil)); t != "" {
				parts = append(parts, t)
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

func (r *renderer) table(n *xhtml.Node) string {
	var rows [][]string
	var walk func(*xhtml.Node)
	walk = func(x *xhtml.Node) {
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			if shouldSkip(c) {
				continue
			}
			if isElement(c, "tr") {
				var cells []string
				for cell := c.FirstChild; cell != nil; cell = cell.NextSibling {
					if !isElement(cell, "td", "th") {
						continue
					}
					text := oneLine(r.container(cell, nil))
					text = strings.ReplaceAll(text, "|", `\|`)
					cells = append(cells, text)
				}
				if len(cells) > 0 {
					rows = append(rows, cells)
				}
				continue
			}
			if isElement(c, "table") {
				continue // nested tables flatten into their own cells below rarely
			}
			walk(c)
		}
	}
	walk(n)
	if len(rows) == 0 {
		return ""
	}
	cols := 0
	for _, row := range rows {
		if len(row) > cols {
			cols = len(row)
		}
	}
	pad := func(row []string) []string {
		out := make([]string, cols)
		copy(out, row)
		return out
	}
	var b strings.Builder
	header := pad(rows[0])
	b.WriteString("| " + strings.Join(header, " | ") + " |\n")
	sep := make([]string, cols)
	for i := range sep {
		sep[i] = "---"
	}
	b.WriteString("| " + strings.Join(sep, " | ") + " |")
	// rows[0] is always used as the Markdown header; the remaining rows
	// are the body.
	for _, row := range rows[1:] {
		b.WriteString("\n| " + strings.Join(pad(row), " | ") + " |")
	}
	return b.String()
}

func safeURL(raw string) string {
	s := strings.TrimSpace(html.UnescapeString(raw))
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return ""
	}
	if strings.HasPrefix(s, "//") {
		s = "https:" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "mailto":
		return s
	}
	return ""
}

func linkDest(dest string) string {
	if strings.ContainsAny(dest, "()<>") {
		return "<" + dest + ">"
	}
	return dest
}
