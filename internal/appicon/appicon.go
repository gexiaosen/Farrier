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
	"image"
	"image/png"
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
	// Linux desktop entries resolve to a PNG file (or an icon path) rather
	// than a bundle; return its bytes directly when it already is a PNG.
	// Windows icon paths may be .ico files (parsed below) or .exe files
	// (extracted through Win32 on Windows).
	if st, err := os.Stat(appPath); err == nil && st.Mode().IsRegular() {
		data, rerr := os.ReadFile(appPath)
		if rerr == nil && bytes.HasPrefix(data, pngMagic) {
			return data, nil
		}
		if pngData, ok := icoPNG(data); ok {
			return pngData, nil
		}
		return fileIconPNG(appPath)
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

// icoPNG extracts the largest usable image from a Windows .ico container.
// PNG-compressed entries are returned verbatim; classic 32/24-bit DIB
// entries are converted with their AND mask when the alpha channel is empty.
func icoPNG(data []byte) ([]byte, bool) {
	if len(data) < 6 || binary.LittleEndian.Uint16(data[0:2]) != 0 || binary.LittleEndian.Uint16(data[2:4]) != 1 {
		return nil, false
	}
	count := int(binary.LittleEndian.Uint16(data[4:6]))
	if count <= 0 || count > 256 || len(data) < 6+count*16 {
		return nil, false
	}
	type entry struct {
		w, h, bits int
		off, size  int
	}
	best := entry{w: -1}
	bestScore := -1
	for i := 0; i < count; i++ {
		e := data[6+i*16 : 6+(i+1)*16]
		w, h := int(e[0]), int(e[1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		if w > 256 || h > 256 || w <= 0 || h <= 0 {
			continue
		}
		off := int(binary.LittleEndian.Uint32(e[12:16]))
		size := int(binary.LittleEndian.Uint32(e[8:12]))
		if off < 0 || size <= 0 || off+size > len(data) {
			continue
		}
		bits := int(binary.LittleEndian.Uint16(e[6:8]))
		payload := data[off : off+size]
		score := w*1000 + bits
		if bytes.HasPrefix(payload, pngMagic) {
			score += 100000 // PNG entries are already in the best format.
		}
		if score > bestScore {
			bestScore = score
			best = entry{w: w, h: h, bits: bits, off: off, size: size}
		}
	}
	if best.off <= 0 {
		return nil, false
	}
	payload := data[best.off : best.off+best.size]
	if bytes.HasPrefix(payload, pngMagic) {
		return payload, true
	}
	return icoDIBToPNG(payload, best.w, best.h)
}

func icoDIBToPNG(dib []byte, wantW, wantH int) ([]byte, bool) {
	if len(dib) < 40 {
		return nil, false
	}
	hdrSize := int(binary.LittleEndian.Uint32(dib[0:4]))
	w := int(int32(binary.LittleEndian.Uint32(dib[4:8])))
	h := int(int32(binary.LittleEndian.Uint32(dib[8:12])))
	bits := int(binary.LittleEndian.Uint16(dib[14:16]))
	compression := binary.LittleEndian.Uint32(dib[16:20])
	if hdrSize < 40 || hdrSize > len(dib) || w <= 0 || h == 0 || compression != 0 {
		return nil, false
	}
	if w > 512 || h > 1024 {
		return nil, false
	}
	if wantW > 0 && wantW != w {
		return nil, false
	}
	fullH := h
	if fullH < 0 {
		fullH = -fullH
	}
	pixH := fullH / 2
	if pixH <= 0 || (wantH > 0 && wantH != pixH) {
		return nil, false
	}
	if bits != 32 && bits != 24 {
		return nil, false
	}
	bytesPerPx := bits / 8
	xorStride := ((w*bits + 31) / 32) * 4
	if hdrSize+xorStride*pixH > len(dib) {
		return nil, false
	}
	maskStride := ((w + 31) / 32) * 4
	maskStart := hdrSize + xorStride*pixH
	haveMask := maskStart+maskStride*pixH <= len(dib)
	topDown := h < 0

	rgba := image.NewRGBA(image.Rect(0, 0, w, pixH))
	anyAlpha := false
	for y := 0; y < pixH; y++ {
		srcRow := y
		outRow := pixH - 1 - y
		if topDown {
			srcRow = y
			outRow = y
		}
		row := dib[hdrSize+srcRow*xorStride : hdrSize+(srcRow+1)*xorStride]
		for x := 0; x < w; x++ {
			p := row[x*bytesPerPx:]
			var b, g, r, a byte
			if bits == 32 {
				b, g, r, a = p[0], p[1], p[2], p[3]
				if a != 0 {
					anyAlpha = true
				}
			} else {
				b, g, r, a = p[0], p[1], p[2], 255
			}
			off := rgba.PixOffset(x, outRow)
			rgba.Pix[off], rgba.Pix[off+1], rgba.Pix[off+2], rgba.Pix[off+3] = r, g, b, a
		}
	}
	if !anyAlpha {
		for y := 0; y < pixH; y++ {
			outRow := pixH - 1 - y
			if topDown {
				outRow = y
			}
			for x := 0; x < w; x++ {
				transparent := false
				if haveMask {
					mrow := dib[maskStart+(pixH-1-y)*maskStride : maskStart+(pixH-y)*maskStride]
					transparent = mrow[x/8]&(0x80>>uint(x%8)) != 0
				} else if bits == 32 {
					// No mask and zero alpha: treat as opaque black only if
					// the RGB is entirely zero; otherwise keep opaque.
					off := rgba.PixOffset(x, outRow)
					transparent = rgba.Pix[off] == 0 && rgba.Pix[off+1] == 0 && rgba.Pix[off+2] == 0
				}
				off := rgba.PixOffset(x, outRow)
				if transparent {
					rgba.Pix[off], rgba.Pix[off+1], rgba.Pix[off+2], rgba.Pix[off+3] = 0, 0, 0, 0
				} else {
					rgba.Pix[off+3] = 255
				}
			}
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, rgba); err != nil {
		return nil, false
	}
	return out.Bytes(), true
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
