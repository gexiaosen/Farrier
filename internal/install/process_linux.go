// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// processRunning reports whether pid is alive and is running the AppImage at
// targetPath. Linux cannot rely on a single field: the AppImage runtime
// mounts the image and may exec AppRun, so the original file is found via
// APPIMAGE in the environment, argv[0], or /proc/pid/exe.
func processRunning(pid int, targetPath string) bool {
	return pid > 0 && processMatchesTarget(pid, targetPath)
}

// RunningPID returns the pid of a running AppImage at targetPath, or 0.
func RunningPID(targetPath string) int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	self := os.Getpid()
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 1 || pid == self {
			continue
		}
		if processMatchesTarget(pid, targetPath) {
			return pid
		}
	}
	return 0
}

func processMatchesTarget(pid int, targetPath string) bool {
	if pid <= 0 || targetPath == "" {
		return false
	}
	target := filepath.Clean(targetPath)
	if r, err := filepath.EvalSymlinks(target); err == nil {
		target = r
	}
	proc := filepath.Join("/proc", strconv.Itoa(pid))

	if exe, err := os.Readlink(filepath.Join(proc, "exe")); err == nil {
		exe = strings.TrimSuffix(exe, " (deleted)")
		if sameTargetPath(exe, targetPath) || sameTargetPath(exe, target) {
			return true
		}
	}
	if data, err := os.ReadFile(filepath.Join(proc, "environ")); err == nil {
		for _, kv := range strings.Split(string(data), "\x00") {
			if p, ok := strings.CutPrefix(kv, "APPIMAGE="); ok && p != "" {
				if sameTargetPath(p, targetPath) || sameTargetPath(p, target) {
					return true
				}
			}
		}
	}
	if data, err := os.ReadFile(filepath.Join(proc, "cmdline")); err == nil {
		args := strings.Split(strings.TrimRight(string(data), "\x00"), "\x00")
		if len(args) > 0 && args[0] != "" && (sameTargetPath(args[0], targetPath) || sameTargetPath(args[0], target)) {
			return true
		}
	}
	return false
}

func sameTargetPath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	a, b = filepath.Clean(a), filepath.Clean(b)
	if a == b {
		return true
	}
	ra, erra := filepath.EvalSymlinks(a)
	rb, errb := filepath.EvalSymlinks(b)
	return erra == nil && errb == nil && ra == rb
}

// relaunch starts the freshly installed AppImage in its own session.
func relaunch(targetPath string) error {
	cmd := exec.Command(targetPath)
	cmd.Dir = filepath.Dir(targetPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// detach puts the helper in its own session so it outlives farrier.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
