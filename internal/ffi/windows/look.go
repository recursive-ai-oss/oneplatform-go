//go:build windows

package windows

import (
	"unsafe"
)

var (
	pRegOpenRead               = lazy(advapi32, "RegOpenKeyExW")
	pRegReadValue              = lazy(advapi32, "RegQueryValueExW")
	pRegReadClose              = lazy(advapi32, "RegCloseKey")
	pGetSysColor               = lazy(user32, "GetSysColor")
	pDwmGetColorizationColor   = lazy(dwmapi, "DwmGetColorizationColor")
	pChangeWindowMessageFilter = lazy(user32, "ChangeWindowMessageFilterEx")
)

// RegReadString reads a REG_SZ value under HKEY_CURRENT_USER\key without
// creating anything; ok is false when there is none.
func RegReadString(key, name string) (string, bool) {
	const hkcu, keyRead, regSz = 0x80000001, 0x20019, 1
	var h uintptr
	if r, _ := pRegOpenRead.invoke(val(hkcu), elems(UTF16(key)), val(0), val(keyRead), ref(&h)); r != 0 {
		return "", false
	}
	defer pRegReadClose.Call(h)
	var kind uint32
	var buf [64]uint16
	size := uint32(len(buf) * 2)
	if r, _ := pRegReadValue.invoke(val(h), elems(UTF16(name)), val(0), ref(&kind), elems(buf[:]), ref(&size)); r != 0 || kind != regSz {
		return "", false
	}
	n := min(int(size/2), len(buf))
	for n > 0 && buf[n-1] == 0 {
		n--
	}
	return FromUTF16(buf[:n]), true
}

// RegGetDWORD reads a REG_DWORD value under HKEY_CURRENT_USER\key without
// creating anything; ok is false when there is none
// (https://learn.microsoft.com/windows/win32/api/winreg/nf-winreg-regqueryvalueexw).
func RegGetDWORD(key, name string) (uint32, bool) {
	const hkcu, keyRead, regDword = 0x80000001, 0x20019, 4
	var h uintptr
	if r, _ := pRegOpenRead.invoke(val(hkcu), elems(UTF16(key)), val(0), val(keyRead), ref(&h)); r != 0 {
		return 0, false
	}
	defer pRegReadClose.Call(h)
	var kind, v uint32
	size := uint32(unsafe.Sizeof(v))
	r, _ := pRegReadValue.invoke(val(h), elems(UTF16(name)), val(0), ref(&kind), ref(&v), ref(&size))
	return v, r == 0 && kind == regDword && size == 4
}

// ClientAreaAnimation is SPI_GETCLIENTAREAANIMATION: false when the user turned
// animations off
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-systemparametersinfow).
func ClientAreaAnimation() (on, ok bool) {
	var v int32
	r, _ := pSystemParametersInfoW.invoke(val(0x1042), val(0), ref(&v), val(0))
	return v != 0, r != 0
}

// HighContrast reports SPI_GETHIGHCONTRAST's HCF_HIGHCONTRASTON
// (https://learn.microsoft.com/windows/win32/api/winuser/ns-winuser-highcontrastw).
func HighContrast() bool {
	var hc struct {
		Size, Flags uint32
		Scheme      uintptr
	}
	hc.Size = uint32(unsafe.Sizeof(hc))
	r, _ := pSystemParametersInfoW.invoke(val(0x42), val(unsafe.Sizeof(hc)), ref(&hc), val(0))
	return r != 0 && hc.Flags&1 != 0
}

// SysColor is GetSysColor: a system colour as 0x00BBGGRR
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getsyscolor).
func SysColor(index int) uint32 {
	r, _ := pGetSysColor.Call(uintptr(index))
	return uint32(r)
}

// ColorizationColor is the window manager's accent as 0xAARRGGBB
// (https://learn.microsoft.com/windows/win32/api/dwmapi/nf-dwmapi-dwmgetcolorizationcolor).
func ColorizationColor() (uint32, bool) {
	var c uint32
	var opaque int32
	hr, _ := pDwmGetColorizationColor.invoke(ref(&c), ref(&opaque))
	return c, pDwmGetColorizationColor.Available() && int32(hr) >= 0
}

// AllowMessage lets a process of lower privilege, such as the shell, send msg
// to a window of an elevated one
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-changewindowmessagefilterex).
func AllowMessage(h uintptr, msg uint32) {
	pChangeWindowMessageFilter.Call(h, uintptr(msg), 1 /* MSGFLT_ALLOW */, 0)
}
