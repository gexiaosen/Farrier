// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package install

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gexiaosen/farrier/internal/model"
)

func writeExe(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestExecuteExeSwap(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "apps", "Demo-1.0.0.exe")
	staged := filepath.Join(dir, "staging", "Demo-2.0.0.exe")
	backup := filepath.Join(dir, "backups", "Demo-1.0.0", "Demo-1.0.0.exe")
	writeExe(t, target, "MZold")
	writeExe(t, staged, "MZnew")
	res := Execute(model.Job{JobID: "j1", TargetPath: target, StagedPath: staged, BackupPath: backup})
	if res.Status != model.JobOK {
		t.Fatalf("Execute = %+v, want ok", res)
	}
	if data, _ := os.ReadFile(target); string(data) != "MZnew" {
		t.Errorf("target = %q", data)
	}
	if data, _ := os.ReadFile(backup); string(data) != "MZold" {
		t.Errorf("backup = %q", data)
	}
}

func TestExecuteExeValidation(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "apps", "Demo-1.0.0.exe")
	staged := filepath.Join(dir, "staging", "Demo-2.0.0.exe")
	backup := filepath.Join(dir, "backups", "v1", "Demo-1.0.0.exe")
	writeExe(t, target, "MZold")
	writeExe(t, staged, "not a PE")
	res := Execute(model.Job{JobID: "j2", TargetPath: target, StagedPath: staged, BackupPath: backup})
	if res.Status != model.JobFailed || res.Error == "" {
		t.Errorf("non-PE staged EXE should fail: %+v", res)
	}
	if data, _ := os.ReadFile(target); string(data) != "MZold" {
		t.Errorf("target changed after rejected job: %q", data)
	}
}

func TestProcessReturnedByRunningPID(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if !processRunning(os.Getpid(), exe) {
		t.Errorf("processRunning(self, %q) = false", exe)
	}
}
