// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"net/url"
	"path"
	"runtime"
	"strings"

	"github.com/gexiaosen/farrier/internal/issue"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/store"
)

// issueEnv returns the non-identifying environment fields included in a
// feedback draft. The version is empty in headless tests/dev builds and the
// issue package prints "dev" for it.
func (a *app) issueEnv() (version, goos, goarch string) {
	return a.version, runtime.GOOS, runtime.GOARCH
}

// openIssueDraft opens a prefilled GitHub new-issue page in the system
// browser. Farrier never submits anything itself: the user reviews and edits
// the form on GitHub and chooses whether to create the issue.
func (a *app) openIssueDraft(d issue.Draft) {
	if a.ctx == nil {
		return
	}
	if d.CopyBody {
		a.ctx.WriteClipboard(d.Body)
		a.ctx.OpenURL(d.URL)
		a.ctx.Toast("反馈正文已复制，请在 GitHub 页面粘贴后提交")
		return
	}
	a.ctx.OpenURL(d.URL)
	a.ctx.Toast("已在浏览器打开 GitHub 反馈页，确认内容后点 Create issue 提交")
}

// reportUpgradeFailure opens a feedback draft for the currently failed
// upgrade of id, prefilled with that attempt's context.
func (a *app) reportUpgradeFailure(id string) {
	act := a.actFor(id)
	if act.Stage != "failed" {
		return
	}
	raw := act.RawErr
	if raw == "" {
		raw = act.Err
	}
	if raw == "" {
		return
	}
	r, _ := a.peekRow(id)
	name := r.Name
	if name == "" {
		name = a.appName(id)
	}
	ver, goos, goarch := a.issueEnv()
	a.openIssueDraft(issue.FailureDraft(issue.Report{
		AppName:        name,
		BundleID:       id,
		From:           r.Installed,
		To:             r.Latest,
		Source:         r.Source,
		Format:         packageFormat(r),
		Stage:          issue.StageForError(raw),
		Message:        friendlyError(raw),
		Detail:         raw,
		FarrierVersion: ver,
		OS:             goos,
		Arch:           goarch,
	}))
}

// reportHistoryFailure opens a feedback draft for one recorded failed
// attempt. Only the fields the history table stores are sent; source and
// package format are not recorded per attempt, so they are left out rather
// than guessed from the app's current state.
func (a *app) reportHistoryFailure(h store.HistoryEntry) {
	if h.Error == "" {
		return
	}
	ver, goos, goarch := a.issueEnv()
	a.openIssueDraft(issue.FailureDraft(issue.Report{
		AppName:        a.appName(h.BundleID),
		BundleID:       h.BundleID,
		From:           h.From,
		To:             h.To,
		Stage:          issue.StageForError(h.Error),
		Message:        friendlyError(h.Error),
		Detail:         h.Error,
		FarrierVersion: ver,
		OS:             goos,
		Arch:           goarch,
	}))
}

// reportGeneralIssue opens the generic feedback template with only
// Farrier's version and OS/architecture.
func (a *app) reportGeneralIssue() {
	ver, goos, goarch := a.issueEnv()
	a.openIssueDraft(issue.GeneralDraft(ver, goos, goarch))
}

// packageFormat names the update package format without ever including the
// download URL. It prefers the installed format/installer kind and falls
// back to a whitelisted extension from the stored asset URL.
func packageFormat(r row) string {
	switch strings.ToLower(r.Format) {
	case model.FormatAppImage:
		return "AppImage"
	case model.FormatExe:
		return "EXE"
	case model.FormatWin32:
		switch strings.ToLower(r.InstallKind) {
		case model.InstallKindMSI:
			return "MSI"
		case model.InstallKindNSIS:
			return "NSIS"
		case model.InstallKindInno:
			return "Inno Setup"
		}
	}
	if u, err := url.Parse(strings.TrimSpace(r.LatestURL)); err == nil {
		switch strings.ToLower(path.Ext(u.Path)) {
		case ".dmg":
			return "DMG"
		case ".zip":
			return "ZIP"
		case ".pkg":
			return "PKG"
		case ".msi":
			return "MSI"
		case ".exe":
			return "EXE"
		case ".appimage":
			return "AppImage"
		}
	}
	return ""
}
