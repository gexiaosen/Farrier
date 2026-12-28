// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package unpack

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractAppImage(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "download")
	data := append([]byte{0x7f, 'E', 'L', 'F'}, bytes.Repeat([]byte("x"), 128)...)
	if err := os.WriteFile(archive, data, 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "stage")
	got, err := ExtractApp(archive, dest)
	if err != nil {
		t.Fatalf("ExtractApp: %v", err)
	}
	if filepath.Base(got) != "download.AppImage" {
		t.Errorf("staged name = %s, want download.AppImage", got)
	}
	fi, err := os.Stat(got)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o111 == 0 {
		t.Errorf("staged AppImage is not executable: %v", fi.Mode())
	}
	body, _ := os.ReadFile(got)
	if !bytes.Equal(body, data) {
		t.Errorf("staged bytes differ from archive")
	}
}

func TestExtractAppImageRejectsNonELF(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "Demo-2.0.0.AppImage")
	if err := os.WriteFile(archive, []byte("<html>not an appimage</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ExtractApp(archive, filepath.Join(dir, "stage")); err == nil || !strings.Contains(err.Error(), "ELF") {
		t.Fatalf("non-ELF error = %v, want ELF rejection", err)
	}
}

func TestExtractAppImagePreservesAppImageName(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "Demo-2.0.0-x86_64.AppImage")
	data := append([]byte{0x7f, 'E', 'L', 'F'}, 1, 2, 3)
	if err := os.WriteFile(archive, data, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ExtractApp(archive, filepath.Join(dir, "stage"))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(got) != "Demo-2.0.0-x86_64.AppImage" {
		t.Errorf("staged name = %s", filepath.Base(got))
	}
}
