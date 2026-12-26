// SPDX-License-Identifier: GPL-3.0-or-later

// Package appicon reads the icon of an installed macOS application bundle
// without changing it: it resolves CFBundleIconFile / CFBundleIconName (or
// falls back to the bundle's .icns files) and extracts a PNG payload from
// the ICNS container. Legacy ICNS files without a PNG payload are converted
// with sips on macOS; elsewhere, or when no icon can be read, the caller
// falls back to its own placeholder.
package appicon

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"howett.net/plist"
)

// ErrNoIcon means the bundle has no readable icon.
var ErrNoIcon = errors.New("no app icon found")

// PNG returns the best PNG payload of the application's icon.
func PNG(appPath string) ([]byte, error) {
	if appPath == "" {
		return nil, ErrNoIcon
	}
	for _, icns := range iconCandidates(appPath) {
		data, err := os.ReadFile(icns)
		if err != nil {
			continue
		}
		if png, ok := icnsPNG(data); ok {
			return png, nil
		}
		if png, err := convertWithSips(icns); err == nil {
			return png, nil
		}
	}
	return nil, ErrNoIcon
}

func iconCandidates(appPath string) []string {
	resources := filepath.Join(appPath, "Contents", "Resources")
	var names []string
	if data, err := os.ReadFile(filepath.Join(appPath, "Contents", "Info.plist")); err == nil {
		var info map[string]any
		if _, err := plist.Unmarshal(data, &info); err == nil {
			if s, ok := info["CFBundleIconFile"].(string); ok && strings.TrimSpace(s) != "" {
				names = append(names, icnsName(s))
			}
			if s, ok := info["CFBundleIconName"].(string); ok && strings.TrimSpace(s) != "" {
				names = append(names, icnsName(s))
			}
		}
	}
	names = append(names, "AppIcon.icns")

	seen := map[string]bool{}
	var out []string
	add := func(name string) {
		p := filepath.Join(resources, name)
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, n := range names {
		add(n)
	}
	if entries, err := os.ReadDir(resources); err == nil {
		var found []string
		for _, e := range entries {
			if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".icns") {
				found = append(found, e.Name())
			}
		}
		sort.Strings(found)
		for _, n := range found {
			add(n)
		}
	}
	return out
}

func icnsName(s string) string {
	s = strings.TrimSpace(s)
	if filepath.Ext(s) == "" {
		return s + ".icns"
	}
	return s
}

var pngMagic = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

// icnsPNG returns the PNG payload with the most suitable size from an ICNS
// container: the largest at most 256 pixels wide, else the smallest.
func icnsPNG(data []byte) ([]byte, bool) {
	if len(data) < 8 || string(data[:4]) != "icns" {
		return nil, false
	}
	var best []byte
	bestW := 0
	for off := 8; off+8 <= len(data); {
		size := int(binary.BigEndian.Uint32(data[off+4 : off+8]))
		if size < 8 || off+size > len(data) {
			break
		}
		payload := data[off+8 : off+size]
		off += size
		if len(payload) < 24 || !bytes.HasPrefix(payload, pngMagic) {
			continue
		}
		w := int(binary.BigEndian.Uint32(payload[16:20]))
		if w <= 0 {
			continue
		}
		if best == nil ||
			(w <= 256 && bestW <= 256 && w > bestW) ||
			(w <= 256 && bestW > 256) ||
			(bestW > 256 && w > 256 && w < bestW) {
			best, bestW = payload, w
		}
	}
	return best, best != nil
}

func convertWithSips(icns string) ([]byte, error) {
	if runtime.GOOS != "darwin" {
		return nil, ErrNoIcon
	}
	sips, err := exec.LookPath("sips")
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "farrier-icon-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "icon.png")
	cmd := exec.Command(sips, "-s", "format", "png", "-Z", "256", icns, "--out", out)
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("sips: %w", err)
	}
	return os.ReadFile(out)
}
