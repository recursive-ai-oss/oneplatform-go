//go:build windows

package windows

import (
	"syscall"
	"unsafe"
)

var (
	shell32  = systemLibrary("shell32.dll")
	advapi32 = systemLibrary("advapi32.dll")
	xinput   = systemLibrary("xinput1_4.dll")

	pShellNotifyIcon        = lazy(shell32, "Shell_NotifyIconW")
	pShellNotifyIconGetRect = lazy(shell32, "Shell_NotifyIconGetRect")
	pShellExecuteEx         = lazy(shell32, "ShellExecuteExW")
	pSHCreateItemFromParse  = lazy(shell32, "SHCreateItemFromParsingName")

	pRegisterHotKey   = lazy(user32, "RegisterHotKey")
	pUnregisterHotKey = lazy(user32, "UnregisterHotKey")
	pCreatePopupMenu  = lazy(user32, "CreatePopupMenu")
	pCreateMenu       = lazy(user32, "CreateMenu")
	pAppendMenu       = lazy(user32, "AppendMenuW")
	pDestroyMenu      = lazy(user32, "DestroyMenu")
	pSetMenu          = lazy(user32, "SetMenu")
	pGetMenu          = lazy(user32, "GetMenu")
	pDrawMenuBar      = lazy(user32, "DrawMenuBar")
	pTrackPopupMenuEx = lazy(user32, "TrackPopupMenuEx")
	pEndMenu          = lazy(user32, "EndMenu")
	pSendInput        = lazy(user32, "SendInput")
	pEnumThreadWins   = lazy(user32, "EnumThreadWindows")
	pPrintWindow      = lazy(user32, "PrintWindow")
	pLoadImage        = lazy(user32, "LoadImageW")
	pEnableWindow     = lazy(user32, "EnableWindow")
	pIsWindowEnabled  = lazy(user32, "IsWindowEnabled")
	pWindowFromPoint  = lazy(user32, "WindowFromPoint")

	pCoCreateInstance = lazy(ole32, "CoCreateInstance")
	pCoTaskMemFree    = lazy(ole32, "CoTaskMemFree")
	pCoUninitialize   = lazy(ole32, "CoUninitialize")

	pRegCreateKeyEx  = lazy(advapi32, "RegCreateKeyExW")
	pRegSetValueEx   = lazy(advapi32, "RegSetValueExW")
	pRegQueryValueEx = lazy(advapi32, "RegQueryValueExW")
	pRegDeleteValue  = lazy(advapi32, "RegDeleteValueW")
	pRegCloseKey     = lazy(advapi32, "RegCloseKey")
	pXInputGetState  = lazy(xinput, "XInputGetState")
	pXInputSetState  = lazy(xinput, "XInputSetState")
)

// Notify-icon message and flag values
// (https://learn.microsoft.com/windows/win32/api/shellapi/ns-shellapi-notifyicondataw).
const (
	NIM_ADD        = 0
	NIM_MODIFY     = 1
	NIM_DELETE     = 2
	NIM_SETVERSION = 4

	NIF_MESSAGE = 0x01
	NIF_ICON    = 0x02
	NIF_TIP     = 0x04
	NIF_STATE   = 0x08
	NIF_INFO    = 0x10
	NIF_SHOWTIP = 0x80

	NIIF_USER    = 0x04
	NIIF_NOSOUND = 0x10

	// NIN_* are the version-4 callback events carried in the low word of lParam.
	NIN_SELECT           = 0x400
	NIN_KEYSELECT        = 0x401
	NIN_BALLOONSHOW      = 0x402
	NIN_BALLOONTIMEOUT   = 0x404
	NIN_BALLOONUSERCLICK = 0x405

	NotifyIconVersion4 = 4
)

// NotifyIconData is NOTIFYICONDATAW as of Windows Vista and later (version 4
// behaviour is selected with NIM_SETVERSION).
type NotifyIconData struct {
	Size            uint32
	Wnd             uintptr
	ID              uint32
	Flags           uint32
	CallbackMessage uint32
	Icon            uintptr
	Tip             [128]uint16
	State           uint32
	StateMask       uint32
	Info            [256]uint16
	Version         uint32
	InfoTitle       [64]uint16
	InfoFlags       uint32
	GuidItem        GUID
	BalloonIcon     uintptr
}

