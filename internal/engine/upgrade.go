// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gexiaosen/farrier/internal/check"
	"github.com/gexiaosen/farrier/internal/download"
	"github.com/gexiaosen/farrier/internal/install"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/scan"
	"github.com/gexiaosen/farrier/internal/update"
	"github.com/gexiaosen/farrier/internal/verify"
)

// ErrPaused is the context cancellation cause used to pause an upgrade while
// it is downloading. The partial download is kept for a later resume.
var ErrPaused = download.ErrPaused

// Seams for tests: keep the real preparation, helper lookup, verification
// retry and installer unless a test swaps them out.
var (
	upgradePrepare    = update.Prepare
	upgradeFindHelper = install.FindHelper
	upgradeReverify   = func(p *update.Prepared, installed model.InstalledApp, osVersion string, allow bool) *verify.Report {
		return p.Reverify(installed, osVersion, allow)
	}
	upgradeInstall = install.Run
)

// pendingUpgrade is an unpacked update retained after an ad-hoc identity
// refusal. Only the explicit "continue anyway" retry may reuse it.
type pendingUpgrade struct {
	prepared *update.Prepared
	from, to string
}

func (e *Engine) putPending(bundleID string, p *pendingUpgrade) {
	e.pendingMu.Lock()
	if e.pending == nil {
		e.pending = map[string]*pendingUpgrade{}
	}
	old := e.pending[bundleID]
	e.pending[bundleID] = p
	e.pendingMu.Unlock()
	if old != nil && old.prepared != p.prepared {
		old.prepared.Cleanup()
	}
}

func (e *Engine) takePending(bundleID string) *pendingUpgrade {
	e.pendingMu.Lock()
	defer e.pendingMu.Unlock()
	p := e.pending[bundleID]
	delete(e.pending, bundleID)
	return p
}

func (e *Engine) discardPending(bundleID string) {
	if p := e.takePending(bundleID); p != nil {
		p.prepared.Cleanup()
	}
}

func (e *Engine) discardAllPending() {
	e.pendingMu.Lock()
	pending := e.pending
	e.pending = nil
	e.pendingMu.Unlock()
	for _, p := range pending {
		p.prepared.Cleanup()
	}
}

// Stage names a step of Upgrade reported through Options.Progress.
type Stage string

const (
	// StageUpToDate: the app is already the newest version.
	StageUpToDate Stage = "up_to_date"
	// StageSkipped: the pending update was skipped by the user.
	StageSkipped Stage = "skipped"
	// StageDownload: the candidate was chosen and is downloading; Done and
	// Total are bytes, Total is 0 when unknown. The first report carries
	// Message with the download URL.
	StageDownload Stage = "download"
	// StageVerified: downloaded, unpacked and every check passed; Prepared
	// holds the report.
	StageVerified Stage = "verified"
	// StageInstalling: the helper is taking over; PID is the running app's
	// process id when it had to be waited for.
	StageInstalling Stage = "installing"
	// StageDone: the app was replaced; Job holds the helper's result.
	StageDone Stage = "done"
	// StageFailed: nothing ran (no update source, no helper, bad options).
	StageFailed Stage = "failed"
	// StageCheckFailed: asking the update source failed.
	StageCheckFailed Stage = "check_failed"
	// StagePrepareFailed: download, unpack or verification failed; Prepared
	// is set when a download happened.
	StagePrepareFailed Stage = "prepare_failed"
	// StageInstallFailed: the swap failed or was rolled back; Job is set
	// when the helper reported one.
	StageInstallFailed Stage = "install_failed"
	// StagePaused: the download was paused by the user; the partial file is
	// kept so a later Upgrade call resumes it.
	StagePaused Stage = "paused"
	// StageCanceled: the user cancelled the upgrade before installation
	// started; nothing was changed and cached files were removed.
	StageCanceled Stage = "canceled"
	// StageHandoff: the app is updated by an external manager (Mac App Store)
	// and Farrier only reports where to continue.
	StageHandoff Stage = "handoff"
)

