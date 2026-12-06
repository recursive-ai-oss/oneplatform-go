//go:build windows

package windows

import (
	"sync"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// wmSetText is WM_SETTEXT (https://learn.microsoft.com/windows/win32/winmsg/wm-settext).
const wmSetText = 0x000C

// wmGetObject is WM_GETOBJECT, sent when an accessibility client asks a window
// for an object (https://learn.microsoft.com/windows/win32/winauto/wm-getobject-message-sample).
const wmGetObject = 0x003D

// getObjectHooks holds each window's UI Automation handler, by window handle.
var getObjectHooks sync.Map // uintptr -> func(wparam, lparam uintptr) (uintptr, bool)

// titles holds each hooked window's title as of its last WM_SETTEXT, so UI
// Automation's threads can read it without waiting on the window's thread.
var titles sync.Map // uintptr -> string

// UIATitle returns the window's title without waiting on the loop thread. It
// is current for a window with a handler installed.
func (w *win) UIATitle() string {
	if t, ok := titles.Load(w.hwnd); ok {
		return t.(string)
	}
	return ""
}

// titleChanged records the title a WM_SETTEXT carries.
func (w *win) titleChanged(lp uintptr) {
	if _, ok := getObjectHooks.Load(w.hwnd); !ok {
		return
	}
	if t, ok := w32.ReadWString(lp, 4096); ok {
		titles.Store(w.hwnd, t)
	}
}

// SetGetObject installs fn to answer the window's WM_GETOBJECT messages; nil
// removes it. fn runs on the window's thread.
func (w *win) SetGetObject(fn func(wparam, lparam uintptr) (uintptr, bool)) {
	if fn == nil {
		getObjectHooks.Delete(w.hwnd)
		titles.Delete(w.hwnd)
		return
	}
	var t string
	if !w.b.do(func() { t = w.title }) {
		return
	}
	titles.Store(w.hwnd, t)
	getObjectHooks.Store(w.hwnd, fn)
}

// getObject runs the window's handler, if any.
func (w *win) getObject(wp, lp uintptr) (uintptr, bool) {
	if f, ok := getObjectHooks.Load(w.hwnd); ok {
		return f.(func(uintptr, uintptr) (uintptr, bool))(wp, lp)
	}
	return 0, false
}

// OnThread runs f on the window's thread, the one that answers WM_GETOBJECT,
// and waits for it; false when the loop has ended.
func (w *win) OnThread(f func()) bool { return w.b.do(f) }
