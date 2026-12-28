// SPDX-License-Identifier: GPL-3.0-or-later

package scan

import (
	"encoding/binary"
	"testing"
	"unicode/utf16"
)

func buildLnk(t *testing.T, target, icon, args string) []byte {
	t.Helper()
	buf := make([]byte, 76)
	binary.LittleEndian.PutUint32(buf[0:4], 0x4c)
	copy(buf[4:20], []byte{0x01, 0x14, 0x02, 0x00, 0x00, 0x00, 0x00, 0x00, 0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46})
	flags := uint32(0x2 | 0x20 | 0x40 | 0x80) // LinkInfo + Arguments + IconLocation + Unicode
	if target != "" {
		flags |= 0x8 // RelativePath
	}
	binary.LittleEndian.PutUint32(buf[20:24], flags)
	if target != "" {
		tb := utf16Bytes(target)
		li := make([]byte, 0x24+len(tb)+2)
		binary.LittleEndian.PutUint32(li[0:4], uint32(len(li)))
		binary.LittleEndian.PutUint32(li[4:8], 0x24)
		binary.LittleEndian.PutUint32(li[8:12], 0x1)
		binary.LittleEndian.PutUint32(li[16:20], 0x24)
		suffix := 0x24 + len(tb) + 2
		binary.LittleEndian.PutUint32(li[24:28], uint32(suffix))
		binary.LittleEndian.PutUint32(li[28:32], 0x24)
		binary.LittleEndian.PutUint32(li[32:36], uint32(suffix))
		copy(li[0x24:], tb)
		buf = append(buf, li...)
	}
	add := func(s string) {
		units := utf16.Encode([]rune(s))
		var n [2]byte
		binary.LittleEndian.PutUint16(n[:], uint16(len(units)))
		buf = append(buf, n[:]...)
		buf = append(buf, utf16Bytes(s)...)
	}
	add("relative")
	add(args)
	add(icon)
	return buf
}

func utf16Bytes(s string) []byte {
	units := utf16.Encode([]rune(s))
	b := make([]byte, len(units)*2)
	for i, u := range units {
		binary.LittleEndian.PutUint16(b[i*2:], u)
	}
	return b
}

func TestParseShortcut(t *testing.T) {
	data := buildLnk(t, `C:\Program Files\Demo\demo.exe`, `C:\Program Files\Demo\demo.exe,0`, `--flag`)
	sc, ok := ParseShortcut(data, `C:\ProgramData\Microsoft\Windows\Start Menu\Programs\Demo.lnk`)
	if !ok {
		t.Fatal("ParseShortcut failed")
	}
	if sc.Target != `C:\Program Files\Demo\demo.exe` {
		t.Fatalf("target = %q", sc.Target)
	}
	if sc.Arguments != "--flag" {
		t.Fatalf("args = %q", sc.Arguments)
	}
	if got := ResolveShortcutPath(sc, ""); got != `C:\Program Files\Demo\demo.exe` {
		t.Fatalf("resolved = %q", got)
	}
	if got := sc.IconPath(); got != `C:\Program Files\Demo\demo.exe` {
		t.Fatalf("icon = %q", got)
	}
}

func TestParseShortcutRejectsGarbage(t *testing.T) {
	if _, ok := ParseShortcut([]byte("not a lnk"), ""); ok {
		t.Fatal("garbage accepted")
	}
}
