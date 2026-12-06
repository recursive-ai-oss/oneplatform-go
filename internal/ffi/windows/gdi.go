//go:build windows

package windows

import (
	"syscall"
	"unsafe"
)

var (
	pCreateDIBSection   = lazy(gdi32, "CreateDIBSection")
	pCreateBitmap       = lazy(gdi32, "CreateBitmap")
	pCreateCompatibleDC = lazy(gdi32, "CreateCompatibleDC")
	pSelectObject       = lazy(gdi32, "SelectObject")
	pDeleteObject       = lazy(gdi32, "DeleteObject")
	pDeleteDC           = lazy(gdi32, "DeleteDC")
	pBitBlt             = lazy(gdi32, "BitBlt")
	pGdiFlush           = lazy(gdi32, "GdiFlush")
)

// maxDIBBytes bounds a bitmap handed to GDI (256 MiB, a 8192 x 8192 surface).
const maxDIBBytes = 256 << 20

// DIB is a 32-bit top-down device-independent bitmap selected into a memory
// device context, with its pixels visible as a byte slice.
type DIB struct {
	DC, Bitmap, Old uintptr
	// Pixels is BGRA, Stride bytes per row, top row first. It is system memory
	// that lives until Close.
	Pixels        []byte
	Width, Height int
	Stride        int
}

// CreateDIB makes a 32-bit top-down section and returns its bitmap handle and pixels
// (https://learn.microsoft.com/windows/win32/api/wingdi/nf-wingdi-createdibsection).
func CreateDIB(w, h int) (uintptr, []byte, error) {
	if w <= 0 || h <= 0 || w > 32768 || h > 32768 || w*h*4 > maxDIBBytes {
		return 0, nil, &LastError{"CreateDIBSection", syscall.EINVAL}
	}
	bi := BitmapInfoHeader{Width: int32(w), Height: -int32(h), Planes: 1, Bits: 32, Compression: BI_RGB}
	bi.Size = uint32(unsafe.Sizeof(bi))
	var bits uintptr
	r, e := pCreateDIBSection.Call(0, ptr(unsafe.Pointer(&bi)), DIB_RGB_COLORS, ptr(unsafe.Pointer(&bits)), 0, 0)
	if r == 0 || bits == 0 {
		return 0, nil, &LastError{"CreateDIBSection", e}
	}
	return r, OSBytes(bits, w*h*4), nil
}

// CreateBitmap makes a monochrome bitmap with zeroed bits
// (https://learn.microsoft.com/windows/win32/api/wingdi/nf-wingdi-createbitmap).
func CreateBitmap(w, h int) uintptr {
	r, _ := pCreateBitmap.Call(uintptr(w), uintptr(h), 1, 1, 0)
	return r
}

// NewDIB makes a DIB and a memory DC holding it
// (https://learn.microsoft.com/windows/win32/api/wingdi/nf-wingdi-createcompatibledc).
func NewDIB(w, h int) (*DIB, error) {
	bm, px, err := CreateDIB(w, h)
	if err != nil {
		return nil, err
	}
	dc, _ := pCreateCompatibleDC.Call(0)
	if dc == 0 {
		DeleteObject(bm)
		return nil, &LastError{"CreateCompatibleDC", syscall.EINVAL}
	}
	old, _ := pSelectObject.Call(dc, bm)
	return &DIB{DC: dc, Bitmap: bm, Old: old, Pixels: px, Width: w, Height: h, Stride: w * 4}, nil
}

// Close releases the bitmap and its device context. The Pixels slice is invalid afterwards.
func (d *DIB) Close() {
	if d.DC == 0 {
		return
	}
	pSelectObject.Call(d.DC, d.Old)
	DeleteObject(d.Bitmap)
	pDeleteDC.Call(d.DC)
	d.DC, d.Pixels = 0, nil
}

// DeleteObject frees a GDI object (https://learn.microsoft.com/windows/win32/api/wingdi/nf-wingdi-deleteobject).
func DeleteObject(o uintptr) { pDeleteObject.Call(o) }

// BitBlt copies a rectangle between device contexts with SRCCOPY
// (https://learn.microsoft.com/windows/win32/api/wingdi/nf-wingdi-bitblt).
func BitBlt(dst uintptr, x, y, w, h int, src uintptr, sx, sy int) bool {
	r, _ := pBitBlt.Call(dst, uintptr(x), uintptr(y), uintptr(w), uintptr(h), src, uintptr(sx), uintptr(sy), SRCCOPY)
	return r != 0
}

// GdiFlush finishes batched GDI calls
// (https://learn.microsoft.com/windows/win32/api/wingdi/nf-wingdi-gdiflush).
func GdiFlush() { pGdiFlush.Call() }
