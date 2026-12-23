//go:build windows

package windows

import (
	"syscall"
	"time"
	"unsafe"
)

var (
	wtsapi32 = systemLibrary("wtsapi32.dll")

	pPowerCreateRequest   = lazy(kernel32, "PowerCreateRequest")
	pPowerSetRequest      = lazy(kernel32, "PowerSetRequest")
	pPowerClearRequest    = lazy(kernel32, "PowerClearRequest")
	pGetSystemPowerStatus = lazy(kernel32, "GetSystemPowerStatus")
	pGetTickCount         = lazy(kernel32, "GetTickCount")
	pGetLastInputInfo     = lazy(user32, "GetLastInputInfo")
	pWTSRegister          = lazy(wtsapi32, "WTSRegisterSessionNotification")
	pWTSUnregister        = lazy(wtsapi32, "WTSUnRegisterSessionNotification")

	pRegGetValue        = lazy(advapi32, "RegGetValueW")
	pRegOpenKeyEx       = lazy(advapi32, "RegOpenKeyExW")
	pRegQueryInfoKey    = lazy(advapi32, "RegQueryInfoKeyW")
	pRegDeleteKeyEx     = lazy(advapi32, "RegDeleteKeyExW")
	pRegDeleteKeyValue  = lazy(advapi32, "RegDeleteKeyValueW")
	pRegDeleteTree      = lazy(advapi32, "RegDeleteTreeW")
	pRegSetKeyValue     = lazy(advapi32, "RegSetKeyValueW")
	pSHChangeNotify     = lazy(shell32, "SHChangeNotify")
	pSHAddToRecentDocs  = lazy(shell32, "SHAddToRecentDocs")
	pSHGetKnownFolderPt = lazy(shell32, "SHGetKnownFolderPath")
)

// reasonContext is REASON_CONTEXT with its simple string; the padding is the
// rest of the union's larger member
// (https://learn.microsoft.com/windows/win32/api/minwinbase/ns-minwinbase-reason_context).
type reasonContext struct {
	Version uint32
	Flags   uint32
	Reason  *uint16
	_       [2]uintptr
}

// PowerRequest keeps the system, and with display also the screen, from
// sleeping until release is called or the process ends. powercfg /requests
// shows the reason
// (https://learn.microsoft.com/windows/win32/api/winbase/nf-winbase-powercreaterequest).
func PowerRequest(reason string, display bool) (release func() error, err error) {
	u := UTF16(reason)
	c := reasonContext{Flags: 1 /* POWER_REQUEST_CONTEXT_SIMPLE_STRING */, Reason: &u[0]}
	h, e := pPowerCreateRequest.invoke(ref(&c))
	if h == 0 || h == ^uintptr(0) {
		return nil, &LastError{"PowerCreateRequest", e}
	}
	// PowerRequestDisplayRequired is 0, PowerRequestSystemRequired is 1.
	types := []uintptr{1}
	if display {
		types = append(types, 0)
	}
	for _, t := range types {
		if r, e := pPowerSetRequest.Call(h, t); r == 0 {
			pCloseHandle.Call(h)
			return nil, &LastError{"PowerSetRequest", e}
		}
	}
	return func() error {
		for _, t := range types {
			pPowerClearRequest.Call(h, t)
		}
		if r, e := pCloseHandle.Call(h); r == 0 {
			return &LastError{"CloseHandle", e}
		}
		return nil
	}, nil
}

// PowerRequestSupported reports whether the system has power requests.
func PowerRequestSupported() bool { return pPowerCreateRequest.Available() }

// PowerStatus is SYSTEM_POWER_STATUS
// (https://learn.microsoft.com/windows/win32/api/winbase/ns-winbase-system_power_status).
type PowerStatus struct {
	ACLine          uint8 // 0 battery, 1 mains, 255 unknown
	BatteryFlag     uint8 // 128 no battery, 255 unknown
	BatteryPercent  uint8 // 255 unknown
	SystemStatus    uint8
	LifeTime, Total uint32
}

// SystemPowerStatus asks what powers the machine.
func SystemPowerStatus() (s PowerStatus, ok bool) {
	r, _ := pGetSystemPowerStatus.invoke(ref(&s))
	return s, r != 0
}

// IdleTime is how long the session has had no input
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getlastinputinfo).
func IdleTime() (time.Duration, bool) {
	var info struct{ Size, Time uint32 }
	info.Size = uint32(unsafe.Sizeof(info))
	if r, _ := pGetLastInputInfo.invoke(ref(&info)); r == 0 {
		return 0, false
	}
	now, _ := pGetTickCount.Call()
	// Both are 32-bit tick counts, so the difference survives their wrap.
	return time.Duration(uint32(now)-info.Time) * time.Millisecond, true
}

