// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package install

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gexiaosen/farrier/internal/model"
)

// makeBundle creates <parent>/<name>/marker.txt holding the marker text.
func makeBundle(t *testing.T, parent, name, marker string) string {
	t.Helper()
	bundle := filepath.Join(parent, name)
	if err := os.MkdirAll(bundle, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "marker.txt"), []byte(marker), 0o644); err != nil {
		t.Fatal(err)
	}
	return bundle
}

func marker(t *testing.T, bundle string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(bundle, "marker.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// withSleepExe puts an executable named Demo inside the bundle that sleeps
// for the number of seconds given as its only argument. It is compiled here
// because copies of system binaries (/bin/sleep) are killed by macOS.
func withSleepExe(t *testing.T, bundle string) string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not available")
	}
	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "main.go")
	const code = `package main

import (
	"os"
	"time"
)

func main() {
	d, _ := time.ParseDuration(os.Args[1])
	time.Sleep(d)
}
`
	if err := os.WriteFile(src, []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(bundle, "Contents", "MacOS", "Demo")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	build := exec.Command(goBin, "build", "-o", exe, src)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build sleeper: %v\n%s", err, out)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
	<key>CFBundleExecutable</key><string>Demo</string>
	<key>CFBundleIdentifier</key><string>com.example.demo</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	return exe
}

// layout builds the standard test layout: an installed app, a staged app
// and the matching job.
type layout struct {
	base, target, staged, backup string
}

func newLayout(t *testing.T, oldMarker, newMarker string) layout {
	t.Helper()
	base := t.TempDir()
	l := layout{
		base:   base,
		target: makeBundle(t, filepath.Join(base, "Applications"), "Demo.app", oldMarker),
		staged: makeBundle(t, filepath.Join(base, "staging", "2.0"), "Demo.app", newMarker),
		backup: filepath.Join(base, "backups", "com.example.demo", "1.0", "Demo.app"),
	}
	return l
}

func (l layout) job() model.Job {
	return model.Job{
		JobID: "j1", BundleID: "com.example.demo",
		TargetPath: l.target, StagedPath: l.staged, BackupPath: l.backup,
	}
}

func TestExecuteSuccess(t *testing.T) {
	l := newLayout(t, "old", "new")
	res := Execute(l.job())
	if res.Status != model.JobOK {
		t.Fatalf("status = %q, err = %q", res.Status, res.Error)
	}
	if got := marker(t, l.target); got != "new" {
		t.Errorf("target marker = %q, want new", got)
	}
	if got := marker(t, l.backup); got != "old" {
		t.Errorf("backup marker = %q, want old", got)
	}
	if exists(l.staged) {
		t.Errorf("staged app still exists at %s", l.staged)
	}
	if res.BackupPath != l.backup {
		t.Errorf("backup path = %q, want %q", res.BackupPath, l.backup)
	}
}

