// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// processImagePath returns the full executable path of pid.
func processImagePath(pid uint32) (string, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil || size == 0 {
		return "", false
	}
	return windows.UTF16ToString(buf[:size]), true
}

func sameExePath(a, b string) bool {
	aa, err := filepath.Abs(a)
	if err != nil {
		aa = filepath.Clean(a)
	}
	bb, err := filepath.Abs(b)
	if err != nil {
		bb = filepath.Clean(b)
	}
	return strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
}

// processRunning reports whether pid is alive and still runs the target
// executable. Windows locks a running .exe, so the helper must wait for it
// to exit before swapping.
func processRunning(pid int, targetPath string) bool {
	if pid <= 0 {
		return false
	}
	exe, ok := processImagePath(uint32(pid))
	return ok && sameExePath(exe, targetPath)
}

// RunningPID returns the pid of a running process whose executable is
// targetPath, or 0 when none is found.
func RunningPID(targetPath string) int {
	if targetPath == "" {
		return 0
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snap)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	self := uint32(os.Getpid())
	for err := windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		pid := entry.ProcessID
		if pid == 0 || pid == self {
			continue
		}
		if exe, ok := processImagePath(pid); ok && sameExePath(exe, targetPath) {
			return int(pid)
		}
	}
	return 0
}

func relaunch(targetPath string) error {
	cmd := exec.Command(targetPath)
	cmd.Dir = filepath.Dir(targetPath)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// detach starts farrier-helper without a console window and in its own
// process group so the GUI/CLI parent can exit while the helper finishes.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW,
	}
}
