//go:build windows

package windows

import (
	"syscall"
	"unsafe"
)

var (
	pGetAsyncKeyState      = lazy(user32, "GetAsyncKeyState")
	pSetTimer              = lazy(user32, "SetTimer")
	pKillTimer             = lazy(user32, "KillTimer")
	pRegisterWindowMessage = lazy(user32, "RegisterWindowMessageW")
	pLoadIcon              = lazy(user32, "LoadIconW")
	pGetCurrentProcessID   = lazy(kernel32, "GetCurrentProcessId")
)

// KeyDown reports whether a virtual key is physically down right now
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getasynckeystate).
func KeyDown(vk uint16) bool {
	r, _ := pGetAsyncKeyState.Call(uintptr(vk))
	return r&0x8000 != 0
}

// KeyTapped reports whether a virtual key is down now or went down since the
// previous call for it; a tap shorter than the caller's polling interval is
// still seen (the low bit of GetAsyncKeyState, which the documentation warns
// another caller may consume).
func KeyTapped(vk uint16) bool {
	r, _ := pGetAsyncKeyState.Call(uintptr(vk))
	return r&0x8001 != 0
}

// SetTimer starts a repeating timer on a window of the calling thread; the
// window gets WM_TIMER with the id.
func SetTimer(h uintptr, id uintptr, ms uint32) bool {
	r, _ := pSetTimer.Call(h, id, uintptr(ms), 0)
	return r != 0
}

// KillTimer stops a timer started with SetTimer.
func KillTimer(h uintptr, id uintptr) { pKillTimer.Call(h, id) }

// RegisterWindowMessage returns the message number for a name shared between
// processes, such as "TaskbarCreated".
func RegisterWindowMessage(name string) uint32 {
	u := UTF16(name)
	r, _ := pRegisterWindowMessage.Call(ptr(unsafe.Pointer(&u[0])))
	return uint32(r)
}

// DefaultIcon is the system's generic application icon, shared and never freed.
func DefaultIcon() uintptr {
	r, _ := pLoadIcon.Call(0, 32512 /* IDI_APPLICATION */)
	return r
}

// CurrentProcessID returns the process id.
func CurrentProcessID() uint32 { r, _ := pGetCurrentProcessID.Call(); return uint32(r) }

var _ = syscall.EINVAL

var (
	pCreateSolidBrush = lazy(gdi32, "CreateSolidBrush")
	pFillRect         = lazy(user32, "FillRect")
	pFrameRect        = lazy(user32, "FrameRect")
)

// CreateSolidBrush makes a brush of the colour 0x00BBGGRR; free it with DeleteObject.
func CreateSolidBrush(bgr uint32) uintptr { r, _ := pCreateSolidBrush.Call(uintptr(bgr)); return r }

// FillRect fills a rectangle with a brush.
func FillRect(dc uintptr, r Rect, brush uintptr) { pFillRect.Call(dc, ptr(unsafe.Pointer(&r)), brush) }

// FrameRect draws a one-pixel border with a brush.
func FrameRect(dc uintptr, r Rect, brush uintptr) {
	pFrameRect.Call(dc, ptr(unsafe.Pointer(&r)), brush)
}

var (
	pEnumWindows     = lazy(user32, "EnumWindows")
	pIsWindowVisible = lazy(user32, "IsWindowVisible")
)

// EnumWindows calls f for each top-level window until f returns false.
func EnumWindows(f func(h uintptr) bool) {
	cb := syscall.NewCallback(func(h, _ uintptr) uintptr { return b2u(f(h)) })
	pEnumWindows.Call(cb, 0)
}

// IsWindowVisible reports the WS_VISIBLE state of a window and its parents.
func IsWindowVisible(h uintptr) bool { r, _ := pIsWindowVisible.Call(h); return r != 0 }