// WatchSession asks for WM_WTSSESSION_CHANGE on the window, or ends that
// (https://learn.microsoft.com/windows/win32/api/wtsapi32/nf-wtsapi32-wtsregistersessionnotification).
func WatchSession(window uintptr, on bool) bool {
	if !on {
		r, _ := pWTSUnregister.Call(window)
		return r != 0
	}
	r, _ := pWTSRegister.Call(window, 0 /* NOTIFY_FOR_THIS_SESSION */)
	return r != 0
}

// ---- registry reads and removals, none of which creates a key ----

// The predefined keys are sign-extended 32-bit values (winreg.h).
const (
	hkeyClassesRoot = ^uintptr(0x7fffffff)
	hkeyCurrentUser = ^uintptr(0x7ffffffe)
)

// maxRegString bounds a string read from the registry, in UTF-16 units.
const maxRegString = 16384

func regValue(root uintptr, key, name string) (string, bool) {
	k, n := UTF16(key), UTF16(name)
	buf := make([]uint16, maxRegString)
	size := uint32(len(buf) * 2)
	// RRF_RT_REG_SZ | RRF_RT_REG_EXPAND_SZ | RRF_NOEXPAND
	// (https://learn.microsoft.com/windows/win32/api/winreg/nf-winreg-reggetvaluew).
	r, _ := pRegGetValue.invoke(val(root), elems(k), elems(n), val(0x10000006), val(0), elems(buf), ref(&size))
	if r != 0 {
		return "", false
	}
	return FromUTF16(buf), true
}

// UserRegString reads a string under HKEY_CURRENT_USER\key; name "" is the
// key's default value.
func UserRegString(key, name string) (string, bool) { return regValue(hkeyCurrentUser, key, name) }

// ClassesRootString reads a string as the shell sees it, the user's and the
// machine's registrations merged.
func ClassesRootString(key, name string) (string, bool) { return regValue(hkeyClassesRoot, key, name) }

// UserRegDeleteValue removes a value under HKEY_CURRENT_USER\key.
func UserRegDeleteValue(key, name string) error {
	k, n := UTF16(key), UTF16(name)
	r, _ := pRegDeleteKeyValue.invoke(val(hkeyCurrentUser), elems(k), elems(n))
	return regResult("RegDeleteKeyValueW", r)
}

// maxRegData bounds a value read whole, in bytes.
const maxRegData = 64 << 10

// UserRegValue reads a value under HKEY_CURRENT_USER\key as its type and
// bytes, unexpanded; ok is false when there is none. A value over 64 KiB is
// an error.
func UserRegValue(key, name string) (kind uint32, data []byte, ok bool, err error) {
	k, n := UTF16(key), UTF16(name)
	buf := make([]byte, maxRegData)
	size := uint32(len(buf))
	// RRF_RT_ANY | RRF_NOEXPAND
	r, _ := pRegGetValue.invoke(val(hkeyCurrentUser), elems(k), elems(n), val(0x1000ffff), ref(&kind), elems(buf), ref(&size))
	if r != 0 || size > maxRegData {
		return 0, nil, false, regResult("RegGetValueW", r)
	}
	return kind, buf[:size], true, nil
}

// UserRegSet writes a value of any type under HKEY_CURRENT_USER\key, making
// the key (https://learn.microsoft.com/windows/win32/api/winreg/nf-winreg-regsetkeyvaluew).
func UserRegSet(key, name string, kind uint32, data []byte) error {
	k, n := UTF16(key), UTF16(name)
	r, _ := pRegSetKeyValue.invoke(val(hkeyCurrentUser), elems(k), elems(n), val(uintptr(kind)), elems(data), val(uintptr(len(data))))
	if r != 0 {
		return &LastError{"RegSetKeyValueW", syscall.Errno(r)}
	}
	return nil
}

// UserRegDeleteTree removes HKEY_CURRENT_USER\key with everything under it.
// A path that ends in a backslash or has an empty part is refused.
func UserRegDeleteTree(key string) error {
	if !removableKey(key) {
		return syscall.EINVAL
	}
	k := UTF16(key)
	r, _ := pRegDeleteTree.invoke(val(hkeyCurrentUser), elems(k))
	return regResult("RegDeleteTreeW", r)
}

