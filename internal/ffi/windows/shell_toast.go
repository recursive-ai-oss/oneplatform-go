//go:build windows

package windows

import (
	"errors"
	"sync/atomic"
	"syscall"
	"unsafe"
)

var (
	combase                = syscall.NewLazyDLL("combase.dll")
	pRoInitialize          = lazy(combase, "RoInitialize")
	pRoGetActivationFactry = lazy(combase, "RoGetActivationFactory")
	pWindowsCreateString   = lazy(combase, "WindowsCreateString")
	pWindowsDeleteString   = lazy(combase, "WindowsDeleteString")
	pGetCurPkgFullName     = lazy(kernel32, "GetCurrentPackageFullName")
	pGetCurPkgFamilyName   = lazy(kernel32, "GetCurrentPackageFamilyName")
)

// escape forces what pin is given onto the heap, so its address stays valid
// during a system call; unlike a plain global it is safe from any goroutine,
// which the toast calls (made from whatever thread shows a notification) need.
var escape atomic.Value

// pin returns p as the word the system receives, keeping the value on the heap.
func pin(p unsafe.Pointer) uintptr {
	escape.Store(p)
	return uintptr(p)
}

// appModelNoPackage is APPMODEL_ERROR_NO_PACKAGE, the answer of the package
// queries for a process without identity
// (https://learn.microsoft.com/windows/win32/api/appmodel/nf-appmodel-getcurrentpackagefullname).
const appModelNoPackage = 15700

func packageString(p Proc) (string, bool) {
	var n uint32
	// The result is a 32-bit LONG: the upper half of the register is undefined.
	r, _ := p.Call(pin(unsafe.Pointer(&n)), 0)
	r = uintptr(uint32(r))
	if r == appModelNoPackage || n == 0 || n > 4096 {
		return "", false
	}
	buf := make([]uint16, n)
	r, _ = p.Call(pin(unsafe.Pointer(&n)), pin(unsafe.Pointer(&buf[0])))
	if uint32(r) != 0 {
		return "", false
	}
	return FromUTF16(buf), true
}

// CurrentPackage reports the package identity of the calling process: its full
// name and family name, and false for an unpackaged process
// (https://learn.microsoft.com/windows/win32/api/appmodel/nf-appmodel-getcurrentpackagefamilyname).
func CurrentPackage() (fullName, familyName string, packaged bool) {
	if !pGetCurPkgFullName.Available() {
		return "", "", false
	}
	full, ok := packageString(pGetCurPkgFullName)
	if !ok {
		return "", "", false
	}
	family, _ := packageString(pGetCurPkgFamilyName)
	return full, family, true
}

// IIDs and vtable slots of Windows.UI.Notifications, counted after the six
// IInspectable methods
// (https://learn.microsoft.com/uwp/api/windows.ui.notifications.toastnotificationmanager,
// https://learn.microsoft.com/uwp/api/windows.ui.notifications.toastnotifier).
var (
	iidToastManagerStatics   = GUID{0x50AC103F, 0xD235, 0x4598, [8]byte{0xBB, 0xEF, 0x98, 0xFE, 0x4D, 0x1A, 0x3A, 0xD4}}
	slotCreateToastNotifier  = 6
	slotToastNotifierSetting = 8
)

// ToastSettings are the names of Windows.UI.Notifications.NotificationSetting.
var toastSettings = [...]string{"Enabled", "DisabledForApplication", "DisabledForUser", "DisabledByGroupPolicy", "DisabledByManifest"}

// ToastSetting reads whether Windows lets the calling packaged application show
// toast notifications, as the name of the NotificationSetting value
// (Enabled, DisabledForApplication, DisabledForUser, DisabledByGroupPolicy or
// DisabledByManifest). An unpackaged process has no notifier: the error says so.
func ToastSetting() (string, error) {
	if !pRoGetActivationFactry.Available() {
		return "", ErrNotFound
	}
	pRoInitialize.Call(1) // RO_INIT_MULTITHREADED; already-initialised is fine
	class := UTF16("Windows.UI.Notifications.ToastNotificationManager")
	var hs uintptr
	if r, _ := pWindowsCreateString.Call(pin(unsafe.Pointer(&class[0])), uintptr(len(class)-1), pin(unsafe.Pointer(&hs))); int32(r) != 0 {
		return "", HRESULT(int32(r))
	}
	defer pWindowsDeleteString.Call(hs)
	var statics uintptr
	if r, _ := pRoGetActivationFactry.Call(hs, pin(unsafe.Pointer(&iidToastManagerStatics)), pin(unsafe.Pointer(&statics))); int32(r) < 0 {
		return "", HRESULT(int32(r))
	}
	defer Release(statics)
	var notifier uintptr
	if hr := VtblCall(statics, slotCreateToastNotifier, pin(unsafe.Pointer(&notifier))); hr.Failed() {
		return "", hr
	}
	defer Release(notifier)
	var setting int32
	if hr := VtblCall(notifier, slotToastNotifierSetting, pin(unsafe.Pointer(&setting))); hr.Failed() {
		return "", hr
	}
	if setting < 0 || int(setting) >= len(toastSettings) {
		return "", errors.New("windows: unknown NotificationSetting")
	}
	return toastSettings[setting], nil
}
