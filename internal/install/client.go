// SPDX-License-Identifier: GPL-3.0-or-later

package install

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/model"
)

// HelperEnv names an environment variable that overrides where
// farrier-helper is looked for.
const HelperEnv = "FARRIER_HELPER"

// helperName is the platform's helper file name. Windows requires .exe.
func helperName() string {
	if runtime.GOOS == "windows" {
		return "farrier-helper.exe"
	}
	return "farrier-helper"
}

// Request describes one install to hand to farrier-helper.
type Request struct {
	BundleID         string
	TargetPath       string        // the installed .app to replace
	StagedPath       string        // the verified new .app
	InstalledVersion string        // names the backup folder; one backup is kept per app
	WaitPID          int           // running app process to wait for; 0 = none
	WaitTimeout      time.Duration // how long the helper waits; 0 = 30 s
	Relaunch         bool
	Mode             string // "" = swap files, "installer" = run MSI/NSIS
	InstallerKind    string // "msi" or "nsis" when Mode == "installer"
	HelperPath       string // "" = FindHelper()
	JobsDir          string // "" = <DataDir>/jobs
	BackupDir        string // "" = <DataDir>/backups/<bundle id>
	LogDir           string // "" = config.LogDir()
	// OnStarted runs once the helper process is running and waiting for the
	// job. Self-update uses it to quit Farrier at the exact moment the
	// detached helper can safely replace it.
	OnStarted func()
}

// Outcome is a finished job: the job as written and the helper's result.
type Outcome struct {
	Job    model.Job       `json:"job"`
	Result model.JobResult `json:"result"`
}

// FindHelper locates farrier-helper: $FARRIER_HELPER, then next to the
// running farrier binary (or in Resources/bin of the app bundle), then on
// PATH.
func FindHelper() (string, error) {
	if p := os.Getenv(HelperEnv); p != "" {
		return p, nil
	}
	if exe, err := os.Executable(); err == nil {
		for _, p := range helperCandidates(exe) {
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() && (runtime.GOOS == "windows" || fi.Mode()&0o111 != 0) {
				return p, nil
			}
		}
	}
	if p, err := exec.LookPath(helperName()); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("install: cannot find %s: put it next to the farrier binary, add it to PATH, or set %s", helperName(), HelperEnv)
}

// helperCandidates lists where farrier-helper may sit relative to the
// running executable: beside it (CLI tarball, go run), in bin/ of the app's
// resource directory (Linux packages and tarballs), then in the Resources/bin
// folder of a macOS app bundle (Contents/MacOS/Farrier ->
// Contents/Resources/bin/farrier-helper).
func helperCandidates(exe string) []string {
	dir := filepath.Dir(exe)
	return []string{
		filepath.Join(dir, helperName()),
		filepath.Join(dir, "bin", helperName()),
		filepath.Join(dir, "..", "Resources", "bin", helperName()),
	}
}

