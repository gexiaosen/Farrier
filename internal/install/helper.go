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
	"io/fs"
	"os"
	"path/filepath"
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
	res := model.JobResult{JobID: job.JobID, Status: model.JobFailed, BackupPath: job.BackupPath}
	target, staged, backup := job.TargetPath, job.StagedPath, job.BackupPath
	if target == "" || staged == "" || backup == "" ||
		!filepath.IsAbs(target) || !filepath.IsAbs(staged) || !filepath.IsAbs(backup) ||
		filepath.Ext(target) != ".app" || filepath.Ext(staged) != ".app" || filepath.Ext(backup) != ".app" {
		res.Error = "invalid job: target, staged and backup must be absolute .app paths"
		return res
	}
	// backup is <backup root>/<version>/<App.app>; the backup root is the
	// per-app folder that holds at most one backup and gets replaced.
	backupRoot := filepath.Dir(filepath.Dir(backup))
	if len(strings.Split(strings.Trim(backupRoot, string(filepath.Separator)), string(filepath.Separator))) < 2 {
		res.Error = "invalid job: backup path is too shallow"
		return res
	}

	if fi, err := os.Lstat(staged); err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		res.Error = fmt.Sprintf("staged app is missing: %s", staged)
		return res
	}
	tfi, err := os.Lstat(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// A previous helper may have been killed between moving the old app
		// to the backup and moving the new one into place: heal first.
		bfi, berr := os.Lstat(backup)
		if berr != nil || !bfi.IsDir() || bfi.Mode()&os.ModeSymlink != 0 {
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
	case tfi.Mode()&os.ModeSymlink != 0 || !tfi.IsDir():
		res.Error = fmt.Sprintf("target is not an app bundle: %s", target)
		return res
	}

	// Wait for the running app to quit; never touch files while it runs.
	if job.WaitPID > 0 && processRunning(job.WaitPID, target) {
		timeout := time.Duration(job.WaitTimeout) * time.Second
		if timeout <= 0 {
			timeout = defaultWait
		}
		deadline := time.Now().Add(timeout)
		for processRunning(job.WaitPID, target) {
			if time.Now().After(deadline) {
				res.Status = model.JobTimeout
				res.Error = fmt.Sprintf("%s is still running after %s; nothing was changed (quit the app and try again)", filepath.Base(target), timeout)
				return res
			}
			time.Sleep(100 * time.Millisecond)
		}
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

// moveError turns a rename failure into a message people can act on.
func moveError(err error, from, to string) string {
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Sprintf("permission denied moving %s: macOS blocked the change. Allow Farrier (or the terminal app running it) in System Settings → Privacy & Security → App Management, then retry (%v)", from, err)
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