// Progress is one report of an upgrade in flight.
type Progress struct {
	Stage    Stage
	From     string
	To       string
	Message  string // download URL on StageDownload
	Done     int64  // bytes downloaded (StageDownload)
	Total    int64  // bytes total, 0 when unknown (StageDownload)
	PID      int    // running app's pid (StageInstalling), 0 when not running
	Prepared *update.Prepared
	Job      *model.JobResult
	Error    string
}

// UpgradeOptions controls Upgrade.
type UpgradeOptions struct {
	Relaunch bool
	// Wait is how long the helper waits for a running app to quit before
	// giving up. It is used as given: zero means do not wait.
	Wait time.Duration
	// Progress, when set, is called in order as the upgrade advances. It is
	// called from the goroutine running Upgrade; a UI marshals to its main
	// thread.
	Progress func(Progress)

	// AllowUnverifiedIdentity lets an ad-hoc app without a verifiable
	// source signature install after the user explicitly confirmed it. All
	// other verification failures stay fatal.
	AllowUnverifiedIdentity bool

	// KeepBackups keeps the previous version backup after a successful
	// install. By default the backup is deleted once the new version is in
	// place so old copies do not pile up; a failed/rolled-back install
	// always keeps whatever the helper left for recovery.
	KeepBackups bool

	// OnHelperStarted runs after farrier-helper has started with the job
	// and is waiting for the target app to exit. Farrier's self-update uses
	// it to quit the running app right before the helper replaces it.
	OnHelperStarted func()
}

// UpgradeResult is what Upgrade did (or refused to do) for one app.
type UpgradeResult struct {
	BundleID   string           `json:"bundle_id"`
	Name       string           `json:"name,omitempty"`
	UpToDate   bool             `json:"up_to_date,omitempty"`
	Skipped    bool             `json:"skipped,omitempty"`
	From       string           `json:"from,omitempty"`
	To         string           `json:"to,omitempty"`
	Checks     *verify.Report   `json:"checks,omitempty"`
	Job        *model.JobResult `json:"job,omitempty"`
	HandoffURL string           `json:"handoff_url,omitempty"`
	Error      string           `json:"error,omitempty"`
}

