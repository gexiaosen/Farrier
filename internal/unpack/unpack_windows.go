// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package unpack

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gexiaosen/farrier/internal/model"
)

// ExtractForApp picks the staging strategy for the installed app: MSI and
// NSIS installations keep their installer package for the helper to run
// silently, while portable EXEs keep the single-file swap path.
func ExtractForApp(app model.InstalledApp, archivePath, destDir string) (string, error) {
	if app.Format == model.FormatWin32 {
		switch app.InstallKind {
		case model.InstallKindMSI:
			return stageInstaller(archivePath, destDir, ".msi", msiMagic)
		case model.InstallKindNSIS:
			return stageInstaller(archivePath, destDir, ".exe", []byte("MZ"))
		}
	}
	return ExtractApp(archivePath, destDir)
}

var msiMagic = []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}

func stageInstaller(archivePath, destDir, ext string, magic []byte) (string, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if st.IsDir() || st.Size() == 0 {
		return "", errors.New("unpack: installer update is empty")
	}
	head := make([]byte, len(magic))
	if _, err := io.ReadFull(f, head); err != nil || !bytes.Equal(head, magic) {
		kind := "MSI"
		if ext == ".exe" {
			kind = "NSIS"
		}
		return "", fmt.Errorf("unpack: update is not a valid %s installer package", kind)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}
	name := filepath.Base(archivePath)
	if !strings.EqualFold(filepath.Ext(name), ext) {
		name += ext
	}
	dst := filepath.Join(destDir, name)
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
	return dst, nil
}

// ExtractApp stages a Windows portable update for verification and install.
// It accepts a single PE executable (.exe) or a .zip containing one portable
// executable. Installers (MSI/NSIS) are staged by ExtractForApp instead.
func ExtractApp(archivePath, destDir string) (string, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return "", err
	}
	head := make([]byte, 4)
	n, _ := io.ReadFull(f, head)
	f.Close()
	head = head[:n]
	switch {
	case bytes.HasPrefix(head, []byte("MZ")):
		return stageExe(archivePath, destDir)
	case bytes.HasPrefix(head, []byte("PK\x03\x04")):
		return extractExeZip(archivePath, destDir)
	case len(head) == 0:
		return "", errors.New("unpack: update file is empty")
	default:
		return "", errors.New("unpack: Windows updates must be a portable .exe or a .zip containing one")
	}
}

func stageExe(archivePath, destDir string) (string, error) {
	in, err := os.Open(archivePath)
	if err != nil {
		return "", err
	}
	defer in.Close()
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}
	name := filepath.Base(archivePath)
	if !strings.EqualFold(filepath.Ext(name), ".exe") {
		name += ".exe"
	}
	dst := filepath.Join(destDir, name)
	if _, err := os.Lstat(dst); err == nil {
		return "", fmt.Errorf("unpack: %s already exists", dst)
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return "", err
	}
	if err := out.Close(); err != nil {
		os.Remove(dst)
		return "", err
	}
	return dst, nil
}

func extractExeZip(zipPath, destDir string) (string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", fmt.Errorf("unpack zip: %w", err)
	}
	defer zr.Close()
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}
	root := filepath.Clean(destDir)
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() {
			continue
		}
		name := filepath.FromSlash(zf.Name)
		if name == "" || filepath.IsAbs(name) || strings.HasPrefix(name, string(filepath.Separator)) {
			return "", fmt.Errorf("unpack zip: unsafe path %q", zf.Name)
		}
		dst := filepath.Join(root, name)
		rel, err := filepath.Rel(root, dst)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("unpack zip: unsafe path %q", zf.Name)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", err
		}
		rc, err := zf.Open()
		if err != nil {
			return "", err
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			rc.Close()
			return "", err
		}
		_, cerr := io.Copy(out, rc)
		rc.Close()
		if cerr != nil {
			out.Close()
			return "", cerr
		}
		if err := out.Close(); err != nil {
			return "", err
		}
	}
	exe, err := findPortableExe(root)
	if err != nil {
		return "", err
	}
	// Confirm the chosen file really is a PE executable, not just an .exe
	// suffix on a script or document.
	f, err := os.Open(exe)
	if err != nil {
		return "", err
	}
	head := make([]byte, 2)
	_, rerr := io.ReadFull(f, head)
	f.Close()
	if rerr != nil || !bytes.Equal(head, []byte("MZ")) {
		return "", fmt.Errorf("unpack: %s is not a Windows executable", filepath.Base(exe))
	}
	return exe, nil
}

// findPortableExe returns the shallowest .exe inside root. Deeper helper
// binaries (resources, locales, uninstallers) are ignored; if several main
// executables tie at the top level the archive is ambiguous.
func findPortableExe(root string) (string, error) {
	type cand struct {
		path  string
		depth int
	}
	var cands []cand
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil
		}
		depth := 0
		if rel != "." {
			depth = strings.Count(rel, string(filepath.Separator))
		}
		if d.IsDir() {
			if rel != "." && depth >= 3 {
				return filepath.SkipDir
			}
			return nil
		}
		name := strings.ToLower(d.Name())
		if !strings.HasSuffix(name, ".exe") {
			return nil
		}
		if strings.HasPrefix(name, "unins") || strings.HasPrefix(name, "uninstall") || strings.HasPrefix(name, "setup") {
			return nil
		}
		cands = append(cands, cand{path: p, depth: depth})
		return nil
	})
	if len(cands) == 0 {
		return "", errors.New("unpack zip: archive contains no portable .exe")
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].depth != cands[j].depth {
			return cands[i].depth < cands[j].depth
		}
		return cands[i].path < cands[j].path
	})
	best := cands[0].depth
	var top []string
	for _, c := range cands {
		if c.depth == best {
			top = append(top, c.path)
		}
	}
	if len(top) != 1 {
		return "", fmt.Errorf("unpack zip: archive contains %d portable executables at the top level, want exactly 1", len(top))
	}
	return top[0], nil
}
