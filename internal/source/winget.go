// SPDX-License-Identifier: GPL-3.0-or-later

package source

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gexiaosen/farrier/internal/model"
)

// WingetPackage is one row of `winget upgrade`.
type WingetPackage struct {
	Name             string
	ID               string
	InstalledVersion string
	AvailableVersion string
	Source           string
}

// WingetOptions configures QueryWingetUpgrades.
type WingetOptions struct {
	Command string // "winget" or a full path; "" disables the query
	Timeout time.Duration
}

const defaultWingetTimeout = 25 * time.Second

// QueryWingetUpgrades runs `winget upgrade` and parses the upgrade table.
// It is intentionally check-only: Farrier never asks winget to install
// anything.
func QueryWingetUpgrades(ctx context.Context, opts WingetOptions) ([]WingetPackage, error) {
	cmdPath := strings.TrimSpace(opts.Command)
	if cmdPath == "" {
		return nil, errors.New("winget is not available")
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultWingetTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	args := []string{"upgrade", "--include-unknown", "--disable-interactivity", "--accept-source-agreements"}
	cmd := exec.CommandContext(runCtx, cmdPath, args...)
	hideCommandWindow(cmd)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	text := out.String()
	if err != nil {
		if runCtx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("winget timed out after %s", timeout)
		}
		if looksLikeNoWingetUpdates(text) {
			return nil, nil
		}
		msg := firstWingetMessage(text)
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("winget: %s", msg)
	}
	if looksLikeNoWingetUpdates(text) {
		return nil, nil
	}
	return ParseWingetUpgradeTable(text), nil
}