// Upgrade checks the app for updates, downloads and verifies the newest
// version, hands it to farrier-helper and records the outcome in the store
// and the history. It returns an error whenever the app was not upgraded;
// errors.Is(err, ErrSkipped) tells a skipped update apart.
func (e *Engine) Upgrade(ctx context.Context, app model.InstalledApp, opts UpgradeOptions) (UpgradeResult, error) {
	// Take the app as the store knows it now: the caller's copy may hold a
	// stale version or a skip recorded since it was read.
	if current, err := e.Store.Apps(); err == nil {
		for _, a := range current {
			if a.BundleID == app.BundleID {
				app = a
				break
			}
		}
	}
	out := UpgradeResult{BundleID: app.BundleID, Name: app.Name}
	emit := func(p Progress) {
		if opts.Progress != nil {
			opts.Progress(p)
		}
	}
	// A normal upgrade attempt supersedes any retained ad-hoc preparation
	// for the same app. An explicit "continue anyway" attempt reuses it so
	// the user does not have to download the update a second time.
	if !opts.AllowUnverifiedIdentity {
		e.discardPending(app.BundleID)
	} else if pend := e.takePending(app.BundleID); pend != nil {
		reusable := displayVersion(app) == pend.from && pend.prepared != nil
		if reusable {
			// macOS staging is a .app directory; Linux AppImage and Windows
			// EXE staging are single regular files. Both are reusable if
			// still present.
			if st, err := os.Stat(pend.prepared.StagedPath); err != nil || !(st.IsDir() || st.Mode().IsRegular()) {
				reusable = false
			}
		}
		if reusable {
			report := upgradeReverify(pend.prepared, app, e.OSVersion, true)
			if report != nil && report.OK {
				helper, herr := upgradeFindHelper()
				if herr != nil {
					pend.prepared.Cleanup()
					out.Error = herr.Error()
					emit(Progress{Stage: StageFailed, From: pend.from, To: pend.to, Error: herr.Error()})
					return out, herr
				}
				out.From, out.To = pend.from, pend.to
				return e.installPrepared(ctx, app, pend.prepared, helper, opts, out, emit)
			}
			// The retained staging copy exists but no longer passes the
			// verification chain. Report it rather than silently downloading
			// again behind the user's back.
			pend.prepared.Cleanup()
			msg := "verification failed: unknown failure"
			if report != nil && !report.OK {
				msg = "verification failed: " + failedChecks(report)
			}
			out.Checks = report
			out.Error = msg
			emit(Progress{Stage: StagePrepareFailed, From: pend.from, To: pend.to, Prepared: pend.prepared, Error: msg})
			return out, fmt.Errorf("%s", msg)
		}
		pend.prepared.Cleanup()
	}
	if stage, cause, ok := upgradeInterrupted(ctx); ok {
		emit(Progress{Stage: stage})
		return out, cause
	}
	gh, sourceClient, downloadClient := e.sourceSnapshot()
	checkOpts, err := e.checkOptions(gh, sourceClient)
	if err != nil {
		out.Error = err.Error()
		emit(Progress{Stage: StageFailed, Error: err.Error()})
		return out, err
	}
	now := e.now()
	var results []check.Result
	if res, rec, ok := e.cachedCheck(app, now); ok {
		if err := e.Store.SaveCheckSuccess(app.BundleID, appVersionKey(app), rec.LatestVersion,
			model.SourceKind(rec.Source), res.Candidate, time.Unix(rec.CheckedAt, 0)); err != nil {
			out.Error = err.Error()
			emit(Progress{Stage: StageFailed, Error: err.Error()})
			return out, err
		}
		results = []check.Result{res}
	} else {
		results = check.Run(ctx, []model.InstalledApp{app}, checkOpts)
		if stage, cause, ok := upgradeInterrupted(ctx); ok {
			emit(Progress{Stage: stage})
			return out, cause
		}
		if len(results) > 0 {
			if results[0].Status == check.StatusError {
				_ = e.Store.SaveCheckError(results[0].App.BundleID, results[0].Source, results[0].Error, now)
			} else {
				_ = e.saveCheckSuccess(results[0], now)
			}
		}
	}
	if len(results) == 0 {
		err := fmt.Errorf("%s has no update source", app.Name)
		out.Error = err.Error()
		emit(Progress{Stage: StageFailed, Error: err.Error()})
		return out, err
	}
	res := results[0]

	switch res.Status {
	case check.StatusError:
		out.Error = res.Error
		emit(Progress{Stage: StageCheckFailed, Error: res.Error})
		return out, fmt.Errorf("check %s: %s", app.Name, res.Error)
	case check.StatusUpToDate:
		out.UpToDate = true
		emit(Progress{Stage: StageUpToDate})
		return out, nil
	case check.StatusSkipped:
		out.Skipped = true
		out.To = res.Latest
		err := fmt.Errorf("%s %s is skipped (run `farrier skip %s --clear` to allow upgrading): %w", app.Name, res.Latest, app.Name, ErrSkipped)
		out.Error = err.Error()
		emit(Progress{Stage: StageSkipped, To: res.Latest, Error: err.Error()})
		return out, err
	}

	cand := *res.Candidate
	from, to := displayVersion(app), candidateVersion(cand)
	out.From, out.To = from, to

	// The Mac App Store owns both the download and the installation. Farrier
	// only reports the available version and hands the user to the store.
	if cand.Source == model.SourceAppStore {
		out.HandoffURL = cand.DownloadURL
		out.Error = fmt.Sprintf("%s 由 App Store 更新，请在 App Store 中完成", app.Name)
		emit(Progress{Stage: StageHandoff, From: from, To: to, Message: cand.DownloadURL, Error: out.Error})
		return out, fmt.Errorf("%s: %w", out.Error, ErrHandoff)
	}
	// winget is check-only by design: Farrier copies/prints the upgrade
	// command and never downloads or runs installers through winget.
	if cand.Source == model.SourceWinget {
		cmd := wingetCommandForCandidate(cand)
		out.HandoffURL = cand.DownloadURL
		out.Error = fmt.Sprintf("%s 由 winget 检查到更新，请在终端运行：%s", app.Name, cmd)
		emit(Progress{Stage: StageHandoff, From: from, To: to, Message: cmd, Error: out.Error})
		return out, fmt.Errorf("%s: %w", out.Error, ErrHandoff)
	}
	// Windows installers other than MSI/NSIS (Inno, vendor bootstrappers,
	// unknown setup wrappers) are checked but not installed automatically.
	if app.Format == model.FormatWin32 && app.InstallKind != model.InstallKindMSI && app.InstallKind != model.InstallKindNSIS {
		out.HandoffURL = cand.DownloadURL
		if strings.HasPrefix(strings.TrimSpace(cand.DownloadURL), "http") {
			out.Error = fmt.Sprintf("%s 是 Windows 安装程序，暂不支持自动安装，请前往下载页手动更新", app.Name)
		} else {
			out.Error = fmt.Sprintf("%s 暂不支持自动安装，请手动更新", app.Name)
		}
		emit(Progress{Stage: StageHandoff, From: from, To: to, Message: cand.DownloadURL, Error: out.Error})
		return out, fmt.Errorf("%s: %w", out.Error, ErrHandoff)
	}

	// Fail before downloading anything when there is no helper to run.
	helper, err := upgradeFindHelper()
	if err != nil {
		out.Error = err.Error()
		emit(Progress{Stage: StageFailed, From: from, To: to, Error: err.Error()})
		return out, err
	}

	emit(Progress{Stage: StageDownload, From: from, To: to, Message: cand.DownloadURL, Total: cand.Size})
	dlOpts := download.Options{Connections: e.Settings().DownloadThreads()}
	if opts.Progress != nil {
		dlOpts.Progress = func(done, total int64) {
			emit(Progress{Stage: StageDownload, From: from, To: to, Message: cand.DownloadURL, Done: done, Total: total})
		}
	}
	prepared, perr := upgradePrepare(ctx, app, cand, update.Options{
		Dir:       e.cacheRoot(),
		OSVersion: e.OSVersion,
		Client:    downloadClient,
		Download:  dlOpts,

		AllowUnverifiedIdentity: opts.AllowUnverifiedIdentity,
	})
	if perr != nil {
		if errors.Is(perr, ErrPaused) {
			// Paused during download: keep the .part file so the next
			// Upgrade call can continue with a Range request.
			emit(Progress{Stage: StagePaused, From: from, To: to})
			return out, fmt.Errorf("%w", ErrPaused)
		}
		if stage, cause, ok := upgradeInterrupted(ctx); ok {
			if prepared != nil {
				prepared.Cleanup()
			} else {
				// Download cancelled before Prepare built a Prepared value.
				cleanupDownloadDir(e.cacheRoot(), app.BundleID, cand.Version)
			}
			emit(Progress{Stage: stage, From: from, To: to})
			return out, cause
		}
		msg := perr.Error()
		var report *verify.Report
		if prepared != nil {
			report = prepared.Report
		}
		if report != nil && !report.OK {
			msg = "verification failed: " + failedChecks(report)
		}
		// An ad-hoc identity refusal is the one failure the user may
		// explicitly override. Keep the already unpacked update on disk so
		// "继续安装…" installs it directly instead of downloading it again.
		if prepared != nil && report != nil && report.AdHocIdentityRefusal() {
			e.putPending(app.BundleID, &pendingUpgrade{prepared: prepared, from: from, to: to})
		} else if prepared != nil {
			prepared.Cleanup()
		} else {
			cleanupDownloadDir(e.cacheRoot(), app.BundleID, cand.Version)
		}
		out.Checks = report
		out.Error = msg
		emit(Progress{Stage: StagePrepareFailed, From: from, To: to, Prepared: prepared, Error: msg})
		return out, fmt.Errorf("%s", msg)
	}
	return e.installPrepared(ctx, app, prepared, helper, opts, out, emit)
}

