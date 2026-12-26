// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package host

import (
	"os"

	"howett.net/plist"
)

func osVersion() string {
	data, err := os.ReadFile("/System/Library/CoreServices/SystemVersion.plist")
	if err != nil {
		return ""
	}
	var v struct {
		ProductVersion string `plist:"ProductVersion"`
	}
	if _, err := plist.Unmarshal(data, &v); err != nil {
		return ""
	}
	return v.ProductVersion
}
