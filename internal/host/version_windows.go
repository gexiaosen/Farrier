// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package host

import (
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// osVersion reads the Windows release and build number from the registry,
// e.g. "11 (26100)" or "10 (19045)".
func osVersion() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	build, _, _ := k.GetStringValue("CurrentBuildNumber")
	if build == "" {
		if n, _, err := k.GetIntegerValue("CurrentBuild"); err == nil {
			build = strconv.FormatUint(n, 10)
		}
	}
	if build == "" {
		return ""
	}
	name := "10"
	if major, _, err := k.GetIntegerValue("CurrentMajorVersionNumber"); err == nil && major > 0 {
		name = strconv.FormatUint(major, 10)
	}
	if n, err := strconv.Atoi(strings.TrimSpace(build)); err == nil && n >= 22000 {
		name = "11"
	}
	return fmt.Sprintf("%s (%s)", name, strings.TrimSpace(build))
}
