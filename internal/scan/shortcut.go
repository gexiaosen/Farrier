// SPDX-License-Identifier: GPL-3.0-or-later

package scan

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Shortcut is the part of a Windows .lnk file Farrier needs: where it points
// and which icon it asks Explorer to show.
type Shortcut struct {
	Target       string
	RelativePath string
	Arguments    string
	WorkingDir   string
	IconLocation string
}

// ParseShortcut parses an MS-SHLLINK shell link. Paths are returned as stored
// in the file; ResolveShortcutPath turns them into a usable absolute path.
func ParseShortcut(data []byte, lnkPath string) (Shortcut, bool) {
	if len(data) < 76 || binary.LittleEndian.Uint32(data[0:4]) != 0x4c {
		return Shortcut{}, false
	}
	// CLSID 00021401-0000-0000-C000-000000000046
	clsid := []byte{0x01, 0x14, 0x02, 0x00, 0x00, 0x00, 0x00, 0x00,
		0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}
	for i, b := range clsid {
		if data[4+i] != b {
			return Shortcut{}, false
		}
	}
	flags := binary.LittleEndian.Uint32(data[20:24])
	off := 76
	if flags&0x1 != 0 { // HasLinkTargetIDList
		if off+2 > len(data) {
			return Shortcut{}, false
		}
		n := int(binary.LittleEndian.Uint16(data[off : off+2]))
		off += 2 + n
		if off > len(data) {
			return Shortcut{}, false
		}
	}
	var sc Shortcut
	var linkInfoTarget string
	if flags&0x2 != 0 && off+4 <= len(data) { // HasLinkInfo
		size := int(binary.LittleEndian.Uint32(data[off : off+4]))
		if size >= 28 && off+size <= len(data) {
			li := data[off : off+size]
			liFlags := binary.LittleEndian.Uint32(li[8:12])
			headerSize := int(binary.LittleEndian.Uint32(li[4:8]))
			localOff := int(binary.LittleEndian.Uint32(li[16:20]))
			suffixOff := int(binary.LittleEndian.Uint32(li[24:28]))
			localUni, suffixUni := 0, 0
			if headerSize >= 0x24 && len(li) >= 0x24 {
				localUni = int(binary.LittleEndian.Uint32(li[28:32]))
				suffixUni = int(binary.LittleEndian.Uint32(li[32:36]))
			}
			if liFlags&0x1 != 0 {
				base := cStringAt(li, localUni, true)
				if base == "" {
					base = cStringAt(li, localOff, false)
				}
				suffix := cStringAt(li, suffixUni, true)
				if suffix == "" {
					suffix = cStringAt(li, suffixOff, false)
				}
				linkInfoTarget = joinShortcutPath(base, suffix)
			}
			off += size
		} else {
			return Shortcut{}, false
		}
	}
	unicode := flags&0x80 != 0
	readString := func() string {
		if off+2 > len(data) {
			return ""
		}
		count := int(binary.LittleEndian.Uint16(data[off : off+2]))
		off += 2
		if unicode {
			n := count * 2
			if n < 0 || off+n > len(data) {
				return ""
			}
			raw := data[off : off+n]
			off += n
			units := make([]uint16, 0, count)
			for i := 0; i+1 < len(raw); i += 2 {
				units = append(units, binary.LittleEndian.Uint16(raw[i:i+2]))
			}
			return strings.TrimSpace(string(utf16.Decode(units)))
		}
		if count < 0 || off+count > len(data) {
			return ""
		}
		raw := data[off : off+count]
		off += count
		return strings.TrimSpace(decodeANSI(raw))
	}
	if flags&0x4 != 0 { // HasName
		_ = readString()
	}
	if flags&0x8 != 0 { // HasRelativePath
		sc.RelativePath = readString()
	}
	if flags&0x10 != 0 { // HasWorkingDir
		sc.WorkingDir = readString()
	}
	if flags&0x20 != 0 { // HasArguments
		sc.Arguments = readString()
	}
	if flags&0x40 != 0 { // HasIconLocation
		sc.IconLocation = readString()
	}
	// EnvironmentVariableDataBlock is optional; use its target as a last
	// resort when LinkInfo was absent (common for MSI-advertised shortcuts).
	if envTarget := envBlockTarget(data[off:]); envTarget != "" && linkInfoTarget == "" {
		linkInfoTarget = envTarget
	}
	sc.Target = linkInfoTarget
	return sc, true
}

