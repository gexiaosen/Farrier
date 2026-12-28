// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package host

import (
	"bufio"
	"os"
	"strings"
)

// osVersion returns VERSION_ID from /etc/os-release (for example "24.10").
func osVersion() string {
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if v, ok := strings.CutPrefix(line, "VERSION_ID="); ok {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}