func TestExecuteKeepsOnlyOneBackup(t *testing.T) {
	base := t.TempDir()
	ancient := makeBundle(t, filepath.Join(base, "backups", "com.example.demo", "0.9"), "Demo.app", "ancient")
	l := layout{
		base:   base,
		target: makeBundle(t, filepath.Join(base, "Applications"), "Demo.app", "old"),
		staged: makeBundle(t, filepath.Join(base, "staging", "2.0"), "Demo.app", "new"),
		backup: filepath.Join(base, "backups", "com.example.demo", "1.0", "Demo.app"),
	}
	if res := Execute(l.job()); res.Status != model.JobOK {
		t.Fatalf("status = %q, err = %q", res.Status, res.Error)
	}
	if exists(ancient) {
		t.Error("the older backup was not removed")
	}
	entries, err := os.ReadDir(filepath.Join(base, "backups", "com.example.demo"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "1.0" {
		t.Errorf("backup folders = %v, want only 1.0", entries)
	}
}

func TestExecuteRollsBackWhenSwapFails(t *testing.T) {
	orig := renameFn
	t.Cleanup(func() { renameFn = orig })
	l := newLayout(t, "old", "new")
	renameFn = func(oldpath, newpath string) error {
		if oldpath == l.staged && newpath == l.target {
			return errors.New("injected swap failure")
		}
		return orig(oldpath, newpath)
	}
	res := Execute(l.job())
	if res.Status != model.JobRolledBack || !res.RolledBack {
		t.Fatalf("result = %+v, want rolled back", res)
	}
	if got := marker(t, l.target); got != "old" {
		t.Errorf("target marker = %q, want old (restored)", got)
	}
	if exists(l.backup) {
		t.Error("backup still exists after a successful rollback")
	}
	if !exists(l.staged) {
		t.Error("staged app should still be there after rollback")
	}
}

func TestExecuteReportsFailedRollback(t *testing.T) {
	orig := renameFn
	t.Cleanup(func() { renameFn = orig })
	l := newLayout(t, "old", "new")
	renameFn = func(oldpath, newpath string) error {
		if newpath == l.target {
			return errors.New("injected failure")
		}
		return orig(oldpath, newpath)
	}
	res := Execute(l.job())
	if res.Status != model.JobFailed || res.RolledBack {
		t.Fatalf("result = %+v, want failed without rollback", res)
	}
	if !strings.Contains(res.Error, "rollback also failed") {
		t.Errorf("error = %q, want mention of failed rollback", res.Error)
	}
	if got := marker(t, l.backup); got != "old" {
		t.Errorf("backup marker = %q, want old", got)
	}
	if exists(l.target) {
		t.Error("target should be missing when both swap and rollback failed")
	}
}

func TestExecutePermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	l := newLayout(t, "old", "new")
	appsDir := filepath.Dir(l.target)
	if err := os.Chmod(appsDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(appsDir, 0o755) })
	res := Execute(l.job())
	if res.Status != model.JobFailed {
		t.Fatalf("status = %q, want failed", res.Status)
	}
	if !strings.Contains(res.Error, "App Management") {
		t.Errorf("error = %q, want an App Management hint", res.Error)
	}
	if got := marker(t, l.target); got != "old" {
		t.Errorf("target marker = %q, want old (untouched)", got)
	}
	if !exists(l.staged) {
		t.Error("staged app should be untouched")
	}
}

func TestExecuteHealsInterruptedInstall(t *testing.T) {
	base := t.TempDir()
	appsDir := filepath.Join(base, "Applications")
	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	backup := makeBundle(t, filepath.Join(base, "backups", "com.example.demo", "1.0"), "Demo.app", "old")
	staged := makeBundle(t, filepath.Join(base, "staging", "2.0"), "Demo.app", "new")
	target := filepath.Join(appsDir, "Demo.app") // missing: helper died after target -> backup
	job := model.Job{JobID: "j1", BundleID: "com.example.demo", TargetPath: target, StagedPath: staged, BackupPath: backup}
	res := Execute(job)
	if res.Status != model.JobOK {
		t.Fatalf("status = %q, err = %q", res.Status, res.Error)
	}
	if !strings.Contains(res.Warning, "interrupted") {
		t.Errorf("warning = %q, want mention of an interrupted install", res.Warning)
	}
	if got := marker(t, target); got != "new" {
		t.Errorf("target marker = %q, want new", got)
	}
	if got := marker(t, backup); got != "old" {
		t.Errorf("backup marker = %q, want old", got)
	}
}

func TestExecuteInvalidJobs(t *testing.T) {
	l := newLayout(t, "old", "new")
	valid := l.job()

	missingStage := valid
	missingStage.StagedPath = filepath.Join(l.base, "staging", "nope", "Demo.app")
	relative := valid
	relative.TargetPath = "Applications/Demo.app"

	tests := []struct {
		name string
		job  model.Job
		want string
	}{
		{"missing staged", missingStage, "staged app is missing"},
		{"relative path", relative, "invalid job"},
		{"missing target", model.Job{JobID: "j", BundleID: "com.example.demo",
			TargetPath: filepath.Join(l.base, "Applications", "Gone.app"),
			StagedPath: l.staged,
			BackupPath: filepath.Join(l.base, "backups", "com.example.demo", "1.0", "Gone.app")}, "target app not found"},
		{"shallow backup", model.Job{JobID: "j", BundleID: "com.example.demo",
			TargetPath: l.target, StagedPath: l.staged, BackupPath: "/tmp/Demo.app"}, "too shallow"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := Execute(tt.job)
			if res.Status != model.JobFailed || !strings.Contains(res.Error, tt.want) {
				t.Errorf("result = %+v, want failed containing %q", res, tt.want)
			}
		})
	}
	if got := marker(t, l.target); got != "old" {
		t.Errorf("target marker = %q, want old", got)
	}
}

