//go:build windows

package windows

import "unsafe"

var (
	pGetDpiForSystem       = lazy(user32, "GetDpiForSystem")
	pDwmGetWindowAttribute = lazy(dwmapi, "DwmGetWindowAttribute")
	pGetSystemMenu         = lazy(user32, "GetSystemMenu")
	pTrackPopupMenu        = lazy(user32, "TrackPopupMenu")
	pGetMessageExtraInfo   = lazy(user32, "GetMessageExtraInfo")
	pGetDesktopWindow      = lazy(user32, "GetDesktopWindow")
)

// Load reads a T from system-owned memory at addr, as in a message's lParam
// that points at a RECT, MINMAXINFO or WINDOWPOS. addr must be non-zero.
func Load[T any](addr uintptr) (v T) {
	if addr == 0 {
		return v
	}
	return *(*T)(ptrAt(addr))
}

// Store writes v to system-owned memory at addr, to answer a message that
// asks the window procedure to fill a structure. addr must be non-zero.
func Store[T any](addr uintptr, v T) {
	if addr == 0 {
		return
	}
	*(*T)(ptrAt(addr)) = v
}

// GetDpiForSystem returns the system DPI, 96 when unavailable
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getdpiforsystem).
func GetDpiForSystem() uint32 {
	if r, _ := pGetDpiForSystem.Call(); r != 0 {
		return uint32(r)
	}
	return 96
}

// DWMWA_EXTENDED_FRAME_BOUNDS is the visible frame attribute.
const DWMWA_EXTENDED_FRAME_BOUNDS = 9

// ExtendedFrameBounds returns the window's visible bounds, without the
// invisible resize border
// (https://learn.microsoft.com/windows/win32/api/dwmapi/nf-dwmapi-dwmgetwindowattribute).
func ExtendedFrameBounds(h uintptr) (Rect, bool) {
	var r Rect
	hr, _ := pDwmGetWindowAttribute.Call(h, DWMWA_EXTENDED_FRAME_BOUNDS, ptr(unsafe.Pointer(&r)), unsafe.Sizeof(r))
	return r, int32(hr) >= 0
}

// ShowSystemMenu opens the window menu at a screen point and returns the
// chosen SC_ command, 0 for none
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-trackpopupmenu).
func ShowSystemMenu(h uintptr, x, y int32) uintptr {
	m, _ := pGetSystemMenu.Call(h, 0)
	if m == 0 {
		return 0
	}
	const tpmReturnCmd, tpmRightButton = 0x0100, 0x0002
	r, _ := pTrackPopupMenu.Call(m, tpmReturnCmd|tpmRightButton, uintptr(x), uintptr(y), 0, h, 0)
	return r
}

// MessageFromTouchOrPen reports whether the mouse message being handled was
// synthesised from touch or pen input
// (https://learn.microsoft.com/windows/win32/tablet/system-events-and-mouse-messages).
func MessageFromTouchOrPen() bool {
	r, _ := pGetMessageExtraInfo.Call()
	return r&0xFFFFFF00 == 0xFF515700
}

// DesktopWindow returns the desktop window handle.
func DesktopWindow() uintptr { r, _ := pGetDesktopWindow.Call(); return r }
