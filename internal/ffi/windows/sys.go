//go:build windows

package windows

import (
	"syscall"
	"unsafe"
)

var (
	pGetModuleHandleW              = lazy(kernel32, "GetModuleHandleW")
	pGetCurrentThreadId            = lazy(kernel32, "GetCurrentThreadId")
	pGlobalAlloc                   = lazy(kernel32, "GlobalAlloc")
	pGlobalFree                    = lazy(kernel32, "GlobalFree")
	pGlobalLock                    = lazy(kernel32, "GlobalLock")
	pGlobalUnlock                  = lazy(kernel32, "GlobalUnlock")
	pGlobalSize                    = lazy(kernel32, "GlobalSize")
	pAttachConsole                 = lazy(kernel32, "AttachConsole")
	pOpenClipboard                 = lazy(user32, "OpenClipboard")
	pCloseClipboard                = lazy(user32, "CloseClipboard")
	pEmptyClipboard                = lazy(user32, "EmptyClipboard")
	pGetClipboardData              = lazy(user32, "GetClipboardData")
	pSetClipboardData              = lazy(user32, "SetClipboardData")
	pEnumClipboardFormats          = lazy(user32, "EnumClipboardFormats")
	pRegisterClipboardFormat       = lazy(user32, "RegisterClipboardFormatW")
	pGetClipboardFormatName        = lazy(user32, "GetClipboardFormatNameW")
	pGetClipboardSequenceNumber    = lazy(user32, "GetClipboardSequenceNumber")
	pGetClipboardOwner             = lazy(user32, "GetClipboardOwner")
	pAddClipboardFormatListener    = lazy(user32, "AddClipboardFormatListener")
	pRemoveClipboardFormatListener = lazy(user32, "RemoveClipboardFormatListener")
)

// ModuleHandle returns the executable's module handle, the HINSTANCE
// (https://learn.microsoft.com/windows/win32/api/libloaderapi/nf-libloaderapi-getmodulehandlew).
func ModuleHandle() uintptr { r, _ := pGetModuleHandleW.Call(0); return r }

// CurrentThreadID returns the calling thread's identifier
// (https://learn.microsoft.com/windows/win32/api/processthreadsapi/nf-processthreadsapi-getcurrentthreadid).
func CurrentThreadID() uint32 { r, _ := pGetCurrentThreadId.Call(); return uint32(r) }

// AttachParentConsole attaches to the parent process's console
// (https://learn.microsoft.com/windows/console/attachconsole). It reports success.
func AttachParentConsole() bool { r, _ := pAttachConsole.Call(^uintptr(0)); return r != 0 }

// maxClipboardBytes bounds one clipboard block read back from the system (64 MiB).
const maxClipboardBytes = 64 << 20

// OpenClipboard opens the clipboard for the window
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-openclipboard).
func OpenClipboard(h uintptr) bool { r, _ := pOpenClipboard.Call(h); return r != 0 }

// CloseClipboard closes it (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-closeclipboard).
func CloseClipboard() { pCloseClipboard.Call() }

// EmptyClipboard takes ownership, clearing it
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-emptyclipboard).
func EmptyClipboard() bool { r, _ := pEmptyClipboard.Call(); return r != 0 }

// ClipboardSequence is the clipboard's change counter
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getclipboardsequencenumber).
func ClipboardSequence() uint32 { r, _ := pGetClipboardSequenceNumber.Call(); return uint32(r) }

// ClipboardOwner returns the window that last emptied the clipboard
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getclipboardowner).
func ClipboardOwner() uintptr { r, _ := pGetClipboardOwner.Call(); return r }

// AddClipboardListener asks for WM_CLIPBOARDUPDATE
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-addclipboardformatlistener).
func AddClipboardListener(h uintptr) bool { r, _ := pAddClipboardFormatListener.Call(h); return r != 0 }

// RemoveClipboardListener undoes AddClipboardListener.
func RemoveClipboardListener(h uintptr) { pRemoveClipboardFormatListener.Call(h) }

// ClipboardFormats lists the formats on the open clipboard
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-enumclipboardformats),
// at most 256.
func ClipboardFormats() []uint32 {
	var out []uint32
	f := uintptr(0)
	for len(out) < 256 {
		f, _ = pEnumClipboardFormats.Call(f)
		if f == 0 {
			break
		}
		out = append(out, uint32(f))
	}
	return out
}

// ClipboardFormatName returns a registered format's name
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getclipboardformatnamew).
func ClipboardFormatName(f uint32) string {
	var b [256]uint16
	n, _ := pGetClipboardFormatName.Call(uintptr(f), ptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	if n == 0 || int(n) > len(b) {
		return ""
	}
	return FromUTF16(b[:n])
}

// RegisterClipboardFormat registers a named format
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-registerclipboardformatw).
func RegisterClipboardFormat(name string) uint32 {
	u := UTF16(name)
	r, _ := pRegisterClipboardFormat.Call(ptr(unsafe.Pointer(&u[0])))
	return uint32(r)
}

// ClipboardBytes copies the open clipboard's block of a format
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getclipboarddata). It
// returns nil when the format is absent or larger than the bound. The
// copy is the only use of the system's memory, which is locked just for it.
func ClipboardBytes(format uint32) []byte {
	h, _ := pGetClipboardData.Call(uintptr(format))
	if h == 0 {
		return nil
	}
	size, _ := pGlobalSize.Call(h)
	if size == 0 || size > maxClipboardBytes {
		return nil
	}
	p, _ := pGlobalLock.Call(h)
	if p == 0 {
		return nil
	}
	out := append([]byte(nil), OSBytes(p, int(size))...)
	pGlobalUnlock.Call(h)
	return out
}

// SetClipboardBytes gives the open clipboard a block for a format. The
// system owns the memory after success
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-setclipboarddata).
func SetClipboardBytes(format uint32, data []byte) bool {
	if len(data) == 0 || len(data) > maxClipboardBytes {
		return false
	}
	h, _ := pGlobalAlloc.Call(GMEM_MOVEABLE, uintptr(len(data)))
	if h == 0 {
		return false
	}
	p, _ := pGlobalLock.Call(h)
	if p == 0 {
		pGlobalFree.Call(h)
		return false
	}
	copy(OSBytes(p, len(data)), data)
	pGlobalUnlock.Call(h)
	if r, _ := pSetClipboardData.Call(uintptr(format), h); r == 0 {
		pGlobalFree.Call(h)
		return false
	}
	return true
}

var _ = syscall.EINVAL