// NewNotifyIconData returns the structure with Size filled in.
func NewNotifyIconData(wnd uintptr, id uint32) *NotifyIconData {
	d := &NotifyIconData{Wnd: wnd, ID: id}
	d.Size = uint32(unsafe.Sizeof(*d))
	return d
}

// SetText copies s, cut to fit, into a fixed UTF-16 field and ends it with a
// NUL. Cutting is by UTF-16 unit, never inside a surrogate pair.
func SetText(dst []uint16, s string) {
	u := UTF16(s) // includes the terminating NUL
	n := len(u) - 1
	if n > len(dst)-1 {
		n = len(dst) - 1
		if n > 0 && u[n-1] >= 0xD800 && u[n-1] < 0xDC00 {
			n--
		}
	}
	for i := range dst {
		dst[i] = 0
	}
	copy(dst, u[:n])
}

// ShellNotifyIcon adds, changes or removes a notification-area icon
// (https://learn.microsoft.com/windows/win32/api/shellapi/nf-shellapi-shell_notifyiconw).
func ShellNotifyIcon(msg uint32, d *NotifyIconData) bool {
	r, _ := pShellNotifyIcon.invoke(val(uintptr(msg)), ref(d))
	return r != 0
}

// NotifyIconRect returns the screen rectangle of one of the program's icons
// (https://learn.microsoft.com/windows/win32/api/shellapi/nf-shellapi-shell_notifyicongetrect).
func NotifyIconRect(wnd uintptr, id uint32) (Rect, bool) {
	type ident struct {
		Size uint32
		Wnd  uintptr
		ID   uint32
		Guid GUID
	}
	i := ident{Wnd: wnd, ID: id}
	i.Size = uint32(unsafe.Sizeof(i))
	var rc Rect
	r, _ := pShellNotifyIconGetRect.invoke(ref(&i), ref(&rc))
	return rc, int32(r) >= 0 && r != 0x80004001 && rc.W() > 0
}

// Hotkey modifier flags and the repeat suppressor
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-registerhotkey).
const (
	MOD_ALT        = 0x1
	MOD_CONTROL    = 0x2
	MOD_SHIFT      = 0x4
	MOD_WIN        = 0x8
	MOD_NOREPEAT   = 0x4000
	WM_HOTKEY      = 0x0312
	ERROR_HOTKEY_A = 1409 // ERROR_HOTKEY_ALREADY_REGISTERED
)

// RegisterHotKey binds a chord to a window of the calling thread.
func RegisterHotKey(h uintptr, id int, mods, vk uint32) error {
	r, e := pRegisterHotKey.Call(h, uintptr(id), uintptr(mods), uintptr(vk))
	if r == 0 {
		return &LastError{"RegisterHotKey", e}
	}
	return nil
}

// UnregisterHotKey releases a chord bound with RegisterHotKey.
func UnregisterHotKey(h uintptr, id int) { pUnregisterHotKey.Call(h, uintptr(id)) }

// Menu flag values (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-appendmenuw).
const (
	MF_STRING    = 0x0
	MF_GRAYED    = 0x1
	MF_CHECKED   = 0x8
	MF_POPUP     = 0x10
	MF_SEPARATOR = 0x800

	TPM_RIGHTBUTTON = 0x2
	TPM_BOTTOMALIGN = 0x20
	TPM_RETURNCMD   = 0x100
	WM_COMMAND      = 0x0111
	WM_NULL         = 0
)

// CreatePopupMenu makes an empty popup menu.
func CreatePopupMenu() uintptr { r, _ := pCreatePopupMenu.Call(); return r }

// CreateMenuBar makes an empty menu bar.
func CreateMenuBar() uintptr { r, _ := pCreateMenu.Call(); return r }