// ResolveShortcutPath returns the shortcut's absolute target path, trying the
// LinkInfo base path first and the relative path second.
func ResolveShortcutPath(sc Shortcut, lnkPath string) string {
	clean := func(p string) string {
		p = strings.TrimSpace(strings.Trim(p, `"`))
		if p == "" {
			return ""
		}
		p = os.ExpandEnv(p)
		if filepath.IsAbs(p) {
			return filepath.Clean(p)
		}
		if lnkPath != "" {
			return filepath.Clean(filepath.Join(filepath.Dir(lnkPath), p))
		}
		return filepath.Clean(p)
	}
	if p := clean(sc.Target); p != "" {
		return p
	}
	if p := clean(sc.RelativePath); p != "" {
		return p
	}
	return ""
}

// IconPath returns the standalone file named by IconLocation (without ",0").
// IconLocation routinely points at the target .exe itself; that is fine.
func (sc Shortcut) IconPath() string {
	raw := strings.TrimSpace(sc.IconLocation)
	if raw == "" {
		return ""
	}
	if i := strings.LastIndex(raw, ","); i > 0 {
		if _, err := strconv.Atoi(strings.TrimSpace(raw[i+1:])); err == nil {
			raw = strings.TrimSpace(raw[:i])
		}
	}
	return strings.Trim(strings.TrimSpace(raw), `"`)
}

func joinShortcutPath(base, suffix string) string {
	base = strings.TrimSpace(strings.TrimRight(base, `\`))
	suffix = strings.TrimSpace(strings.TrimLeft(suffix, `\`))
	if base == "" {
		return ""
	}
	if suffix == "" {
		return base
	}
	return base + `\` + suffix
}

func cStringAt(block []byte, off int, unicode bool) string {
	if off <= 0 || off >= len(block) {
		return ""
	}
	if unicode {
		var units []uint16
		for i := off; i+1 < len(block); i += 2 {
			u := binary.LittleEndian.Uint16(block[i : i+2])
			if u == 0 {
				break
			}
			units = append(units, u)
		}
		return strings.TrimSpace(string(utf16.Decode(units)))
	}
	end := off
	for end < len(block) && block[end] != 0 {
		end++
	}
	return strings.TrimSpace(decodeANSI(block[off:end]))
}

func decodeANSI(raw []byte) string {
	// Modern Windows .lnk files set IsUnicode for non-ASCII paths; for the
	// ANSI fallback keep ASCII intact and map Latin-1 bytes losslessly.
	var b strings.Builder
	for _, c := range raw {
		b.WriteRune(rune(c))
	}
	return b.String()
}

func envBlockTarget(tail []byte) string {
	for off := 0; off+8 <= len(tail); {
		size := int(binary.LittleEndian.Uint32(tail[off : off+4]))
		sig := binary.LittleEndian.Uint32(tail[off+4 : off+8])
		if size < 8 || off+size > len(tail) {
			break
		}
		if sig == 0xA0000001 && size >= 8+260+520 {
			raw := tail[off+8+260 : off+8+260+520]
			var units []uint16
			for i := 0; i+1 < len(raw); i += 2 {
				u := binary.LittleEndian.Uint16(raw[i : i+2])
				if u == 0 {
					break
				}
				units = append(units, u)
			}
			if s := strings.TrimSpace(string(utf16.Decode(units))); s != "" {
				return s
			}
		}
		off += size
	}
	return ""
}
