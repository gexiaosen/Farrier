// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package appicon

import (
	"bytes"
	"image/png"
	"os"
	"testing"
)

// TestPNGWindowsExecutable checks the Win32 icon extraction path against a
// real system executable, so a broken PrivateExtractIconsW call is caught
// on Windows instead of silently falling back to a placeholder.
func TestPNGWindowsExecutable(t *testing.T) {
	path := `C:\Windows\System32\notepad.exe`
	if _, err := os.Stat(path); err != nil {
		t.Skipf("notepad.exe not found: %v", err)
	}
	data, err := PNG(path)
	if err != nil {
		t.Fatalf("PNG(%q): %v", path, err)
	}
	if !bytes.HasPrefix(data, pngMagic) {
		t.Fatalf("icon is not PNG (%d bytes)", len(data))
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode extracted icon: %v", err)
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 || b.Dx() > 256 || b.Dy() > 256 {
		t.Fatalf("unexpected icon bounds: %v", b)
	}
}
