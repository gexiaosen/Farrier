// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package unpack

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestExtractPortableExe(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "Demo-2.0.0.exe")
	if err := os.WriteFile(src, []byte("MZ\x90\x00old"), 0o644); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(dir, "stage")
	got, err := ExtractApp(src, stage)
	if err != nil {
		t.Fatalf("ExtractApp: %v", err)
	}
	if got != filepath.Join(stage, "Demo-2.0.0.exe") {
		t.Errorf("staged path = %q", got)
	}
	if data, _ := os.ReadFile(got); string(data) != "MZ\x90\x00old" {
		t.Errorf("staged content = %q", data)
	}
}

func TestExtractExeZip(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "Demo-2.0.0-win64.zip")
	writeZip(t, zipPath, map[string]string{
		"Demo/readme.txt":           "hello",
		"Demo/Demo.exe":             "MZ\x90\x00new",
		"Demo/resources/helper.exe": "MZ\x90helper",
	})
	got, err := ExtractApp(zipPath, filepath.Join(dir, "stage"))
	if err != nil {
		t.Fatalf("ExtractApp zip: %v", err)
	}
	if filepath.Base(got) != "Demo.exe" {
		t.Errorf("staged path = %q, want Demo.exe", got)
	}
	if data, _ := os.ReadFile(got); string(data) != "MZ\x90\x00new" {
		t.Errorf("staged content = %q", data)
	}

	// Zip traversal is rejected.
	bad := filepath.Join(dir, "bad.zip")
	writeZip(t, bad, map[string]string{"../evil.exe": "MZevil"})
	if _, err := ExtractApp(bad, filepath.Join(dir, "stage2")); err == nil || !strings.Contains(err.Error(), "unsafe path") {
		t.Errorf("traversal error = %v, want unsafe path", err)
	}
}

func TestExtractRejectsNonExecutable(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "Demo-2.0.0.exe")
	if err := os.WriteFile(src, []byte("not a PE"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ExtractApp(src, filepath.Join(dir, "stage")); err == nil {
		t.Fatal("ExtractApp accepted non-PE data")
	}
}
