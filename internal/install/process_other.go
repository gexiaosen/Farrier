// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !darwin && !linux && !windows

package install

import (
	"errors"
	"os/exec"
)

func processRunning(int, string) bool { return false }

func RunningPID(string) int { return 0 }

func relaunch(string) error {
	return errors.New("relaunch is not implemented on this platform yet")
}

func detach(*exec.Cmd) {}