func looksLikeNoWingetUpdates(out string) bool {
	lower := strings.ToLower(stripANSI(out))
	for _, needle := range []string{
		"no installed package found", "no applicable update found",
		"no update found", "no upgrades available", "no packages found",
		"未找到已安装的包", "没有可用的更新", "找不到已安装的包", "没有找到已安装的包",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func firstWingetMessage(out string) string {
	for _, line := range strings.Split(stripANSI(out), "\n") {
		line = strings.TrimSpace(strings.Trim(line, "-\r"))
		if line == "" || strings.HasPrefix(line, "\\") || strings.HasPrefix(line, "/") {
			continue
		}
		lower := strings.ToLower(line)
		if strings.Contains(lower, "error") || strings.Contains(lower, "失败") || strings.Contains(lower, "错误") {
			return line
		}
	}
	for _, line := range strings.Split(stripANSI(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

func stripANSI(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = ansiRE.ReplaceAllString(s, "")
	// Drop spinner/backspace noise and box-drawing progress bars.
	var b strings.Builder
	for _, r := range s {
		if r == '\x08' || r == '\u200b' || r == '\ufeff' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ParseWingetUpgradeTable parses the fixed-width table printed by
// `winget upgrade` / `winget list --upgrade-available`. Column boundaries
// come from the header line above the dashed separator, so localized
// headers and names containing spaces both work.
func ParseWingetUpgradeTable(out string) []WingetPackage {
	lines := strings.Split(stripANSI(out), "\n")
	if len(lines) == 0 {
		return nil
	}
	// Normalize trailing spaces but keep leading spaces/column alignment.
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	var starts []int
	var headerIdx = -1
	for i := 1; i < len(lines); i++ {
		if !isWingetSeparator(lines[i]) {
			continue
		}
		// The header is the closest non-empty line above the separator.
		for j := i - 1; j >= 0; j-- {
			if strings.TrimSpace(lines[j]) == "" {
				continue
			}
			starts = columnStarts(lines[j])
			if len(starts) >= 5 {
				headerIdx = i
			}
			break
		}
		if headerIdx >= 0 {
			break
		}
	}
	if headerIdx < 0 || len(starts) < 5 {
		return nil
	}
	// Winget's table has five columns; any extra header text is part of the
	// localized labels. Use the first five column starts.
	starts = append(starts[:5], -1) // -1 sentinel = to end of line
	var pkgs []WingetPackage
	for i := headerIdx + 1; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if isWingetSeparator(line) {
			continue
		}
		if isWingetSummaryLine(trimmed) {
			// Table rows follow the summary line in some winget versions
			// ("The following packages have an upgrade available:" etc.).
			continue
		}
		// Progress/status lines use box-drawing or leading spinner chars and
		// do not align with the table columns.
		get := func(col int) string {
			from := starts[col]
			to := -1
			if col+1 < len(starts) {
				to = starts[col+1]
			}
			return strings.TrimSpace(sliceByCells(line, from, to))
		}
		name, id, ver, avail, src := get(0), get(1), get(2), get(3), get(4)
		if id == "" || avail == "" || strings.ContainsAny(id, " \t") || strings.ContainsAny(avail, " \t") {
			continue
		}
		if ver != "" && strings.ContainsAny(ver, " \t") {
			continue
		}
		if name == "" || isStatusNoiseRow(name) {
			continue
		}
		pkgs = append(pkgs, WingetPackage{
			Name:             name,
			ID:               id,
			InstalledVersion: ver,
			AvailableVersion: avail,
			Source:           src,
		})
	}
	return pkgs
}

func isWingetSeparator(line string) bool {
	trimmed := strings.TrimSpace(line)
	if len(trimmed) < 3 {
		return false
	}
	dashes := 0
	for _, r := range trimmed {
		if r == '-' || r == '─' || r == '=' {
			dashes++
			continue
		}
		if r != ' ' && r != '\t' {
			return false
		}
	}
	return dashes >= 3
}

func columnStarts(header string) []int {
	var starts []int
	inWord := false
	cell := 0
	for _, r := range header {
		if r == ' ' || r == '\t' {
			inWord = false
			cell += runeCellWidth(r)
			continue
		}
		if !inWord {
			starts = append(starts, cell)
			inWord = true
		}
		cell += runeCellWidth(r)
	}
	return starts
}

// runeCellWidth approximates wcwidth for console table alignment: CJK and
// full-width characters occupy two terminal cells, combining marks zero.
func runeCellWidth(r rune) int {
	switch {
	case r == 0:
		return 0
	case r < 32 || (r >= 0x7f && r < 0xa0):
		return 0
	case r >= 0x300 && r <= 0x36f:
		return 0
	case r >= 0x1100 && r <= 0x115f,
		r >= 0x2e80 && r <= 0x303e,
		r >= 0x3041 && r <= 0x33ff,
		r >= 0x3400 && r <= 0x4dbf,
		r >= 0x4e00 && r <= 0x9fff,
		r >= 0xa000 && r <= 0xa4cf,
		r >= 0xac00 && r <= 0xd7a3,
		r >= 0xf900 && r <= 0xfaff,
		r >= 0xfe30 && r <= 0xfe4f,
		r >= 0xff00 && r <= 0xff60,
		r >= 0xffe0 && r <= 0xffe6,
		r >= 0x1f300 && r <= 0x1faff,
		r >= 0x20000 && r <= 0x3fffd:
		return 2
	}
	return 1
}

// sliceByCells returns the runes of line whose starting terminal cell falls
// in [from, to). A negative to means end of line.
func sliceByCells(line string, from, to int) string {
	if from < 0 {
		return ""
	}
	var b strings.Builder
	cell := 0
	for _, r := range line {
		w := runeCellWidth(r)
		if cell >= from && (to < 0 || cell < to) {
			b.WriteRune(r)
		}
		cell += w
		if to >= 0 && cell >= to {
			// A wide rune starting before the boundary and spilling into the
			// next column is not expected in valid table padding; stop once
			// the boundary has been reached.
			if cell >= to {
				break
			}
		}
	}
	return b.String()
}

func isWingetSummaryLine(s string) bool {
	lower := strings.ToLower(s)
	if looksLikeNoWingetUpdates(s) {
		return true
	}
	for _, needle := range []string{
		"upgrades available", "upgrade available", "packages have an upgrade",
		"explicit targeting", "following packages", "可升级", "有可用更新", "已安装",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	if strings.HasSuffix(s, ":") && utf8.RuneCountInString(s) < 100 {
		return true
	}
	return false
}

func isStatusNoiseRow(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return true
	}
	for _, prefix := range []string{"\\", "/", "-", "|", "╰", "╭", "│", "✓", "✔", "•"} {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	lower := strings.ToLower(trimmed)
	return strings.Contains(lower, "ms") && strings.Contains(lower, "ai")
}

// MatchWinget finds the winget upgrade row for an installed Windows app.
// Exact normalized names win; a truncated winget name (displayed with an
// ellipsis in a narrow terminal) or a parenthetical variant such as "(x64)"
// is accepted as a fallback. Installed version equality boosts ambiguous
// substring matches.
func MatchWinget(app model.InstalledApp, pkgs []WingetPackage) (WingetPackage, bool) {
	appName := normalizeWingetName(app.Name)
	if appName == "" {
		return WingetPackage{}, false
	}
	installed := strings.TrimSpace(app.ShortVersion)
	if installed == "" {
		installed = strings.TrimSpace(app.BuildVersion)
	}
	bestIdx := -1
	bestScore := 0
	for i, p := range pkgs {
		name := normalizeWingetName(p.Name)
		if name == "" {
			continue
		}
		score := 0
		switch {
		case name == appName:
			score = 100
		case isTruncated(p.Name) && strings.HasPrefix(appName, strings.TrimSuffix(name, "…")):
			score = 85
		case strings.Contains(appName, name) || strings.Contains(name, appName):
			shorter, longer := len(name), len(appName)
			if longer < shorter {
				shorter, longer = longer, shorter
			}
			if longer > 0 && float64(shorter)/float64(longer) >= 0.6 {
				score = 50 + int(30*float64(shorter)/float64(longer))
			}
		}
		if score == 0 {
			continue
		}
		if installed != "" && versionsLooseEqual(installed, p.InstalledVersion) {
			score += 25
		}
		if score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}
	if bestIdx < 0 || bestScore < 50 {
		return WingetPackage{}, false
	}
	return pkgs[bestIdx], true
}

func isTruncated(name string) bool {
	return strings.HasSuffix(strings.TrimSpace(name), "…") || strings.HasSuffix(strings.TrimSpace(name), "...")
}

var wingetNameStripRE = regexp.MustCompile(`(?i)\((?:x64|x86|arm64|user|machine|32-bit|64-bit|preview|beta)\)`)

func normalizeWingetName(s string) string {
	s = strings.TrimSpace(s)
	if isTruncated(s) {
		s = strings.TrimRight(s, "….")
	}
	s = wingetNameStripRE.ReplaceAllString(s, " ")
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || (r >= 0x4e00 && r <= 0x9fff) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func versionsLooseEqual(a, b string) bool {
	norm := func(v string) string {
		v = strings.TrimSpace(strings.TrimPrefix(v, "v"))
		v = strings.TrimSuffix(v, ".0")
		return strings.ToLower(v)
	}
	return norm(a) != "" && norm(a) == norm(b)
}