// Run writes a job file, starts farrier-helper detached and waits for its
// result file. On success the outcome carries the helper's result.
func Run(ctx context.Context, req Request) (*Outcome, error) {
	if req.BundleID == "" || req.TargetPath == "" || req.StagedPath == "" || req.InstalledVersion == "" {
		return nil, errors.New("install: bundle id, target path, staged path and installed version are required")
	}
	helper := req.HelperPath
	if helper == "" {
		var err error
		if helper, err = FindHelper(); err != nil {
			return nil, err
		}
	}
	// Installer packages (notably NSIS installers made by MyGo) close every
	// process running from the target install folder before replacing files.
	// A Linux AppImage helper runs from the old AppImage's FUSE mount, which
	// disappears when Farrier exits during a self-update. In both cases run
	// a temporary copy outside the target so the job can finish.
	if req.Mode == "installer" || swapKind(req.TargetPath) == "appimage" {
		stagedHelper, tempDir, err := copyHelperToTemp(helper)
		if err != nil {
			return nil, fmt.Errorf("install: stage helper: %w", err)
		}
		helper = stagedHelper
		defer func() { _ = os.RemoveAll(tempDir) }()
	}
	jobsDir := req.JobsDir
	if jobsDir == "" {
		jobsDir = filepath.Join(config.DataDir(), "jobs")
	}
	backupDir := req.BackupDir
	if backupDir == "" {
		backupDir = filepath.Join(config.DataDir(), "backups", safeName(req.BundleID))
	}
	logDir := req.LogDir
	if logDir == "" {
		logDir = config.LogDir()
	}
	for _, d := range []string{jobsDir, logDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, fmt.Errorf("install: %w", err)
		}
	}

	jobID, err := newJobID()
	if err != nil {
		return nil, err
	}
	job := model.Job{
		JobID:         jobID,
		BundleID:      req.BundleID,
		TargetPath:    req.TargetPath,
		StagedPath:    req.StagedPath,
		BackupPath:    filepath.Join(backupDir, safeName(req.InstalledVersion), filepath.Base(req.TargetPath)),
		WaitPID:       req.WaitPID,
		WaitTimeout:   int(req.WaitTimeout / time.Second),
		Relaunch:      req.Relaunch,
		Mode:          req.Mode,
		InstallerKind: req.InstallerKind,
	}
	jobPath := filepath.Join(jobsDir, jobID+".job.json")
	job.ResultPath = filepath.Join(jobsDir, jobID+".result.json")
	if err := writeJSONAtomic(jobPath, job); err != nil {
		return nil, fmt.Errorf("install: write job: %w", err)
	}
	cleanup := func() {
		_ = os.Remove(jobPath)
		_ = os.Remove(job.ResultPath)
	}

	logPath := filepath.Join(logDir, "helper.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("install: open helper log: %w", err)
	}
	defer logFile.Close()

	cmd := exec.Command(helper, "--job", jobPath)
	detach(cmd)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		cleanup()
		return nil, fmt.Errorf("install: start %s: %w", helper, err)
	}
	go func() { _ = cmd.Wait() }()
	if req.OnStarted != nil {
		req.OnStarted()
	}

	wait := req.WaitTimeout
	if wait <= 0 {
		wait = 30 * time.Second
	}
	grace := wait + 2*time.Minute
	deadline := time.Now().Add(grace)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if res, ok := readResult(job.ResultPath); ok {
			cleanup()
			return &Outcome{Job: job, Result: res}, nil
		}
		select {
		case <-ctx.Done():
			// Leave the job files: the detached helper keeps running.
			return &Outcome{Job: job}, fmt.Errorf("install: interrupted while waiting for the helper, which keeps running (see %s)", logPath)
		case <-ticker.C:
			if time.Now().After(deadline) {
				return &Outcome{Job: job}, fmt.Errorf("install: helper did not report back within %s (see %s)", grace, logPath)
			}
		}
	}
}

func readResult(path string) (model.JobResult, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return model.JobResult{}, false
	}
	var res model.JobResult
	if err := json.Unmarshal(data, &res); err != nil || res.JobID == "" {
		return model.JobResult{}, false
	}
	return res, true
}

func newJobID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("install: generate job id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// safeName turns a bundle id or version into one safe path component.
func safeName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || s == "." || s == ".." {
		return "_"
	}
	s = strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', 0:
			return '_'
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 80 {
		s = string(r[:80])
	}
	return s
}

// copyHelperToTemp copies the helper executable into a fresh temporary
// directory so an installer may close processes inside the target app's
// install folder without killing the helper itself.
func copyHelperToTemp(helper string) (string, string, error) {
	data, err := os.ReadFile(helper)
	if err != nil {
		return "", "", err
	}
	dir, err := os.MkdirTemp("", "farrier-helper-")
	if err != nil {
		return "", "", err
	}
	dest := filepath.Join(dir, filepath.Base(helper))
	if err := os.WriteFile(dest, data, 0o755); err != nil {
		_ = os.RemoveAll(dir)
		return "", "", err
	}
	return dest, dir, nil
}
