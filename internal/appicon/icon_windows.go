// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package appicon

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32             = windows.NewLazySystemDLL("user32.dll")
	gdi32              = windows.NewLazySystemDLL("gdi32.dll")
	procExtractIcons   = user32.NewProc("PrivateExtractIconsW")
	procDestroyIcon    = user32.NewProc("DestroyIcon")
	procGetIconInfo    = user32.NewProc("GetIconInfo")
	procDrawIconEx     = user32.NewProc("DrawIconEx")
	procGetObjectW     = gdi32.NewProc("GetObjectW")
	procCreateDIBSect  = gdi32.NewProc("CreateDIBSection")
	procCreateCompatDC = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC       = gdi32.NewProc("DeleteDC")
	procSelectObject   = gdi32.NewProc("SelectObject")
	procDeleteObject   = gdi32.NewProc("DeleteObject")
	procGetDIBits      = gdi32.NewProc("GetDIBits")
)

type iconInfo struct {
	fIcon    int32
	xHotspot uint32
	yHotspot uint32
	hbmMask  windows.Handle
	hbmColor windows.Handle
}

type bitmap struct {
	bmType       int32
	bmWidth      int32
	bmHeight     int32
	bmWidthBytes int32
	bmPlanes     uint16
	bmBitsPixel  uint16
	bmBits       uintptr
}

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

type bitmapInfo struct {
	bmiHeader bitmapInfoHeader
	bmiColors [2]uint32
}

// fileIconPNG extracts the largest available icon from a Windows .exe/.dll
// or .ico file using PrivateExtractIconsW (256px first, then common sizes)
// and converts the HICON to PNG.
func fileIconPNG(path string) ([]byte, error) {
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return nil, ErrNoIcon
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	utf16Path, err := windows.UTF16PtrFromString(abs)
	if err != nil {
		return nil, ErrNoIcon
	}
	for _, size := range []int32{256, 64, 48, 32, 16} {
		var hicon windows.Handle
		var iconID uint32
		r, _, _ := procExtractIcons.Call(
			uintptr(unsafe.Pointer(utf16Path)),
			0,
			uintptr(size),
			uintptr(size),
			uintptr(unsafe.Pointer(&hicon)),
			uintptr(unsafe.Pointer(&iconID)),
			1,
			0,
		)
		if r == 0 || hicon == 0 {
			continue
		}
		pngData, convErr := hiconPNG(hicon)
		procDestroyIcon.Call(uintptr(hicon))
		if convErr == nil && len(pngData) > 0 {
			return pngData, nil
		}
	}
	return nil, ErrNoIcon
}

func hiconPNG(hicon windows.Handle) ([]byte, error) {
	var ii iconInfo
	ok, _, _ := procGetIconInfo.Call(uintptr(hicon), uintptr(unsafe.Pointer(&ii)))
	if ok == 0 {
		return nil, ErrNoIcon
	}
	if ii.hbmColor != 0 {
		defer procDeleteObject.Call(uintptr(ii.hbmColor))
	}
	if ii.hbmMask != 0 {
		defer procDeleteObject.Call(uintptr(ii.hbmMask))
	}
	if ii.hbmColor == 0 {
		return nil, ErrNoIcon
	}
	var bm bitmap
	if r, _, _ := procGetObjectW.Call(uintptr(ii.hbmColor), unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm))); r == 0 || bm.bmWidth <= 0 || bm.bmHeight <= 0 {
		return nil, ErrNoIcon
	}
	w, h := int(bm.bmWidth), int(bm.bmHeight)
	if w > 1024 || h > 1024 {
		return nil, ErrNoIcon
	}
	hdc, _, _ := procCreateCompatDC.Call(0)
	if hdc == 0 {
		return nil, ErrNoIcon
	}
	defer procDeleteDC.Call(hdc)

	bmi := bitmapInfo{bmiHeader: bitmapInfoHeader{
		biSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		biWidth:       int32(w),
		biHeight:      -int32(h), // top-down pixels
		biPlanes:      1,
		biBitCount:    32,
		biCompression: 0, // BI_RGB
	}}
	var bits unsafe.Pointer
	hbmp, _, _ := procCreateDIBSect.Call(hdc, uintptr(unsafe.Pointer(&bmi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hbmp == 0 || bits == nil {
		return nil, ErrNoIcon
	}
	defer procDeleteObject.Call(hbmp)
	old, _, _ := procSelectObject.Call(hdc, hbmp)
	if old != 0 {
		defer procSelectObject.Call(hdc, old)
	}
	// DI_NORMAL = 0x0003
	r, _, _ := procDrawIconEx.Call(hdc, 0, 0, uintptr(hicon), uintptr(w), uintptr(h), 0, 0, 3)
	if r == 0 {
		return nil, ErrNoIcon
	}
	raw := unsafe.Slice((*byte)(bits), w*h*4)
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	anyAlpha := false
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			si := (y*w + x) * 4
			b, g, rr, a := raw[si], raw[si+1], raw[si+2], raw[si+3]
			if a != 0 {
				anyAlpha = true
			}
			di := img.PixOffset(x, y)
			img.Pix[di], img.Pix[di+1], img.Pix[di+2], img.Pix[di+3] = rr, g, b, a
		}
	}
	if !anyAlpha && ii.hbmMask != 0 {
		applyIconMask(img, hdc, ii.hbmMask, w, h)
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// applyIconMask rebuilds transparency from the monochrome AND mask when the
// colour bitmap has no alpha channel at all (classic HICON icons).
func applyIconMask(img *image.NRGBA, hdc uintptr, mask windows.Handle, w, h int) {
	stride := ((w + 31) / 32) * 4
	buf := make([]byte, stride*h)
	mi := bitmapInfo{
		bmiHeader: bitmapInfoHeader{
			biSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
			biWidth:       int32(w),
			biHeight:      int32(h), // bottom-up for GetDIBits
			biPlanes:      1,
			biBitCount:    1,
			biCompression: 0,
		},
		bmiColors: [2]uint32{0, 0xFFFFFF},
	}
	r, _, _ := procGetDIBits.Call(hdc, uintptr(mask), 0, uintptr(h),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&mi)), 0)
	if r == 0 {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				di := img.PixOffset(x, y)
				if img.Pix[di+3] == 0 {
					img.Pix[di+3] = 255
				}
			}
		}
		return
	}
	for y := 0; y < h; y++ {
		mrow := buf[(h-1-y)*stride : (h-y)*stride]
		for x := 0; x < w; x++ {
			di := img.PixOffset(x, y)
			if mrow[x/8]&(0x80>>uint(x%8)) != 0 {
				img.Pix[di], img.Pix[di+1], img.Pix[di+2], img.Pix[di+3] = 0, 0, 0, 0
			} else {
				img.Pix[di+3] = 255
			}
		}
	}
}