// installPrepared hands an already verified staging copy to the helper and
// records the outcome. Both a fresh Prepare and a retained ad-hoc retry end
// here.
func (e *Engine) installPrepared(ctx context.Context, app model.InstalledApp, prepared *update.Prepared, helper string, opts UpgradeOptions, out UpgradeResult, emit func(Progress)) (UpgradeResult, error) {
	from, to := out.From, out.To
	out.Checks = prepared.Report
	emit(Progress{Stage: StageVerified, From: from, To: to, Prepared: prepared})

	pid := install.RunningPID(app.Path)
	if isSelfBundleID(app.BundleID) {
		// RunningPID deliberately excludes the calling process, which is
		// exactly the one that must exit before the helper replaces it.
		pid = os.Getpid()
	}
	emit(Progress{Stage: StageInstalling, From: from, To: to, PID: pid})
	req := buildInstallRequest(app, prepared, helper, opts, pid, from)
	outcome, ierr := upgradeInstall(ctx, req)

	jobRes, errMsg, ok := e.finishInstall(app, prepared, from, to, opts.KeepBackups, outcome, ierr)
	out.Job = jobRes
	if !ok {
		out.Error = errMsg
		emit(Progress{Stage: StageInstallFailed, From: from, To: to, Job: jobRes, Error: errMsg})
		return out, fmt.Errorf("upgrade %s: %s", app.Name, errMsg)
	}
	emit(Progress{Stage: StageDone, From: from, To: to, Job: jobRes})
	return out, nil
}