// UserRegDeleteEmpty removes HKEY_CURRENT_USER\key when it has neither values
// nor subkeys. A path that ends in a backslash or has an empty part is
// refused.
func UserRegDeleteEmpty(key string) error {
	if !removableKey(key) {
		return syscall.EINVAL
	}
	k := UTF16(key)
	var h uintptr
	r, _ := pRegOpenKeyEx.invoke(val(hkeyCurrentUser), elems(k), val(0), val(0x20019 /* KEY_READ */), ref(&h))
	if r != 0 {
		return regResult("RegOpenKeyExW", r)
	}
	var subkeys, values uint32
	r, _ = pRegQueryInfoKey.invoke(val(h), val(0), val(0), val(0), ref(&subkeys), val(0), val(0), ref(&values), val(0), val(0), val(0), val(0))
	pRegCloseKey.Call(h)
	if r != 0 || subkeys != 0 || values != 0 {
		return regResult("RegQueryInfoKeyW", r)
	}
	r, _ = pRegDeleteKeyEx.invoke(val(hkeyCurrentUser), elems(k), val(0), val(0))
	return regResult("RegDeleteKeyExW", r)
}

// regResult treats what is already gone as removed.
func regResult(fn string, r uintptr) error {
	if r == 0 || syscall.Errno(r) == syscall.ERROR_FILE_NOT_FOUND {
		return nil
	}
	return &LastError{fn, syscall.Errno(r)}
}

// NotifyAssociationsChanged tells the shell that file types or protocols
// changed (https://learn.microsoft.com/windows/win32/shell/fa-file-types).
func NotifyAssociationsChanged() {
	pSHChangeNotify.Call(0x08000000 /* SHCNE_ASSOCCHANGED */, 0 /* SHCNF_IDLIST */, 0, 0)
}

// ---- recent documents ----

// AddToRecentDocs puts a file in the Recent folder and the jump list
// (https://learn.microsoft.com/windows/win32/api/shlobj_core/nf-shlobj_core-shaddtorecentdocs).
func AddToRecentDocs(path string) {
	u := UTF16(path)
	pSHAddToRecentDocs.invoke(val(3 /* SHARD_PATHW */), elems(u))
}

var (
	folderRecent               = GUID{0xAE50C081, 0xEBD2, 0x438A, [8]byte{0x86, 0x55, 0x8A, 0x09, 0x2E, 0x34, 0x98, 0x7A}}
	clsidShellLink             = GUID{0x00021401, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidShellLink               = GUID{0x000214F9, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidPersistFile             = GUID{0x0000010b, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	clsidApplicationDests      = GUID{0x86c14003, 0x4d6b, 0x4ef3, [8]byte{0xa7, 0xb4, 0x05, 0x06, 0x66, 0x3b, 0x2e, 0x68}}
	iidApplicationDestinations = GUID{0x12337d35, 0x94c6, 0x48a0, [8]byte{0xbc, 0xe7, 0x6a, 0x9c, 0x69, 0xd4, 0xd6, 0x00}}
)

// RecentFolder is the user's Recent folder, or "".
func RecentFolder() string {
	var p uintptr
	r, _ := pSHGetKnownFolderPt.invoke(ref(&folderRecent), val(0), val(0), ref(&p))
	// The string is freed whether or not the call succeeded.
	defer pCoTaskMemFree.Call(p)
	if HRESULT(int32(r)).Failed() || p == 0 {
		return ""
	}
	var u []uint16
	for i := range 32768 {
		c := Load[uint16](p + uintptr(i)*2)
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return FromUTF16(u)
}

// ShortcutTarget is the file a .lnk points at, without searching for one that
// moved. The calling thread must be in a COM apartment
// (https://learn.microsoft.com/windows/win32/api/shobjidl_core/nn-shobjidl_core-ishelllinkw).
func ShortcutTarget(lnk string) (string, bool) {
	link, h := CoCreateInstance(&clsidShellLink, &iidShellLink)
	if h.Failed() {
		return "", false
	}
	defer Release(link)
	var file uintptr
	if vtblInvoke(link, 0 /* QueryInterface */, ref(&iidPersistFile), ref(&file)).Failed() {
		return "", false
	}
	defer Release(file)
	name := UTF16(lnk)
	if vtblInvoke(file, 5 /* IPersistFile::Load */, elems(name), val(0)).Failed() {
		return "", false
	}
	buf := make([]uint16, 32768)
	// S_FALSE (1) says the link has no file system path.
	if vtblInvoke(link, 3 /* GetPath */, elems(buf), val(uintptr(len(buf))), val(0), val(0)) != 0 {
		return "", false
	}
	return FromUTF16(buf), true
}

// RemoveJumpListDestinations empties the Recent and Frequent entries of this
// program's jump list. The calling thread must be in a COM apartment
// (https://learn.microsoft.com/windows/win32/api/shobjidl_core/nf-shobjidl_core-iapplicationdestinations-removealldestinations).
func RemoveJumpListDestinations() error {
	d, h := CoCreateInstance(&clsidApplicationDests, &iidApplicationDestinations)
	if h.Failed() {
		return h
	}
	defer Release(d)
	// A program with no jump list yet has nothing to remove.
	if h := vtblInvoke(d, 5); h.Failed() && uint32(h) != 0x80070002 /* file not found */ {
		return h
	}
	return nil
}
