//go:build windows

package windows

import (
	"errors"
	"unsafe"
)

// chooseColor is CHOOSECOLORW
// (https://learn.microsoft.com/windows/win32/api/commdlg/ns-commdlg-choosecolorw-r1).
type chooseColor struct {
	Size         uint32
	Owner        uintptr
	Instance     uintptr
	Result       uint32
	CustomColors *[16]uint32
	Flags        uint32
	CustData     uintptr
	Hook         uintptr
	TemplateName uintptr
}

var (
	comdlg32              = systemLibrary("comdlg32.dll")
	pChooseColor          = lazy(comdlg32, "ChooseColorW")
	pCommDlgExtendedError = lazy(comdlg32, "CommDlgExtendedError")
)

// ChooseColor shows the colour dialog with initial, a COLORREF (0x00BBGGRR),
// selected; ok is false when the user cancelled.
func ChooseColor(owner uintptr, initial uint32) (rgb uint32, ok bool, err error) {
	var custom [16]uint32
	for i := range custom {
		custom[i] = 0xFFFFFF
	}
	c := chooseColor{Owner: owner, Result: initial, CustomColors: &custom, Flags: 0x1 | 0x2} // CC_RGBINIT, CC_FULLOPEN
	c.Size = uint32(unsafe.Sizeof(c))
	if r, _ := pChooseColor.invoke(ref(&c)); r == 0 {
		if e, _ := pCommDlgExtendedError.Call(); e != 0 {
			return 0, false, errors.New("windows: the colour dialog failed")
		}
		return 0, false, nil
	}
	return c.Result, true, nil
}