// AppendMenu adds an item; for MF_POPUP, id is the submenu handle.
func AppendMenu(m uintptr, flags uint32, id uintptr, text string) bool {
	var p arg
	if flags&MF_SEPARATOR == 0 {
		p = elems(UTF16(text))
	}
	r, _ := pAppendMenu.invoke(val(m), val(uintptr(flags)), val(id), p)
	return r != 0
}

// DestroyMenu frees a menu and its submenus.
func DestroyMenu(m uintptr) { pDestroyMenu.Call(m) }

// SetMenu assigns a menu bar to a window (0 removes it) and redraws it.
func SetMenu(h, m uintptr) bool { r, _ := pSetMenu.Call(h, m); pDrawMenuBar.Call(h); return r != 0 }

// GetMenu returns the window's menu bar, 0 if none.
func GetMenu(h uintptr) uintptr { r, _ := pGetMenu.Call(h); return r }

// EndMenu closes the popup menu the calling thread is tracking.
func EndMenu() { pEndMenu.Call() }

// TrackPopupMenuEx shows a popup menu and, with TPM_RETURNCMD, returns the
// chosen command id or 0
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-trackpopupmenuex).
func TrackPopupMenuEx(m uintptr, flags uint32, x, y int32, h uintptr) uint32 {
	r, _ := pTrackPopupMenuEx.Call(m, uintptr(flags), uintptr(x), uintptr(y), h, 0)
	return uint32(r)
}

// Input is one INPUT record of SendInput (64-bit layout, 40 bytes).
type Input struct {
	Type uint32
	U    [4]uint64
}

// Input event flags (https://learn.microsoft.com/windows/win32/api/winuser/ns-winuser-mouseinput,
// https://learn.microsoft.com/windows/win32/api/winuser/ns-winuser-keybdinput).
const (
	INPUT_MOUSE    = 0
	INPUT_KEYBOARD = 1

	MOUSEEVENTF_MOVE        = 0x0001
	MOUSEEVENTF_LEFTDOWN    = 0x0002
	MOUSEEVENTF_LEFTUP      = 0x0004
	MOUSEEVENTF_RIGHTDOWN   = 0x0008
	MOUSEEVENTF_RIGHTUP     = 0x0010
	MOUSEEVENTF_MIDDLEDOWN  = 0x0020
	MOUSEEVENTF_MIDDLEUP    = 0x0040
	MOUSEEVENTF_XDOWN       = 0x0080
	MOUSEEVENTF_XUP         = 0x0100
	MOUSEEVENTF_WHEEL       = 0x0800
	MOUSEEVENTF_HWHEEL      = 0x1000
	MOUSEEVENTF_VIRTUALDESK = 0x4000
	MOUSEEVENTF_ABSOLUTE    = 0x8000

	KEYEVENTF_EXTENDEDKEY = 0x1
	KEYEVENTF_KEYUP       = 0x2
	KEYEVENTF_UNICODE     = 0x4
	KEYEVENTF_SCANCODE    = 0x8
)

// MouseInput builds a mouse INPUT record.
func MouseInput(dx, dy int32, data uint32, flags uint32) Input {
	return Input{Type: INPUT_MOUSE, U: [4]uint64{uint64(uint32(dx)) | uint64(uint32(dy))<<32, uint64(data) | uint64(flags)<<32}}
}

// KeyInput builds a keyboard INPUT record.
func KeyInput(vk, scan uint16, flags uint32) Input {
	return Input{Type: INPUT_KEYBOARD, U: [4]uint64{uint64(vk) | uint64(scan)<<16 | uint64(flags)<<32}}
}

// SendInput injects the records into the input stream and returns how many
// the system accepted
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-sendinput).
func SendInput(in []Input) int {
	if len(in) == 0 {
		return 0
	}
	r, _ := pSendInput.invoke(val(uintptr(len(in))), elems(in), val(unsafe.Sizeof(in[0])))
	return int(r)
}

