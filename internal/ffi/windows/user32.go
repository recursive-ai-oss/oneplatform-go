//go:build windows

package windows

import (
	"encoding/binary"
	"syscall"
	"time"
	"unsafe"
)

var (
	pRegisterClassExW              = lazy(user32, "RegisterClassExW")
	pUnregisterClassW              = lazy(user32, "UnregisterClassW")
	pCreateWindowExW               = lazy(user32, "CreateWindowExW")
	pDestroyWindow                 = lazy(user32, "DestroyWindow")
	pDefWindowProcW                = lazy(user32, "DefWindowProcW")
	pGetMessageW                   = lazy(user32, "GetMessageW")
	pPeekMessageW                  = lazy(user32, "PeekMessageW")
	pTranslateMessage              = lazy(user32, "TranslateMessage")
	pDispatchMessageW              = lazy(user32, "DispatchMessageW")
	pPostMessageW                  = lazy(user32, "PostMessageW")
	pSendMessageW                  = lazy(user32, "SendMessageW")
	pPostQuitMessage               = lazy(user32, "PostQuitMessage")
	pShowWindow                    = lazy(user32, "ShowWindow")
	pSetWindowPos                  = lazy(user32, "SetWindowPos")
	pGetWindowRect                 = lazy(user32, "GetWindowRect")
	pGetClientRect                 = lazy(user32, "GetClientRect")
	pClientToScreen                = lazy(user32, "ClientToScreen")
	pScreenToClient                = lazy(user32, "ScreenToClient")
	pAdjustWindowRectExForDpi      = lazy(user32, "AdjustWindowRectExForDpi")
	pSetWindowTextW                = lazy(user32, "SetWindowTextW")
	pGetWindowLongPtrW             = lazy(user32, "GetWindowLongPtrW")
	pSetWindowLongPtrW             = lazy(user32, "SetWindowLongPtrW")
	pSetForegroundWindow           = lazy(user32, "SetForegroundWindow")
	pAllowSetForegroundWindow      = lazy(user32, "AllowSetForegroundWindow")
	pGetForegroundWindow           = lazy(user32, "GetForegroundWindow")
	pSetFocus                      = lazy(user32, "SetFocus")
	pGetFocus                      = lazy(user32, "GetFocus")
	pSetCapture                    = lazy(user32, "SetCapture")
	pReleaseCapture                = lazy(user32, "ReleaseCapture")
	pTrackMouseEvent               = lazy(user32, "TrackMouseEvent")
	pLoadCursorW                   = lazy(user32, "LoadCursorW")
	pSetCursor                     = lazy(user32, "SetCursor")
	pShowCursor                    = lazy(user32, "ShowCursor")
	pGetCursorInfo                 = lazy(user32, "GetCursorInfo")
	pClipCursor                    = lazy(user32, "ClipCursor")
	pGetCursorPos                  = lazy(user32, "GetCursorPos")
	pSetCursorPos                  = lazy(user32, "SetCursorPos")
	pGetDpiForWindow               = lazy(user32, "GetDpiForWindow")
	pSetProcessDpiAwarenessContext = lazy(user32, "SetProcessDpiAwarenessContext")
	pMonitorFromWindow             = lazy(user32, "MonitorFromWindow")
	pGetMonitorInfoW               = lazy(user32, "GetMonitorInfoW")
	pEnumDisplayMonitors           = lazy(user32, "EnumDisplayMonitors")
	pSystemParametersInfoW         = lazy(user32, "SystemParametersInfoW")
	pGetDC                         = lazy(user32, "GetDC")
	pReleaseDC                     = lazy(user32, "ReleaseDC")
	pInvalidateRect                = lazy(user32, "InvalidateRect")
	pBeginPaint                    = lazy(user32, "BeginPaint")
	pEndPaint                      = lazy(user32, "EndPaint")
	pIsZoomed                      = lazy(user32, "IsZoomed")
	pIsIconic                      = lazy(user32, "IsIconic")
	pIsWindow                      = lazy(user32, "IsWindow")
	pGetKeyState                   = lazy(user32, "GetKeyState")
	pGetKeyboardState              = lazy(user32, "GetKeyboardState")
	pToUnicodeEx                   = lazy(user32, "ToUnicodeEx")
	pMapVirtualKeyW                = lazy(user32, "MapVirtualKeyW")
	pGetKeyboardLayout             = lazy(user32, "GetKeyboardLayout")
	pRegisterRawInputDevices       = lazy(user32, "RegisterRawInputDevices")
	pGetRawInputData               = lazy(user32, "GetRawInputData")
	pGetPointerInfo                = lazy(user32, "GetPointerInfo")
	pGetPointerType                = lazy(user32, "GetPointerType")
	pGetPointerTouchInfo           = lazy(user32, "GetPointerTouchInfo")
	pGetPointerPenInfo             = lazy(user32, "GetPointerPenInfo")
	pGetSystemMetrics              = lazy(user32, "GetSystemMetrics")
	pSetLayeredWindowAttributes    = lazy(user32, "SetLayeredWindowAttributes")
	pGetWindowThreadProcessId      = lazy(user32, "GetWindowThreadProcessId")
	pAttachThreadInput             = lazy(user32, "AttachThreadInput")
	pBringWindowToTop              = lazy(user32, "BringWindowToTop")
	pGetClassNameW                 = lazy(user32, "GetClassNameW")
	pGetGUIThreadInfo              = lazy(user32, "GetGUIThreadInfo")
	pSendMessageTimeoutW           = lazy(user32, "SendMessageTimeoutW")
	pCreateIconIndirect            = lazy(user32, "CreateIconIndirect")
	pDestroyIcon                   = lazy(user32, "DestroyIcon")
)

