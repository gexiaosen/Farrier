// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package appicon

// fileIconPNG extracts an icon from a regular file on platforms without a
// native executable-resource icon reader. On Linux PNG files already
// returned earlier; on macOS .icns/.app bundles never reach here.
func fileIconPNG(string) ([]byte, error) { return nil, ErrNoIcon }