// ShellExecute opens target with the shell's default handler, with the
// "open" verb
// (https://learn.microsoft.com/windows/win32/api/shellapi/nf-shellapi-shellexecuteexw).
func ShellExecute(target string) error {
	type info struct {
		Size       uint32
		Mask       uint32
		Wnd        uintptr
		Verb, File *uint16
		Params     *uint16
		Dir        *uint16
		Show       int32
		Inst       uintptr
		IDList     uintptr
		Class      *uint16
		Key        uintptr
		HotKey     uint32
		Icon       uintptr
		Process    uintptr
	}
	verb, file := UTF16("open"), UTF16(target)
	i := info{Verb: &verb[0], File: &file[0], Show: 1}
	i.Size = uint32(unsafe.Sizeof(i))
	i.Mask = 0x00000100 | 0x00000040 // SEE_MASK_NOASYNC | SEE_MASK_NOCLOSEPROCESS
	r, e := pShellExecuteEx.invoke(ref(&i))
	if r == 0 {
		return &LastError{"ShellExecuteExW", e}
	}
	if i.Process != 0 {
		pCloseHandle.Call(i.Process)
	}
	return nil
}

// EnableWindow enables or disables mouse and keyboard input to a window and
// reports whether it was disabled before
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-enablewindow).
func EnableWindow(h uintptr, on bool) (wasDisabled bool) {
	r, _ := pEnableWindow.Call(h, b2u(on))
	return r != 0
}

// IsWindowEnabled reports whether a window takes mouse and keyboard input
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-iswindowenabled).
func IsWindowEnabled(h uintptr) bool {
	r, _ := pIsWindowEnabled.Call(h)
	return r != 0
}

// WindowFromPoint returns the window at a screen point, passing over hidden
// and disabled ones
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-windowfrompoint).
func WindowFromPoint(p Point) uintptr {
	// A POINT passed by value fills one register on both 64-bit ABIs.
	r, _ := pWindowFromPoint.Call(uintptr(uint64(uint32(p.X)) | uint64(uint32(p.Y))<<32))
	return r
}

// LoadIconFile loads an .ico file as an icon of the given size
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-loadimagew).
func LoadIconFile(path string, size int) uintptr {
	u := UTF16(path)
	const imageIcon, loadFromFile = 1, 0x10
	r, _ := pLoadImage.invoke(val(0), elems(u), val(imageIcon), val(uintptr(size)), val(uintptr(size)), val(loadFromFile))
	return r
}

// PrintWindow renders a window, covered or not, into a device context
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-printwindow).
func PrintWindow(h, dc uintptr, flags uint32) bool {
	r, _ := pPrintWindow.Call(h, dc, uintptr(flags))
	return r != 0
}

// BitBltCapture copies from a screen device context including layered
// windows (SRCCOPY | CAPTUREBLT).
func BitBltCapture(dst uintptr, x, y, w, h int, src uintptr, sx, sy int) bool {
	r, _ := pBitBlt.Call(dst, uintptr(x), uintptr(y), uintptr(w), uintptr(h), src, uintptr(sx), uintptr(sy), SRCCOPY|0x40000000)
	return r != 0
}

// EnumThreadWindows calls f for each top-level window of a thread until f
// returns false.
func EnumThreadWindows(tid uint32, f func(h uintptr) bool) {
	id, done := enumerating(f)
	defer done()
	pEnumThreadWins.Call(uintptr(tid), windowEnum(), id)
}

// ---- COM: file dialogs ----