// RegisterClassEx registers a window class
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-registerclassexw)
// and returns its atom, or 0 and the error.
func RegisterClassEx(c *WndClassEx) (uint16, error) {
	// The system may keep a menu name's address, which Go memory cannot offer.
	if c.MenuName != nil {
		return 0, &LastError{"RegisterClassExW", syscall.EINVAL}
	}
	c.Size = uint32(unsafe.Sizeof(*c))
	r, e := pRegisterClassExW.invoke(ref(c))
	if r == 0 {
		return 0, &LastError{"RegisterClassExW", e}
	}
	return uint16(r), nil
}

// UnregisterClass removes a class (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-unregisterclassw).
func UnregisterClass(name *uint16, instance uintptr) {
	pUnregisterClassW.invoke(ref(name), val(instance))
}

// CreateWindowEx creates a window
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-createwindowexw).
// class and title are NUL-terminated UTF-16.
func CreateWindowEx(exStyle uint32, class, title *uint16, style uint32, x, y, w, h int32, parent, menu, instance uintptr) (uintptr, error) {
	r, e := pCreateWindowExW.invoke(val(uintptr(exStyle)), ref(class), ref(title), val(uintptr(style)), val(uintptr(x)), val(uintptr(y)), val(uintptr(w)), val(uintptr(h)), val(parent), val(menu), val(instance), val(0))
	if r == 0 {
		return 0, &LastError{"CreateWindowExW", e}
	}
	return r, nil
}

// DestroyWindow destroys a window of the calling thread
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-destroywindow).
func DestroyWindow(h uintptr) bool { r, _ := pDestroyWindow.Call(h); return r != 0 }

// DefWindowProc is the default window procedure
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-defwindowprocw).
func DefWindowProc(h uintptr, msg uint32, wp, lp uintptr) uintptr {
	r, _ := pDefWindowProcW.Call(h, uintptr(msg), wp, lp)
	return r
}

// NewCallback wraps a window procedure for the system. Each call allocates a
// slot that is never freed, so make few (the runtime allows about 2000).
func NewCallback(f func(h uintptr, msg uint32, wp, lp uintptr) uintptr) uintptr {
	return syscall.NewCallback(func(h uintptr, msg uint32, wp, lp uintptr) uintptr { return f(h, msg, wp, lp) })
}

