// SPDX-License-Identifier: GPL-3.0-or-later

// Package install swaps a verified, staged app bundle into place: it writes
// a job file, launches farrier-helper detached, and reports the result. The
// helper side (Execute) waits for the running app to quit, moves the old
// bundle to a backup, moves the staged bundle in, relaunches, and rolls
// back if the swap fails.
package install

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/gexiaosen/farrier/internal/model"
)

// Seams for tests.
var (
	renameFn   = os.Rename
	relaunchFn = relaunch
	nowFn      = time.Now
)

const defaultWait = 30 * time.Second

// Execute performs one install job: wait for the running app to quit, move
// the current app to the backup path, move the staged app into place,
// relaunch, and roll back if the swap fails. It always returns a result.
func Execute(job model.Job) model.JobResult {
	if job.Mode == "installer" {
		return executeInstaller(job)
	}
	res := model.JobResult{JobID: job.JobID, Status: model.JobFailed, BackupPath: job.BackupPath}
	target, staged, backup := job.TargetPath, job.StagedPath, job.BackupPath
	kind := swapKind(target)
	if target == "" || staged == "" || backup == "" ||
		!filepath.IsAbs(target) || !filepath.IsAbs(staged) || !filepath.IsAbs(backup) ||
		kind == "" || swapKind(staged) != kind || swapKind(backup) != kind {
		res.Error = "invalid job: target, staged and backup must be absolute .app bundles, .AppImage or .exe files"
		return res
	}
	// backup is <backup root>/<version>/<App.app>; the backup root is the
	// per-app folder that holds at most one backup and gets replaced.
	backupRoot := filepath.Dir(filepath.Dir(backup))
	if len(strings.Split(strings.Trim(backupRoot, string(filepath.Separator)), string(filepath.Separator))) < 2 {
		res.Error = "invalid job: backup path is too shallow"
		return res
	}

	if fi, err := os.Lstat(staged); err != nil || !swapEntryValid(kind, fi) {
		res.Error = fmt.Sprintf("staged app is missing: %s", staged)
		return res
	} else if kind == "appimage" && fi.Mode().Perm()&0o111 == 0 {
		res.Error = fmt.Sprintf("staged AppImage is not executable: %s", staged)
		return res
	} else if kind == "exe" && !hasPEMagic(staged) {
		res.Error = fmt.Sprintf("staged EXE is not a Windows executable: %s", staged)
		return res
	}
	tfi, err := os.Lstat(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// A previous helper may have been killed between moving the old app
		// to the backup and moving the new one into place: heal first.
		bfi, berr := os.Lstat(backup)
		if berr != nil || !swapEntryValid(kind, bfi) {
			res.Error = fmt.Sprintf("target app not found: %s", target)
			return res
		}
		if rerr := renameFn(backup, target); rerr != nil {
			res.Error = moveError(rerr, backup, target)
			return res
		}
		res.Warning = "restored the previous version after an interrupted install"
	case err != nil:
		res.Error = fmt.Sprintf("cannot read target app: %v", err)
		return res
	case !swapEntryValid(kind, tfi):
		switch kind {
		case "bundle":
			res.Error = fmt.Sprintf("target is not an app bundle: %s", target)
		case "appimage":
			res.Error = fmt.Sprintf("target is not an AppImage file: %s", target)
		default:
			res.Error = fmt.Sprintf("target is not an EXE file: %s", target)
		}
		return res
	}

	// Wait for the running app to quit; never touch files while it runs.
	if timedOut, msg := waitForTarget(job); timedOut {
		res.Status = model.JobTimeout
		res.Error = msg
		return res
	}

	// Keep only one backup per app: drop the previous backup tree.
	if err := os.RemoveAll(backupRoot); err != nil {
		res.Error = fmt.Sprintf("clear old backup: %v", err)
		return res
	}
	if err := os.MkdirAll(filepath.Dir(backup), 0o755); err != nil {
		res.Error = fmt.Sprintf("create backup dir: %v", err)
		return res
	}
	if err := renameFn(target, backup); err != nil {
		res.Error = moveError(err, target, backup)
		return res
	}
	if err := renameFn(staged, target); err != nil {
		msg := moveError(err, staged, target)
		if rerr := renameFn(backup, target); rerr != nil {
			res.Error = fmt.Sprintf("%s; rollback also failed (%v): the previous version is still at %s", msg, rerr, backup)
			return res
		}
		res.Status = model.JobRolledBack
		res.RolledBack = true
		res.Error = msg + "; the previous version was put back"
		return res
	}

	res.Status = model.JobOK
	if job.Relaunch {
		if err := relaunchFn(target); err != nil {
			res.Warning = joinWarning(res.Warning, fmt.Sprintf("relaunch failed: %v", err))
		} else {
			res.Relaunched = true
		}
	}
	return res
}

