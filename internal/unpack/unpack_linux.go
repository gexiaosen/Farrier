// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package unpack

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/gexiaosen/farrier/internal/model"
)

// ExtractApp stages a Linux AppImage for verification and install. An
// AppImage is a single executable file, so staging copies it to destDir and
// makes it executable. Sources without a .AppImage suffix (some JSON feeds
// serve a bare download URL) are accepted when the payload is an ELF file.
func ExtractApp(archivePath, destDir string) (string, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("unpack: %s is not a regular file", archivePath)
	}
	magic := make([]byte, 4)
	if _, err := io.ReadFull(f, magic); err != nil {
		return "", fmt.Errorf("unpack: read %s: %w", archivePath, err)
	}
	if !bytes.Equal(magic, []byte{0x7f, 'E', 'L', 'F'}) {
		return "", errors.New("unpack: Linux updates must be AppImage (ELF) files")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}
	name := filepath.Base(archivePath)
	if !strings.EqualFold(filepath.Ext(name), ".AppImage") {
		name += ".AppImage"
	}
	dst := filepath.Join(destDir, name)
	// destDir is a fresh staging directory, but never overwrite silently.
	if _, err := os.Lstat(dst); err == nil {
		return "", fmt.Errorf("unpack: %s already exists", dst)
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, f); err != nil {
		out.Close()
		os.Remove(dst)
		return "", err
	}
	if err := out.Close(); err != nil {
		os.Remove(dst)
		return "", err
	}
	if err := os.Chmod(dst, 0o755); err != nil {
		os.Remove(dst)
		return "", err
	}
	return dst, nil
}

// ExtractForApp keeps the macOS/Linux archive strategy; Windows installer
// kinds are handled in unpack_windows.go.
func ExtractForApp(app model.InstalledApp, archivePath, destDir string) (string, error) {
	if app.Format == model.FormatWin32 {
		return "", errors.New("unpack: Windows installers can only be prepared on Windows")
	}
	return ExtractApp(archivePath, destDir)
}