// GetMessage waits for a message of the calling thread
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getmessagew).
// It returns false when WM_QUIT arrives.
func GetMessage(m *Msg) bool {
	r, _ := pGetMessageW.invoke(ref(m), val(0), val(0), val(0))
	return int32(r) > 0
}

// PeekMessage looks at the thread's queue
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-peekmessagew).
func PeekMessage(m *Msg, remove bool) bool {
	r, _ := pPeekMessageW.invoke(ref(m), val(0), val(0), val(0), val(b2u(remove)))
	return r != 0
}

// TranslateMessage turns key messages into character messages
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-translatemessage).
func TranslateMessage(m *Msg) { pTranslateMessage.invoke(ref(m)) }

// DispatchMessage sends m to its window procedure
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-dispatchmessagew).
func DispatchMessage(m *Msg) { pDispatchMessageW.invoke(ref(m)) }

// PostQuitMessage ends the calling thread's message loop
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-postquitmessage).
func PostQuitMessage(code int) { pPostQuitMessage.Call(uintptr(code)) }

// PostMessage queues a message for a window, from any thread
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-postmessagew).
func PostMessage(h uintptr, msg uint32, wp, lp uintptr) bool {
	r, _ := pPostMessageW.Call(h, uintptr(msg), wp, lp)
	return r != 0
}

// SendMessage sends a message and waits for the window procedure
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-sendmessagew).
func SendMessage(h uintptr, msg uint32, wp, lp uintptr) uintptr {
	r, _ := pSendMessageW.Call(h, uintptr(msg), wp, lp)
	return r
}

// ShowWindow sets a window's show state
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-showwindow).
func ShowWindow(h uintptr, cmd int) bool { r, _ := pShowWindow.Call(h, uintptr(cmd)); return r != 0 }

// SetWindowPos moves, sizes and orders a window
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-setwindowpos).
func SetWindowPos(h, after uintptr, x, y, w, ht int32, flags uint32) bool {
	r, _ := pSetWindowPos.Call(h, after, uintptr(x), uintptr(y), uintptr(w), uintptr(ht), uintptr(flags))
	return r != 0
}

// GetWindowRect returns the window rectangle in screen coordinates, frame included
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getwindowrect).
func GetWindowRect(h uintptr) (Rect, bool) {
	var r Rect
	ok, _ := pGetWindowRect.invoke(val(h), ref(&r))
	return r, ok != 0
}

// GetClientRect returns the client rectangle at the origin
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getclientrect).
func GetClientRect(h uintptr) (Rect, bool) {
	var r Rect
	ok, _ := pGetClientRect.invoke(val(h), ref(&r))
	return r, ok != 0
}

// ClientToScreen converts a client point
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-clienttoscreen).
func ClientToScreen(h uintptr, p Point) Point {
	pCl := p
	pClientToScreen.invoke(val(h), ref(&pCl))
	return pCl
}

// ScreenToClient converts a screen point
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-screentoclient).
func ScreenToClient(h uintptr, p Point) Point {
	pCl := p
	pScreenToClient.invoke(val(h), ref(&pCl))
	return pCl
}

// AdjustWindowRectExForDpi grows a client rectangle to the window rectangle
// for a style at a DPI
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-adjustwindowrectexfordpi).
// Without the entry point (before Windows 10 1607) it falls back to the
// unscaled frame.
func AdjustWindowRectExForDpi(r Rect, style, exStyle uint32, dpi uint32) Rect {
	rr := r
	if pAdjustWindowRectExForDpi.Available() {
		pAdjustWindowRectExForDpi.invoke(ref(&rr), val(uintptr(style)), val(0), val(uintptr(exStyle)), val(uintptr(dpi)))
	}
	return rr
}

// SetWindowText sets the title
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-setwindowtextw).
func SetWindowText(h uintptr, s string) {
	u := UTF16(s)
	pSetWindowTextW.invoke(val(h), elems(u))
}