func TestExecuteWaitsForRunningApp(t *testing.T) {
	l := newLayout(t, "old", "new")
	exe := withSleepExe(t, l.target)
	const sleepFor = 2 * time.Second
	spawned := time.Now()
	proc := exec.Command(exe, sleepFor.String())
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	waited := make(chan struct{})
	go func() { _ = proc.Wait(); close(waited) }()
	t.Cleanup(func() { _ = proc.Process.Kill(); <-waited })
	time.Sleep(150 * time.Millisecond)

	if got := RunningPID(l.target); got != proc.Process.Pid {
		t.Fatalf("runningPID = %d, want %d", got, proc.Process.Pid)
	}
	if !processRunning(proc.Process.Pid, l.target) {
		t.Fatal("processRunning = false for the running app")
	}

	job := l.job()
	job.WaitPID = proc.Process.Pid
	job.WaitTimeout = 10
	res := Execute(job)
	if res.Status != model.JobOK {
		t.Fatalf("status = %q, err = %q", res.Status, res.Error)
	}
	if elapsed := time.Since(spawned); elapsed < 1200*time.Millisecond {
		t.Errorf("returned after %s from spawn: did not wait for the app to quit", elapsed)
	}
	<-waited
	if got := RunningPID(l.target); got != 0 {
		t.Errorf("runningPID after swap = %d, want 0", got)
	}
}

func TestExecuteTimesOutWhileAppStillRunning(t *testing.T) {
	l := newLayout(t, "old", "new")
	exe := withSleepExe(t, l.target)
	proc := exec.Command(exe, "30s")
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	waited := make(chan struct{})
	go func() { _ = proc.Wait(); close(waited) }()
	t.Cleanup(func() { _ = proc.Process.Kill(); <-waited })
	time.Sleep(150 * time.Millisecond)

	job := l.job()
	job.WaitPID = proc.Process.Pid
	job.WaitTimeout = 1
	start := time.Now()
	res := Execute(job)
	if res.Status != model.JobTimeout {
		t.Fatalf("status = %q, err = %q, want timeout", res.Status, res.Error)
	}
	if elapsed := time.Since(start); elapsed < 900*time.Millisecond {
		t.Errorf("timed out after %s, want about 1s", elapsed)
	}
	if got := marker(t, l.target); got != "old" {
		t.Errorf("target marker = %q, want old (untouched)", got)
	}
	if !exists(l.staged) {
		t.Error("staged app should be untouched")
	}
}

func TestExecuteRelaunch(t *testing.T) {
	orig := relaunchFn
	t.Cleanup(func() { relaunchFn = orig })

	t.Run("relaunches", func(t *testing.T) {
		var opened []string
		relaunchFn = func(p string) error { opened = append(opened, p); return nil }
		l := newLayout(t, "old", "new")
		job := l.job()
		job.Relaunch = true
		res := Execute(job)
		if res.Status != model.JobOK || !res.Relaunched {
			t.Fatalf("result = %+v, want ok and relaunched", res)
		}
		if len(opened) != 1 || opened[0] != l.target {
			t.Errorf("opened = %v, want [%s]", opened, l.target)
		}
	})
	t.Run("relaunch failure is only a warning", func(t *testing.T) {
		relaunchFn = func(string) error { return errors.New("boom") }
		l := newLayout(t, "old", "new")
		job := l.job()
		job.Relaunch = true
		res := Execute(job)
		if res.Status != model.JobOK || res.Relaunched {
			t.Fatalf("result = %+v, want ok without relaunch", res)
		}
		if !strings.Contains(res.Warning, "relaunch failed") {
			t.Errorf("warning = %q, want relaunch failure", res.Warning)
		}
		if got := marker(t, l.target); got != "new" {
			t.Errorf("target marker = %q, want new", got)
		}
	})
}

func TestRunJobFileWritesResult(t *testing.T) {
	l := newLayout(t, "old", "new")
	resultPath := filepath.Join(l.base, "job.result.json")
	job := l.job()
	job.ResultPath = resultPath
	jobPath := filepath.Join(l.base, "job.json")
	data, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jobPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := RunJobFile(jobPath)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != model.JobOK || res.At == 0 {
		t.Fatalf("result = %+v, want ok with a timestamp", res)
	}
	written, err := os.ReadFile(resultPath)
	if err != nil {
		t.Fatal(err)
	}
	var fromFile model.JobResult
	if err := json.Unmarshal(written, &fromFile); err != nil {
		t.Fatal(err)
	}
	if fromFile.Status != model.JobOK || fromFile.JobID != job.JobID || fromFile.At != res.At {
		t.Errorf("result file = %+v, want %+v", fromFile, res)
	}
}