// Class and interface identifiers of the common file dialogs
// (https://learn.microsoft.com/windows/win32/api/shobjidl_core/nn-shobjidl_core-ifileopendialog).
var (
	CLSID_FileOpenDialog = GUID{0xDC1C5A9C, 0xE88A, 0x4DDE, [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	CLSID_FileSaveDialog = GUID{0xC0B4E2F3, 0xBA21, 0x4773, [8]byte{0x8D, 0xBA, 0x33, 0x5E, 0xC9, 0x46, 0xEB, 0x8B}}
	IID_IFileDialog      = GUID{0x42F85136, 0xDB7E, 0x439C, [8]byte{0x85, 0xF1, 0xE4, 0x07, 0x5D, 0x13, 0x5F, 0xC8}}
	IID_IShellItem       = GUID{0x43826D1E, 0xE718, 0x42EE, [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}
)

// CoCreateInstance makes an in-process COM object
// (https://learn.microsoft.com/windows/win32/api/combaseapi/nf-combaseapi-cocreateinstance).
func CoCreateInstance(clsid, iid *GUID) (uintptr, HRESULT) {
	var out uintptr
	r, _ := pCoCreateInstance.invoke(ref(clsid), val(0), val(1) /* CLSCTX_INPROC_SERVER */, ref(iid), ref(&out))
	return out, HRESULT(int32(r))
}

// CoUninitialize leaves the COM apartment entered by CoInitialize.
func CoUninitialize() { pCoUninitialize.Call() }

// ShellItemFromPath makes an IShellItem for a file system path.
func ShellItemFromPath(path string) (uintptr, HRESULT) {
	u := UTF16(path)
	var out uintptr
	r, _ := pSHCreateItemFromParse.invoke(elems(u), val(0), ref(&IID_IShellItem), ref(&out))
	return out, HRESULT(int32(r))
}

// FilterSpec is COMDLG_FILTERSPEC.
type FilterSpec struct{ Name, Spec *uint16 }

// DialogSetFileTypes calls IFileDialog::SetFileTypes.
func DialogSetFileTypes(dlg uintptr, specs []FilterSpec) HRESULT {
	if len(specs) == 0 {
		return 0
	}
	return vtblInvoke(dlg, 4, val(uintptr(len(specs))), elems(specs))
}

// DialogString calls an IFileDialog method that takes one wide string.
func DialogString(dlg uintptr, index int, s string) HRESULT {
	u := UTF16(s)
	return vtblInvoke(dlg, index, elems(u))
}

// DialogOptions reads and sets IFileDialog options.
func DialogOptions(dlg uintptr, set func(uint32) uint32) HRESULT {
	var o uint32
	if h := vtblInvoke(dlg, 10, ref(&o)); h.Failed() {
		return h
	}
	return VtblCall(dlg, 9, uintptr(set(o)))
}

// ItemPath returns the file system path of an IShellItem and releases the item.
func ItemPath(item uintptr) (string, bool) {
	defer Release(item)
	var p uintptr
	if h := vtblInvoke(item, 5, val(0x80058000) /* SIGDN_FILESYSPATH */, ref(&p)); h.Failed() || p == 0 {
		return "", false
	}
	defer pCoTaskMemFree.Call(p)
	var u []uint16
	for i := 0; i < 32768; i++ {
		c := Load[uint16](p + uintptr(i)*2)
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return FromUTF16(u), true
}

// ItemArrayPaths returns the paths of an IShellItemArray and releases it.
func ItemArrayPaths(arr uintptr) []string {
	defer Release(arr)
	var n uint32
	if h := vtblInvoke(arr, 7, ref(&n)); h.Failed() || n > 4096 {
		return nil
	}
	var out []string
	for i := uint32(0); i < n; i++ {
		var it uintptr
		if h := vtblInvoke(arr, 8, val(uintptr(i)), ref(&it)); h.Failed() {
			continue
		}
		if p, ok := ItemPath(it); ok {
			out = append(out, p)
		}
	}
	return out
}

// DialogResult calls IFileDialog::GetResult and returns the path.
func DialogResult(dlg uintptr) (string, bool) {
	var it uintptr
	if h := vtblInvoke(dlg, 20, ref(&it)); h.Failed() {
		return "", false
	}
	return ItemPath(it)
}

// DialogResults calls IFileOpenDialog::GetResults.
func DialogResults(dlg uintptr) []string {
	// GetResults belongs to IFileOpenDialog; the pointer held is the IFileDialog
	// interface, which has no such slot, so ask the object for the derived one.
	iid := GUID{0xD57C7288, 0xD4AD, 0x4768, [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
	var open uintptr
	if h := vtblInvoke(dlg, 0, ref(&iid), ref(&open)); h.Failed() || open == 0 {
		return nil
	}
	defer Release(open)
	var arr uintptr
	if h := vtblInvoke(open, 27, ref(&arr)); h.Failed() {
		return nil
	}
	return ItemArrayPaths(arr)
}

// DialogSetFolder calls IFileDialog::SetFolder for a path that exists.
func DialogSetFolder(dlg uintptr, path string) {
	it, h := ShellItemFromPath(path)
	if h.Failed() || it == 0 {
		return
	}
	VtblCall(dlg, 12, it)
	Release(it)
}

// ---- registry (autostart) ----

// RegSetString writes a REG_SZ value under HKEY_CURRENT_USER\key
// (https://learn.microsoft.com/windows/win32/api/winreg/nf-winreg-regsetvalueexw).
func RegSetString(key, name, value string) error {
	h, err := regOpen(key)
	if err != nil {
		return err
	}
	defer pRegCloseKey.Call(h)
	n, v := UTF16(name), UTF16(value)
	r, _ := pRegSetValueEx.invoke(val(h), elems(n), val(0), val(1), elems(v), val(uintptr(len(v)*2)))
	if r != 0 {
		return &LastError{"RegSetValueExW", syscall.Errno(r)}
	}
	return nil
}

// RegGetString reads a REG_SZ value; ok is false when it does not exist.
func RegGetString(key, name string) (string, bool) {
	h, err := regOpen(key)
	if err != nil {
		return "", false
	}
	defer pRegCloseKey.Call(h)
	n := UTF16(name)
	var buf [2048]uint16
	size := uint32(len(buf) * 2)
	r, _ := pRegQueryValueEx.invoke(val(h), elems(n), val(0), val(0), elems(buf[:]), ref(&size))
	if r != 0 {
		return "", false
	}
	k := int(size / 2)
	if k > len(buf) {
		k = len(buf)
	}
	for k > 0 && buf[k-1] == 0 {
		k--
	}
	return FromUTF16(buf[:k]), true
}

// RegDelete removes a value; a value that is not there is not an error.
func RegDelete(key, name string) {
	h, err := regOpen(key)
	if err != nil {
		return
	}
	defer pRegCloseKey.Call(h)
	n := UTF16(name)
	pRegDeleteValue.invoke(val(h), elems(n))
}

func regOpen(key string) (uintptr, error) {
	const hkcu = 0x80000001
	k := UTF16(key)
	var h uintptr
	// KEY_READ|KEY_WRITE (winnt.h): KEY_WRITE alone cannot query a value.
	r, _ := pRegCreateKeyEx.invoke(val(hkcu), elems(k), val(0), val(0), val(0), val(0x2001F), val(0), ref(&h), val(0))
	if r != 0 {
		return 0, &LastError{"RegCreateKeyExW", syscall.Errno(r)}
	}
	return h, nil
}

// ---- XInput ----

// XInputState is XINPUT_STATE (https://learn.microsoft.com/windows/win32/api/xinput/ns-xinput-xinput_state).
type XInputState struct {
	Packet         uint32
	Buttons        uint16
	LT, RT         uint8
	LX, LY, RX, RY int16
}

// XInputAvailable reports whether xinput1_4.dll is present.
func XInputAvailable() bool { return pXInputGetState.Available() }

// XInputGetState reads pad index 0-3; ok is false when none is connected
// (ERROR_DEVICE_NOT_CONNECTED).
func XInputGetState(index int) (XInputState, bool) {
	var s XInputState
	r, _ := pXInputGetState.invoke(val(uintptr(index)), ref(&s))
	return s, r == 0
}

// XInputSetState sets the rumble motors, 0 to 65535 each
// (https://learn.microsoft.com/windows/win32/api/xinput/nf-xinput-xinputsetstate).
func XInputSetState(index int, low, high uint16) bool {
	v := [2]uint16{low, high}
	r, _ := pXInputSetState.invoke(val(uintptr(index)), ref(&v))
	return r == 0
}