// GetWindowLongPtr reads a window attribute
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getwindowlongptrw).
func GetWindowLongPtr(h uintptr, index int) uintptr {
	r, _ := pGetWindowLongPtrW.Call(h, uintptr(index))
	return r
}

// SetWindowLongPtr writes a window attribute
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-setwindowlongptrw).
func SetWindowLongPtr(h uintptr, index int, v uintptr) uintptr {
	r, _ := pSetWindowLongPtrW.Call(h, uintptr(index), v)
	return r
}

// SetForegroundWindow asks to bring a window to the foreground
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-setforegroundwindow).
func SetForegroundWindow(h uintptr) bool { r, _ := pSetForegroundWindow.Call(h); return r != 0 }

// AllowSetForegroundWindow lets a process take the foreground
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-allowsetforegroundwindow).
func AllowSetForegroundWindow(pid uint32) bool {
	r, _ := pAllowSetForegroundWindow.Call(uintptr(pid))
	return r != 0
}

// GetForegroundWindow returns the foreground window
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getforegroundwindow).
func GetForegroundWindow() uintptr { r, _ := pGetForegroundWindow.Call(); return r }

// SetFocus gives the keyboard focus to a window of the calling thread
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-setfocus).
func SetFocus(h uintptr) uintptr { r, _ := pSetFocus.Call(h); return r }

// GetFocus returns the window with the keyboard focus on this thread
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getfocus).
func GetFocus() uintptr { r, _ := pGetFocus.Call(); return r }

// BringWindowToTop raises a window
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-bringwindowtotop).
func BringWindowToTop(h uintptr) bool { r, _ := pBringWindowToTop.Call(h); return r != 0 }

// AttachThreadInput joins or separates two threads' input queues
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-attachthreadinput).
func AttachThreadInput(from, to uint32, attach bool) bool {
	r, _ := pAttachThreadInput.Call(uintptr(from), uintptr(to), b2u(attach))
	return r != 0
}

// WindowThreadProcess returns a window's thread and process
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getwindowthreadprocessid).
func WindowThreadProcess(h uintptr) (tid, pid uint32) {
	var p uint32
	t, _ := pGetWindowThreadProcessId.invoke(val(h), ref(&p))
	return uint32(t), p
}

// SetCapture captures the mouse for a window
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-setcapture).
func SetCapture(h uintptr) { pSetCapture.Call(h) }

// ReleaseCapture ends mouse capture
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-releasecapture).
func ReleaseCapture() { pReleaseCapture.Call() }

// TrackMouseLeave asks for WM_MOUSELEAVE
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-trackmouseevent).
func TrackMouseLeave(h uintptr) {
	t := TrackMouseEventData{Size: uint32(unsafe.Sizeof(TrackMouseEventData{})), Flags: TME_LEAVE, HWND: h}
	pTrackMouseEvent.invoke(ref(&t))
}

// LoadCursor loads a system cursor by IDC_ constant
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-loadcursorw).
func LoadCursor(id uintptr) uintptr { r, _ := pLoadCursorW.Call(0, id); return r }

// SetCursor sets the cursor shape; 0 hides it
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-setcursor).
func SetCursor(c uintptr) { pSetCursor.Call(c) }

// ClipCursor confines the cursor to r; nil releases it
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-clipcursor).
func ClipCursor(r *Rect) {
	if r == nil {
		pClipCursor.Call(0)
		return
	}
	pClipCursor.invoke(ref(r))
}

// GetCursorPos returns the cursor in screen coordinates
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getcursorpos).
func GetCursorPos() Point {
	var p Point
	pGetCursorPos.invoke(ref(&p))
	return p
}

// SetCursorPos moves the cursor
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-setcursorpos).
func SetCursorPos(x, y int32) { pSetCursorPos.Call(uintptr(x), uintptr(y)) }

// GetDpiForWindow returns a window's DPI, 0 when unavailable
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getdpiforwindow).
func GetDpiForWindow(h uintptr) uint32 {
	r, _ := pGetDpiForWindow.Call(h)
	return uint32(r)
}

