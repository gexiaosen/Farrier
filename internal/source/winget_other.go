// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package source

import "os/exec"

func hideCommandWindow(*exec.Cmd) {}