// RunJobFile reads the job file at path, executes it, and atomically writes
// the result to the job's ResultPath (or <path>.result when unset).
func RunJobFile(path string) (model.JobResult, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return model.JobResult{}, fmt.Errorf("read job: %w", err)
	}
	var job model.Job
	if err := json.Unmarshal(data, &job); err != nil {
		return model.JobResult{}, fmt.Errorf("parse job: %w", err)
	}
	if job.JobID == "" {
		return model.JobResult{}, errors.New("job has no id")
	}
	res := Execute(job)
	res.At = nowFn().Unix()
	out := job.ResultPath
	if out == "" {
		out = path + ".result"
	}
	if err := writeJSONAtomic(out, res); err != nil {
		return res, fmt.Errorf("write result: %w", err)
	}
	return res, nil
}

// swapKind names what a job moves: a macOS .app directory bundle, a Linux
// AppImage file or a Windows portable .exe file. The target, staged and
// backup entries must all share it.
func swapKind(path string) string {
	switch {
	case filepath.Ext(path) == ".app":
		return "bundle"
	case strings.EqualFold(filepath.Ext(path), ".AppImage"):
		return "appimage"
	case strings.EqualFold(filepath.Ext(path), ".exe"):
		return "exe"
	}
	return ""
}

// hasPEMagic guards against swapping a non-executable file into an .exe
// target (the unpack stage already sniffs MZ, this is the helper's own
// defence in depth).
func hasPEMagic(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var b [2]byte
	if _, err := io.ReadFull(f, b[:]); err != nil {
		return false
	}
	return b[0] == 'M' && b[1] == 'Z'
}

func swapEntryValid(kind string, fi os.FileInfo) bool {
	if fi == nil || fi.Mode()&os.ModeSymlink != 0 {
		return false
	}
	if kind == "appimage" || kind == "exe" {
		return fi.Mode().IsRegular()
	}
	return fi.IsDir()
}

// moveError turns a rename failure into a message people can act on.
func moveError(err error, from, to string) string {
	if errors.Is(err, fs.ErrPermission) {
		switch runtime.GOOS {
		case "darwin":
			return fmt.Sprintf("permission denied moving %s: macOS blocked the change. Allow Farrier (or the terminal app running it) in System Settings → Privacy & Security → App Management, then retry (%v)", from, err)
		case "windows":
			return fmt.Sprintf("permission denied moving %s: the file may be in use or inside a protected folder; quit the app and run Farrier as administrator (or keep portable apps in your user folder) (%v)", from, err)
		}
		return fmt.Sprintf("permission denied moving %s: check that the file and its folder are owned by the current user (%v)", from, err)
	}
	return fmt.Sprintf("move %s → %s: %v", from, to, err)
}

func joinWarning(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

func writeJSONAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Chmod(name, 0o644); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

// waitForTarget waits for the app process a job asked to close. It returns
// timedOut=true with a user-facing message when the process is still running
// at the deadline.
func waitForTarget(job model.Job) (bool, string) {
	if job.WaitPID <= 0 || job.TargetPath == "" || !processRunning(job.WaitPID, job.TargetPath) {
		return false, ""
	}
	timeout := time.Duration(job.WaitTimeout) * time.Second
	if timeout <= 0 {
		timeout = defaultWait
	}
	deadline := time.Now().Add(timeout)
	for processRunning(job.WaitPID, job.TargetPath) {
		if time.Now().After(deadline) {
			return true, fmt.Sprintf("%s is still running after %s; nothing was changed (quit the app and try again)", filepath.Base(job.TargetPath), timeout)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false, ""
}

// executeInstaller runs a verified MSI/NSIS package silently. Unlike a file
// swap there is no backup to roll back to: Windows Installer and NSIS own
// their own upgrade/uninstall bookkeeping, so Farrier verifies the package
// beforehand and reports the installer's exit status afterwards.
func executeInstaller(job model.Job) model.JobResult {
	res := model.JobResult{JobID: job.JobID, Status: model.JobFailed}
	kind := strings.ToLower(strings.TrimSpace(job.InstallerKind))
	if kind != model.InstallKindMSI && kind != model.InstallKindNSIS {
		res.Error = "invalid installer job: installer kind must be msi or nsis"
		return res
	}
	staged := job.StagedPath
	if staged == "" || !filepath.IsAbs(staged) {
		res.Error = "invalid installer job: staged package must be an absolute path"
		return res
	}
	fi, err := os.Stat(staged)
	if err != nil || !fi.Mode().IsRegular() {
		res.Error = fmt.Sprintf("staged installer is missing: %s", staged)
		return res
	}
	if timedOut, msg := waitForTarget(job); timedOut {
		res.Status = model.JobTimeout
		res.Error = msg
		return res
	}
	status, warning, errMsg := runInstallerPackage(kind, staged, job)
	res.Status = status
	res.Warning = warning
	res.Error = errMsg
	if status == model.JobOK && job.Relaunch && job.TargetPath != "" {
		if rerr := relaunchFn(job.TargetPath); rerr != nil {
			res.Warning = joinWarning(res.Warning, fmt.Sprintf("relaunch failed: %v", rerr))
		} else {
			res.Relaunched = true
		}
	}
	return res
}
