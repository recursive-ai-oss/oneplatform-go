//go:build windows

package windows

import (
	"unsafe"
)

var (
	shcore             = systemLibrary("shcore.dll")
	pGetDpiForMonitor  = lazy(shcore, "GetDpiForMonitor")
	pGetMonitorInfoExW = lazy(user32, "GetMonitorInfoW")
)

// Monitor describes one display.
type Monitor struct {
	Handle  uintptr
	Name    string // the device name, for example \\.\DISPLAY1
	Bounds  Rect
	Work    Rect
	Primary bool
	// DPI is the effective dpi (96 at 100 % scale).
	DPI uint32
}

// Monitors lists the displays, the primary first, with device names and
// effective dpi
// (https://learn.microsoft.com/windows/win32/api/winuser/ns-winuser-monitorinfoexw,
// https://learn.microsoft.com/windows/win32/api/shellscalingapi/nf-shellscalingapi-getdpiformonitor).
func Monitors() []Monitor {
	type infoEx struct {
		MonitorInfo
		Device [32]uint16
	}
	var out []Monitor
	enumMonitors(func(mon uintptr) bool {
		if len(out) >= 64 {
			return false
		}
		var mi infoEx
		mi.Size = uint32(unsafe.Sizeof(mi))
		if r, _ := pGetMonitorInfoExW.invoke(val(mon), ref(&mi)); r == 0 {
			return true
		}
		var dx, dy uint32
		dpi := uint32(96)
		if r, _ := pGetDpiForMonitor.invoke(val(mon), val(0) /* MDT_EFFECTIVE_DPI */, ref(&dx), ref(&dy)); r == 0 && dx > 0 {
			dpi = dx
		}
		out = append(out, Monitor{Handle: mon, Name: FromUTF16(mi.Device[:]), Bounds: mi.Monitor, Work: mi.Work, Primary: mi.Flags&1 != 0, DPI: dpi})
		return true
	})
	for i, m := range out {
		if m.Primary && i > 0 {
			out[0], out[i] = out[i], out[0]
			break
		}
	}
	return out
}
