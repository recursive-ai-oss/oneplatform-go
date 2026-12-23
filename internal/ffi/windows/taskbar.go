//go:build windows

package windows

import "unsafe"

var (
	clsidTaskbarList = GUID{0x56FDF344, 0xFD6D, 0x11D0, [8]byte{0x95, 0x8A, 0x00, 0x60, 0x97, 0xC9, 0xA0, 0x90}}
	iidTaskbarList3  = GUID{0xEA1AFB91, 0x9E28, 0x4B86, [8]byte{0x90, 0xE9, 0x9E, 0x9F, 0x8A, 0x5E, 0xEF, 0xAF}}
)

// NewTaskbarList makes an initialised ITaskbarList3 on a thread that has
// entered COM; free it with Release
// (https://learn.microsoft.com/windows/win32/api/shobjidl_core/nn-shobjidl_core-itaskbarlist3).
func NewTaskbarList() (uintptr, HRESULT) {
	t, hr := CoCreateInstance(&clsidTaskbarList, &iidTaskbarList3)
	if hr.Failed() {
		return 0, hr
	}
	if hr = VtblCall(t, 3 /* HrInit */); hr.Failed() {
		Release(t)
		return 0, hr
	}
	return t, 0
}

// TaskbarSetProgressState sets a button's TBPF_ state.
func TaskbarSetProgressState(list, hwnd uintptr, flags uint32) HRESULT {
	return VtblCall(list, 10, hwnd, uintptr(flags))
}

// TaskbarSetProgressValue fills a button's bar to done of total.
func TaskbarSetProgressValue(list, hwnd uintptr, done, total uint32) HRESULT {
	// Both are ULONGLONG: one word each, or low and high words on 32 bits.
	if unsafe.Sizeof(uintptr(0)) == 4 {
		return VtblCall(list, 9, hwnd, uintptr(done), 0, uintptr(total), 0)
	}
	return VtblCall(list, 9, hwnd, uintptr(done), uintptr(total))
}

// TaskbarSetOverlayIcon puts an icon on a button, with a text for assistive
// technology; icon 0 removes it. The system keeps its own copy of the icon.
func TaskbarSetOverlayIcon(list, hwnd, icon uintptr, description string) HRESULT {
	return vtblInvoke(list, 18, val(hwnd), val(icon), elems(UTF16(description)))
}