// buildInstallRequest turns a verified preparation into the helper's job.
func buildInstallRequest(app model.InstalledApp, prepared *update.Prepared, helper string, opts UpgradeOptions, pid int, from string) install.Request {
	req := install.Request{
		BundleID:         app.BundleID,
		TargetPath:       app.Path,
		StagedPath:       prepared.StagedPath,
		InstalledVersion: from,
		WaitPID:          pid,
		WaitTimeout:      opts.Wait,
		Relaunch:         opts.Relaunch,
		HelperPath:       helper,
		OnStarted:        opts.OnHelperStarted,
	}
	installerMode := app.Format == model.FormatWin32 &&
		(app.InstallKind == model.InstallKindMSI || app.InstallKind == model.InstallKindNSIS)
	if installerMode {
		req.Mode = "installer"
		req.InstallerKind = app.InstallKind
	}
	return req
}

// finishInstall records the outcome of one helper run: the history row, the
// stored row, cleanup and the backup policy. Both the single upgrade path and
// the install lane of the queue end here.
func (e *Engine) finishInstall(app model.InstalledApp, prepared *update.Prepared, from, to string, keepBackups bool, outcome *install.Outcome, ierr error) (*model.JobResult, string, bool) {
	now := e.now()
	status, errMsg := model.JobFailed, ""
	var jobRes *model.JobResult
	if outcome != nil && outcome.Result.Status != "" {
		jobRes = &outcome.Result
		status, errMsg = jobRes.Status, jobRes.Error
		if ierr != nil {
			errMsg = strings.Trim(errMsg+"; "+ierr.Error(), "; ")
		}
	} else if ierr != nil {
		errMsg = ierr.Error()
	}
	isSelf := isSelfBundleID(app.BundleID)
	if !isSelf {
		_ = e.Store.SaveHistory(app.BundleID, from, to, status, errMsg, now)
	}
	ok := jobRes != nil && jobRes.Status == model.JobOK
	// Once the helper reported a definitive result it no longer needs the
	// download or staging copy, whether the install succeeded or failed.
	// An interrupted call may leave the detached helper still working, so
	// those files are left for the next attempt or manual cleanup.
	definitive := outcome != nil && outcome.Result.Status != ""
	if definitive {
		prepared.Cleanup()
	}
	if ok {
		// Refresh the stored row for this app. An AppImage keeps its old
		// filename after an in-place swap, so its new version is recorded in
		// a sidecar metadata file next to it and copied into the row.
		// Farrier's self-update deliberately stays out of the managed-app
		// store; the Settings page shows its version instead.
		if !isSelf {
			if app.Format == model.FormatAppImage || app.Format == model.FormatExe {
				var rerr error
				if app.Format == model.FormatExe {
					rerr = scan.RecordExeVersion(app.Path, app.BundleID, to)
				} else {
					rerr = scan.RecordAppImageVersion(app.Path, app.BundleID, to)
				}
				if rerr != nil {
					kind := "AppImage"
					if app.Format == model.FormatExe {
						kind = "EXE"
					}
					jobRes.Warning = strings.Trim(jobRes.Warning+"; record "+kind+" version: "+rerr.Error(), "; ")
				}
				updated := app
				updated.ShortVersion = to
				updated.BuildVersion = ""
				_ = e.Store.UpsertApp(updated, now)
			} else if app.Format == model.FormatWin32 {
				// Registry entries carry the new DisplayVersion only after a
				// rescan; Start Menu metadata and installer kind are refreshed
				// at the same time.
				updated := app
				found := false
				if apps, serr := scan.Scan(); serr == nil {
					for _, a := range apps {
						if a.BundleID == app.BundleID {
							updated, found = a, true
							break
						}
					}
				}
				if !found {
					updated.ShortVersion = to
					updated.BuildVersion = ""
				}
				_ = e.Store.UpsertApp(updated, now)
			} else if updated, found := scan.InspectBundle(app.Path); found {
				_ = e.Store.UpsertApp(updated, now)
			}
			_ = e.Store.ClearLatest(app.BundleID)
		}
		if jobRes.BackupPath != "" {
			if keepBackups {
				// The helper already pruned older backups for this app.
			} else {
				if rerr := removeBackup(jobRes.BackupPath); rerr != nil {
					jobRes.Warning = strings.Trim(jobRes.Warning+"; remove backup: "+rerr.Error(), "; ")
				} else {
					jobRes.BackupPath = ""
				}
			}
		}
	}
	return jobRes, errMsg, ok
}

