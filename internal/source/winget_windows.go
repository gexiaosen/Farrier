// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package source

import (
	"os/exec"
	"syscall"
)

// hideCommandWindow prevents a console window from flashing when the GUI
// runs winget in the background.
func hideCommandWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
