//go:build windows

package windows

import "unsafe"

var (
	pImmGetContext            = lazy(imm32, "ImmGetContext")
	pImmReleaseContext        = lazy(imm32, "ImmReleaseContext")
	pImmGetCompositionStringW = lazy(imm32, "ImmGetCompositionStringW")
	pImmSetCandidateWindow    = lazy(imm32, "ImmSetCandidateWindow")
	pImmSetCompositionWindow  = lazy(imm32, "ImmSetCompositionWindow")
	pImmAssociateContextEx    = lazy(imm32, "ImmAssociateContextEx")
	pImmAssociateContext      = lazy(imm32, "ImmAssociateContext")
)

// maxIMEString bounds a composition or result string in UTF-16 units.
const maxIMEString = 4096

// IMEContext returns a window's input context
// (https://learn.microsoft.com/windows/win32/api/immdev/nf-immdev-immgetcontext).
func IMEContext(h uintptr) uintptr { r, _ := pImmGetContext.Call(h); return r }

// ReleaseIMEContext releases it
// (https://learn.microsoft.com/windows/win32/api/immdev/nf-immdev-immreleasecontext).
func ReleaseIMEContext(h, ctx uintptr) { pImmReleaseContext.Call(h, ctx) }

// IMEString reads a composition string of kind GCS_COMPSTR or GCS_RESULTSTR
// (https://learn.microsoft.com/windows/win32/api/imm/nf-imm-immgetcompositionstringw),
// bounded to maxIMEString units.
func IMEString(ctx uintptr, kind uint32) string {
	n, _ := pImmGetCompositionStringW.Call(ctx, uintptr(kind), 0, 0)
	size := int32(n)
	if size <= 0 || size > maxIMEString*2 {
		return ""
	}
	buf := make([]uint16, size/2+1)
	pImmGetCompositionStringW.Call(ctx, uintptr(kind), ptr(unsafe.Pointer(&buf[0])), uintptr(size))
	return FromUTF16(buf[:size/2])
}

// IMECursor returns the cursor position (GCS_CURSORPOS) in UTF-16 units
// (https://learn.microsoft.com/windows/win32/api/imm/nf-imm-immgetcompositionstringw).
func IMECursor(ctx uintptr) int {
	n, _ := pImmGetCompositionStringW.Call(ctx, GCS_CURSORPOS, 0, 0)
	return int(int16(n))
}

// SetIMEWindows places the composition and candidate windows at a client point
// (https://learn.microsoft.com/windows/win32/api/imm/nf-imm-immsetcandidatewindow).
func SetIMEWindows(ctx uintptr, p Point, caret Rect) {
	cf := CompositionForm{Style: CFS_POINT, Current: p}
	pImmSetCompositionWindow.Call(ctx, ptr(unsafe.Pointer(&cf)))
	cd := CandidateForm{Index: 0, Style: CFS_CANDIDATEPOS, Current: Point{caret.Left, caret.Bottom}}
	pImmSetCandidateWindow.Call(ctx, ptr(unsafe.Pointer(&cd)))
}

// EnableIME attaches (true) or detaches the default input context of a window
// (https://learn.microsoft.com/windows/win32/api/immdev/nf-immdev-immassociatecontextex and ...-immassociatecontext).
func EnableIME(h uintptr, on bool) {
	if on {
		pImmAssociateContextEx.Call(h, 0, IACE_DEFAULT)
	} else {
		pImmAssociateContext.Call(h, 0) // detaches the window's context
	}
}