func TestRunSpawnsHelper(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not available")
	}
	helper := filepath.Join(t.TempDir(), "farrier-helper")
	build := exec.Command(goBin, "build", "-o", helper, "github.com/gexiaosen/farrier/cmd/farrier-helper")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build helper: %v\n%s", err, out)
	}

	base := t.TempDir()
	target := makeBundle(t, filepath.Join(base, "Applications"), "Demo.app", "old")
	staged := makeBundle(t, filepath.Join(base, "staging", "com.example.demo", "2.0"), "Demo.app", "new")
	req := Request{
		BundleID:         "com.example.demo",
		TargetPath:       target,
		StagedPath:       staged,
		InstalledVersion: "1.0",
		HelperPath:       helper,
		JobsDir:          filepath.Join(base, "jobs"),
		BackupDir:        filepath.Join(base, "backups", "com.example.demo"),
		LogDir:           filepath.Join(base, "logs"),
	}
	out, err := Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out.Result.Status != model.JobOK {
		t.Fatalf("result = %+v", out.Result)
	}
	backup := filepath.Join(base, "backups", "com.example.demo", "1.0", "Demo.app")
	if out.Job.BackupPath != backup {
		t.Errorf("job backup path = %q, want %q", out.Job.BackupPath, backup)
	}
	if got := marker(t, target); got != "new" {
		t.Errorf("target marker = %q, want new", got)
	}
	if got := marker(t, backup); got != "old" {
		t.Errorf("backup marker = %q, want old", got)
	}
	entries, err := os.ReadDir(filepath.Join(base, "jobs"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".json") {
			t.Errorf("leftover job file %s", e.Name())
		}
	}
	if _, err := os.Stat(filepath.Join(base, "logs", "helper.log")); err != nil {
		t.Errorf("helper log missing: %v", err)
	}
}

func TestFindHelperEnv(t *testing.T) {
	t.Setenv(HelperEnv, "/opt/test/farrier-helper")
	got, err := FindHelper()
	if err != nil || got != "/opt/test/farrier-helper" {
		t.Errorf("FindHelper = %q, %v; want the env override", got, err)
	}
}

func TestHelperCandidates(t *testing.T) {
	exe := "/Applications/Farrier.app/Contents/MacOS/Farrier"
	got := helperCandidates(exe)
	want := []string{
		"/Applications/Farrier.app/Contents/MacOS/farrier-helper",
		"/Applications/Farrier.app/Contents/MacOS/bin/farrier-helper",
		"/Applications/Farrier.app/Contents/Resources/bin/farrier-helper",
	}
	if len(got) != len(want) {
		t.Fatalf("helperCandidates(%q) = %v", exe, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("helperCandidates[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestRunningPIDIgnoresNestedHelpers(t *testing.T) {
	l := newLayout(t, "old", "new")
	exe := withSleepExe(t, l.target)
	nested := filepath.Join(l.target, "Contents", "MacOS", "DemoServer.app", "Contents", "MacOS", "DemoServer")
	if err := os.MkdirAll(filepath.Dir(nested), 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nested, data, 0o755); err != nil {
		t.Fatal(err)
	}

	nestedProc := exec.Command(nested, "30s")
	if err := nestedProc.Start(); err != nil {
		t.Fatal(err)
	}
	nestedWaited := make(chan struct{})
	go func() { _ = nestedProc.Wait(); close(nestedWaited) }()
	t.Cleanup(func() { _ = nestedProc.Process.Kill(); <-nestedWaited })
	time.Sleep(150 * time.Millisecond)
	if got := RunningPID(l.target); got != 0 {
		t.Errorf("RunningPID = %d, want 0: a nested helper is not the app", got)
	}
	if processRunning(nestedProc.Process.Pid, l.target) {
		t.Error("processRunning = true for a nested helper")
	}

	mainProc := exec.Command(exe, "30s")
	if err := mainProc.Start(); err != nil {
		t.Fatal(err)
	}
	mainWaited := make(chan struct{})
	go func() { _ = mainProc.Wait(); close(mainWaited) }()
	t.Cleanup(func() { _ = mainProc.Process.Kill(); <-mainWaited })
	time.Sleep(150 * time.Millisecond)
	if got := RunningPID(l.target); got != mainProc.Process.Pid {
		t.Errorf("RunningPID = %d, want %d", got, mainProc.Process.Pid)
	}
	if !processRunning(mainProc.Process.Pid, l.target) {
		t.Error("processRunning = false for the main executable")
	}
}