// SetPerMonitorDPIAwareV2 makes the process per-monitor-v2 DPI aware
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-setprocessdpiawarenesscontext).
// It reports false when the awareness was already fixed (by a manifest, say)
// or the system is older than Windows 10 1703.
func SetPerMonitorDPIAwareV2() bool {
	r, _ := pSetProcessDpiAwarenessContext.Call(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)
	return r != 0
}

// MonitorFromWindow returns a window's monitor
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-monitorfromwindow).
func MonitorFromWindow(h uintptr, flags uint32) uintptr {
	r, _ := pMonitorFromWindow.Call(h, uintptr(flags))
	return r
}

// GetMonitorInfo returns a monitor's rectangles
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getmonitorinfow).
func GetMonitorInfo(mon uintptr) (MonitorInfo, bool) {
	mi := MonitorInfo{Size: uint32(unsafe.Sizeof(MonitorInfo{}))}
	r, _ := pGetMonitorInfoW.invoke(val(mon), ref(&mi))
	return mi, r != 0
}

// MonitorInfos lists every monitor with its work area, the primary first
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-enumdisplaymonitors).
func MonitorInfos() []MonitorInfo {
	var out []MonitorInfo
	enumMonitors(func(mon uintptr) bool {
		if mi, ok := GetMonitorInfo(mon); ok && len(out) < 64 {
			out = append(out, mi)
		}
		return true
	})
	for i, m := range out { // MONITORINFOF_PRIMARY is 1
		if m.Flags&1 != 0 && i > 0 {
			out[0], out[i] = out[i], out[0]
			break
		}
	}
	return out
}

// PrimaryWorkArea returns the primary monitor's work area
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-systemparametersinfow, SPI_GETWORKAREA).
func PrimaryWorkArea() Rect {
	var r Rect
	pSystemParametersInfoW.invoke(val(SPI_GETWORKAREA), val(0), ref(&r), val(0))
	return r
}

// GetSystemMetrics reads a system metric
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getsystemmetrics).
func GetSystemMetrics(i int) int { r, _ := pGetSystemMetrics.Call(uintptr(i)); return int(int32(r)) }

// GetDC returns a window's device context
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getdc).
func GetDC(h uintptr) uintptr { r, _ := pGetDC.Call(h); return r }

// ReleaseDC releases a device context from GetDC
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-releasedc).
func ReleaseDC(h, dc uintptr) { pReleaseDC.Call(h, dc) }

// InvalidateRect marks a rectangle (nil for all) for repainting
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-invalidaterect).
func InvalidateRect(h uintptr, r *Rect) {
	if r == nil {
		pInvalidateRect.Call(h, 0, 0)
		return
	}
	pInvalidateRect.invoke(val(h), ref(r), val(0))
}

// BeginPaint starts painting and returns the device context
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-beginpaint).
func BeginPaint(h uintptr, ps *PaintStruct) uintptr {
	r, _ := pBeginPaint.invoke(val(h), ref(ps))
	return r
}

// EndPaint ends painting (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-endpaint).
func EndPaint(h uintptr, ps *PaintStruct) { pEndPaint.invoke(val(h), ref(ps)) }

// IsZoomed reports a maximized window (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-iszoomed).
func IsZoomed(h uintptr) bool { r, _ := pIsZoomed.Call(h); return r != 0 }

// IsIconic reports a minimized window (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-isiconic).
func IsIconic(h uintptr) bool { r, _ := pIsIconic.Call(h); return r != 0 }

// IsWindow reports a live window handle (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-iswindow).
func IsWindow(h uintptr) bool { r, _ := pIsWindow.Call(h); return r != 0 }

// GetKeyState reads a key's state as the thread's queue saw it
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getkeystate):
// the high bit is down, the low bit is toggled.
func GetKeyState(vk int) int16 { r, _ := pGetKeyState.Call(uintptr(vk)); return int16(r) }

// GetKeyboardState fills the 256 key states of the thread
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getkeyboardstate).
func GetKeyboardState(s *[256]byte) bool {
	r, _ := pGetKeyboardState.invoke(elems(s[:]))
	return r != 0
}

