// SPDX-License-Identifier: GPL-3.0-or-later

package appicon

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func testPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func icnsWith(t *testing.T, chunks map[string][]byte) []byte {
	t.Helper()
	var body bytes.Buffer
	for _, typ := range []string{"ic09", "ic08", "ic07", "ic11"} {
		p, ok := chunks[typ]
		if !ok {
			continue
		}
		body.WriteString(typ)
		_ = binary.Write(&body, binary.BigEndian, uint32(len(p)+8))
		body.Write(p)
	}
	var buf bytes.Buffer
	buf.WriteString("icns")
	_ = binary.Write(&buf, binary.BigEndian, uint32(body.Len()+8))
	buf.Write(body.Bytes())
	return buf.Bytes()
}

func writeBundle(t *testing.T, plist string, icns []byte) string {
	t.Helper()
	app := filepath.Join(t.TempDir(), "Demo.app")
	res := filepath.Join(app, "Contents", "Resources")
	if err := os.MkdirAll(res, 0o755); err != nil {
		t.Fatal(err)
	}
	if plist != "" {
		if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if icns != nil {
		if err := os.WriteFile(filepath.Join(res, "Demo.icns"), icns, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return app
}

func TestPNGExtractsPreferredChunk(t *testing.T) {
	small := testPNG(t, 64, 64, color.RGBA{255, 0, 0, 255})
	mid := testPNG(t, 128, 128, color.RGBA{0, 255, 0, 255})
	huge := testPNG(t, 512, 512, color.RGBA{0, 0, 255, 255})
	icns := icnsWith(t, map[string][]byte{"ic07": small, "ic08": mid, "ic09": huge})
	app := writeBundle(t, `<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIconFile</key><string>Demo</string></dict></plist>`, icns)
	got, err := PNG(app)
	if err != nil {
		t.Fatalf("PNG: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if img.Bounds().Dx() != 128 {
		t.Fatalf("picked width %d, want 128 (largest PNG chunk at most 256)", img.Bounds().Dx())
	}
}

func TestPNGFallsBackToBundleGlob(t *testing.T) {
	pngData := testPNG(t, 32, 32, color.RGBA{10, 20, 30, 255})
	app := writeBundle(t, `<?xml version="1.0"?><plist version="1.0"><dict></dict></plist>`, icnsWith(t, map[string][]byte{"ic11": pngData}))
	got, err := PNG(app)
	if err != nil {
		t.Fatalf("PNG: %v", err)
	}
	if !bytes.Equal(got, pngData) {
		t.Fatal("returned PNG payload differs from the bundle icon")
	}
}

func TestPNGMissing(t *testing.T) {
	app := writeBundle(t, "", nil)
	if _, err := PNG(app); err == nil {
		t.Fatal("expected ErrNoIcon for a bundle without icons")
	}
	if _, err := PNG(""); err == nil {
		t.Fatal("expected error for an empty path")
	}
}