// upgradeInterrupted checks whether ctx was paused or cancelled.
func upgradeInterrupted(ctx context.Context) (Stage, error, bool) {
	if ctx.Err() == nil {
		return "", nil, false
	}
	cause := context.Cause(ctx)
	if cause == nil {
		cause = ctx.Err()
	}
	if errors.Is(cause, ErrPaused) {
		return StagePaused, ErrPaused, true
	}
	return StageCanceled, cause, true
}

// cleanupDownloadDir removes the per-version cache directories for a
// cancelled or failed Prepare that never returned a Prepared value.
func cleanupDownloadDir(root, bundleID, version string) {
	downloads, staging := update.AppCacheVersionDirs(root, bundleID, version)
	_ = os.RemoveAll(downloads)
	_ = os.Remove(filepath.Dir(downloads))
	_ = os.RemoveAll(staging)
	_ = os.Remove(filepath.Dir(staging))
}

// failedChecks summarises the failing checks of a verification report.
func failedChecks(r *verify.Report) string {
	var parts []string
	for _, c := range r.Checks {
		if c.Status == verify.StatusFail {
			parts = append(parts, c.Name+": "+c.Detail)
		}
	}
	if len(parts) == 0 {
		return "unknown failure"
	}
	return strings.Join(parts, "; ")
}

func wingetCommandForCandidate(cand model.UpdateCandidate) string {
	id := strings.TrimSpace(cand.WingetID)
	if id == "" {
		id = strings.TrimPrefix(strings.TrimSpace(cand.DownloadURL), "winget:")
	}
	if id == "" {
		return "winget upgrade"
	}
	return `winget upgrade --id "` + id + `"`
}