// ToUnicodeEx translates a key to text with a layout, without consuming a dead key when flags has bit 2
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-tounicodeex).
// It returns the UTF-16 units and the API's result (negative for a dead key).
func ToUnicodeEx(vk, scan uint32, state *[256]byte, flags uint32, layout uintptr) ([]uint16, int) {
	var buf [16]uint16
	r, _ := pToUnicodeEx.invoke(val(uintptr(vk)), val(uintptr(scan)), elems(state[:]), elems(buf[:]), val(uintptr(len(buf))), val(uintptr(flags)), val(layout))
	n := int(int32(r))
	if n <= 0 || n > len(buf) {
		return nil, n
	}
	return append([]uint16(nil), buf[:n]...), n
}

// MapVirtualKey translates between virtual keys and scan codes
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-mapvirtualkeyw).
func MapVirtualKey(code, mapType uint32) uint32 {
	r, _ := pMapVirtualKeyW.Call(uintptr(code), uintptr(mapType))
	return uint32(r)
}

// GetKeyboardLayout returns the layout of a thread (0 for the caller)
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getkeyboardlayout).
func GetKeyboardLayout(tid uint32) uintptr { r, _ := pGetKeyboardLayout.Call(uintptr(tid)); return r }

// RegisterRawMouse registers (or removes) raw mouse input for a window
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-registerrawinputdevices).
func RegisterRawMouse(h uintptr, on bool) bool {
	d := RawInputDevice{UsagePage: 1, Usage: 2, Target: h}
	if on {
		d.Flags = RIDEV_INPUTSINK
	} else {
		d.Flags = RIDEV_REMOVE
		d.Target = 0
	}
	r, _ := pRegisterRawInputDevices.invoke(ref(&d), val(1), val(unsafe.Sizeof(d)))
	return r != 0
}

// RawMouseDelta reads the relative motion of a WM_INPUT message
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getrawinputdata). ok is
// false for absolute devices (remote desktop, pens) and anything that is not a mouse.
func RawMouseDelta(lparam uintptr) (dx, dy int32, ok bool) {
	// RAWINPUT on 64-bit: RAWINPUTHEADER is 24 bytes; RAWMOUSE follows: flags u16 (+2 pad),
	// buttons u32, rawbuttons u32, lastX i32, lastY i32, extra u32.
	var buf [64]byte
	size := uint32(len(buf))
	r, _ := pGetRawInputData.invoke(val(lparam), val(RID_INPUT), elems(buf[:]), ref(&size), val(24))
	if int32(r) <= 0 || r < 24+24 {
		return 0, 0, false
	}
	if binary.LittleEndian.Uint32(buf[0:]) != RIM_TYPEMOUSE {
		return 0, 0, false
	}
	if binary.LittleEndian.Uint16(buf[24:])&MOUSE_MOVE_ABSOLUTE != 0 {
		return 0, 0, false
	}
	return int32(binary.LittleEndian.Uint32(buf[36:])), int32(binary.LittleEndian.Uint32(buf[40:])), true
}

// PointerKind returns a pointer message's device type, PT_TOUCH, PT_PEN or PT_MOUSE
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getpointertype).
func PointerKind(id uint32) uint32 {
	var t uint32
	if r, _ := pGetPointerType.invoke(val(uintptr(id)), ref(&t)); r == 0 {
		return 0
	}
	return t
}

// GetPointerInfo reads a pointer's common data
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getpointerinfo).
func GetPointerInfo(id uint32) (PointerInfo, bool) {
	var pi PointerInfo
	r, _ := pGetPointerInfo.invoke(val(uintptr(id)), ref(&pi))
	return pi, r != 0
}

// GetPointerTouchInfo reads a touch contact
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getpointertouchinfo).
func GetPointerTouchInfo(id uint32) (PointerTouchInfo, bool) {
	var pi PointerTouchInfo
	r, _ := pGetPointerTouchInfo.invoke(val(uintptr(id)), ref(&pi))
	return pi, r != 0
}

