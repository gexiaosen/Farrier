// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package install

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gexiaosen/farrier/internal/model"
)

func writeAppImage(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func TestExecuteAppImageSwap(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "apps", "Demo-1.0.0.AppImage")
	staged := filepath.Join(dir, "staging", "Demo-2.0.0.AppImage")
	backup := filepath.Join(dir, "backups", "Demo-1.0.0", "Demo-1.0.0.AppImage")
	writeAppImage(t, target, "old", 0o755)
	writeAppImage(t, staged, "new", 0o755)
	relaunched := false
	oldRelaunch := relaunchFn
	relaunchFn = func(p string) error {
		relaunched = p == target
		return nil
	}
	t.Cleanup(func() { relaunchFn = oldRelaunch })

	res := Execute(model.Job{
		TargetPath: target, StagedPath: staged, BackupPath: backup,
		Relaunch: true,
	})
	if res.Status != model.JobOK || res.Error != "" || !res.Relaunched || !relaunched {
		t.Fatalf("Execute = %+v (relaunched=%v)", res, relaunched)
	}
	if got, _ := os.ReadFile(target); string(got) != "new" {
		t.Errorf("target content = %q, want new", got)
	}
	if got, _ := os.ReadFile(backup); string(got) != "old" {
		t.Errorf("backup content = %q, want old", got)
	}
	fi, err := os.Stat(target)
	if err != nil || fi.Mode().Perm()&0o111 == 0 {
		t.Errorf("target should stay executable: %v, %v", fi, err)
	}
	if _, err := os.Stat(staged); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("staged should have been moved: %v", err)
	}
}

func TestExecuteAppImageRollback(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "apps", "Demo-1.0.0.AppImage")
	staged := filepath.Join(dir, "staging", "Demo-2.0.0.AppImage")
	backup := filepath.Join(dir, "backups", "Demo-1.0.0", "Demo-1.0.0.AppImage")
	writeAppImage(t, target, "old", 0o755)
	writeAppImage(t, staged, "new", 0o755)

	oldRename := renameFn
	oldRelaunch := relaunchFn
	renameFn = func(from, to string) error {
		if from == staged && to == target {
			return errors.New("simulated rename failure")
		}
		return oldRename(from, to)
	}
	relaunchFn = func(string) error { return nil }
	t.Cleanup(func() { renameFn = oldRename; relaunchFn = oldRelaunch })

	res := Execute(model.Job{TargetPath: target, StagedPath: staged, BackupPath: backup})
	if res.Status != model.JobRolledBack || !res.RolledBack {
		t.Fatalf("Execute = %+v, want rolled back", res)
	}
	if got, _ := os.ReadFile(target); string(got) != "old" {
		t.Errorf("target content after rollback = %q, want old", got)
	}
	if _, err := os.Stat(backup); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("backup should be moved back: %v", err)
	}
}

func TestExecuteAppImageValidation(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "apps", "Demo-1.0.0.AppImage")
	staged := filepath.Join(dir, "staging", "Demo-2.0.0.AppImage")
	backup := filepath.Join(dir, "backups", "v1", "Demo-1.0.0.AppImage")
	writeAppImage(t, target, "old", 0o755)
	writeAppImage(t, staged, "new", 0o644)

	if res := Execute(model.Job{TargetPath: target, StagedPath: staged, BackupPath: backup}); res.Status != model.JobFailed || !strings.Contains(res.Error, "not executable") {
		t.Errorf("non-executable staged = %+v", res)
	}
	os.Chmod(staged, 0o755)
	appTarget := filepath.Join(dir, "apps", "Demo.app")
	if res := Execute(model.Job{TargetPath: appTarget, StagedPath: staged, BackupPath: backup}); res.Status != model.JobFailed || !strings.Contains(res.Error, "invalid job") {
		t.Errorf("mixed kinds = %+v", res)
	}
}

func TestRunningPIDFindsAppImageProcess(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "Demo-1.0.0.AppImage")
	writeAppImage(t, target, "fake", 0o755)
	cmd := exec.Command("sleep", "30")
	cmd.Env = append(os.Environ(), "APPIMAGE="+target)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if pid := RunningPID(target); pid == cmd.Process.Pid {
			if !processRunning(pid, target) {
				t.Errorf("processRunning(%d) = false, want true", pid)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("RunningPID(%s) did not find pid %d", target, cmd.Process.Pid)
}
