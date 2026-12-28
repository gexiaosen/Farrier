// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !darwin && !linux && !windows

package unpack

import (
	"errors"

	"github.com/gexiaosen/farrier/internal/model"
)

// ExtractApp is not implemented off macOS yet: Windows (P2) and Linux (P3)
// bring their own archive formats.
func ExtractApp(archivePath, destDir string) (string, error) {
	return "", errors.New("unpacking archives is not implemented on this platform yet")
}

// ExtractForApp is not implemented on other platforms.
func ExtractForApp(app model.InstalledApp, archivePath, destDir string) (string, error) {
	return ExtractApp(archivePath, destDir)
}