// GetPointerPenInfo reads a pen contact
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getpointerpeninfo).
func GetPointerPenInfo(id uint32) (PointerPenInfo, bool) {
	var pi PointerPenInfo
	r, _ := pGetPointerPenInfo.invoke(val(uintptr(id)), ref(&pi))
	return pi, r != 0
}

// SetLayeredAlpha makes a layered window visible with a constant alpha
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-setlayeredwindowattributes).
func SetLayeredAlpha(h uintptr, alpha byte) bool {
	r, _ := pSetLayeredWindowAttributes.Call(h, 0, uintptr(alpha), LWA_ALPHA)
	return r != 0
}

// ClassName returns a window's class name
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getclassnamew).
func ClassName(h uintptr) string {
	var b [256]uint16
	n, _ := pGetClassNameW.invoke(val(h), elems(b[:]), val(uintptr(len(b))))
	if n == 0 || int(n) > len(b) {
		return ""
	}
	return FromUTF16(b[:n])
}

// CreateIcon builds an icon from BGRA pixels, 4 bytes per pixel, top row first
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-createiconindirect).
func CreateIcon(w, h int, bgra []byte) (uintptr, error) {
	if w <= 0 || h <= 0 || w > 1024 || h > 1024 || len(bgra) < w*h*4 {
		return 0, &LastError{"CreateIconIndirect", syscall.EINVAL}
	}
	color, bits, err := CreateDIB(w, h)
	if err != nil {
		return 0, err
	}
	copy(bits, bgra[:w*h*4])
	mask := CreateBitmap(w, h) // all zero: the alpha channel decides
	type iconInfo struct {
		Icon  uint32
		X, Y  uint32
		Mask  uintptr
		Color uintptr
	}
	ii := iconInfo{Icon: 1, Mask: mask, Color: color}
	r, e := pCreateIconIndirect.invoke(ref(&ii))
	DeleteObject(color)
	DeleteObject(mask)
	if r == 0 {
		return 0, &LastError{"CreateIconIndirect", e}
	}
	return r, nil
}

// DestroyIcon frees an icon (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-destroyicon).
func DestroyIcon(i uintptr) { pDestroyIcon.Call(i) }

// ShowCursor raises (true) or lowers the display counter; the cursor shows
// while the counter is zero or more
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-showcursor).
func ShowCursor(show bool) int { r, _ := pShowCursor.Call(b2u(show)); return int(int32(r)) }

// CursorShowing reports the system's own view of the cursor: whether it is
// showing and which cursor handle it uses
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getcursorinfo).
func CursorShowing() (showing bool, cursor uintptr) {
	ci := struct {
		Size, Flags uint32
		Cursor      uintptr
		Pt          Point
	}{}
	ci.Size = uint32(unsafe.Sizeof(ci))
	if r, _ := pGetCursorInfo.invoke(ref(&ci)); r == 0 {
		return false, 0
	}
	return ci.Flags&1 != 0, ci.Cursor
}

// ForegroundFocus returns the active and the focused window of the thread that
// has the foreground: the focused one is where typed keys go
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getguithreadinfo).
func ForegroundFocus() (active, focus uintptr, ok bool) {
	var info struct {
		Size, Flags                                        uint32
		Active, Focus, Capture, MenuOwner, MoveSize, Caret uintptr
		CaretRect                                          Rect
	}
	info.Size = uint32(unsafe.Sizeof(info))
	r, _ := pGetGUIThreadInfo.invoke(val(0), ref(&info))
	return info.Active, info.Focus, r != 0
}

// Answers reports whether a window's thread handles a message sent to it within
// the time given
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-sendmessagetimeoutw).
func Answers(h uintptr, within time.Duration) bool {
	const wmNull, abortIfHung = 0, 2
	var result uintptr
	r, _ := pSendMessageTimeoutW.invoke(val(h), val(wmNull), val(0), val(0), val(abortIfHung),
		val(uintptr(within.Milliseconds())), ref(&result))
	return r != 0
}
