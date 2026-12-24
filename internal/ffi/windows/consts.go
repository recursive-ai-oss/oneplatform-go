//go:build windows

package windows

// Window styles (https://learn.microsoft.com/windows/win32/winmsg/window-styles).
const (
	WS_POPUP            = 0x80000000
	WS_CAPTION          = 0x00C00000
	WS_SYSMENU          = 0x00080000
	WS_THICKFRAME       = 0x00040000
	WS_MINIMIZEBOX      = 0x00020000
	WS_MAXIMIZEBOX      = 0x00010000
	WS_VISIBLE          = 0x10000000
	WS_CLIPCHILDREN     = 0x02000000
	WS_CLIPSIBLINGS     = 0x04000000
	WS_OVERLAPPEDWINDOW = WS_CAPTION | WS_SYSMENU | WS_THICKFRAME | WS_MINIMIZEBOX | WS_MAXIMIZEBOX
)

// Extended window styles (https://learn.microsoft.com/windows/win32/winmsg/extended-window-styles).
const (
	WS_EX_TOPMOST     = 0x00000008
	WS_EX_TRANSPARENT = 0x00000020
	WS_EX_TOOLWINDOW  = 0x00000080
	WS_EX_APPWINDOW   = 0x00040000
	WS_EX_LAYERED     = 0x00080000
	WS_EX_NOACTIVATE  = 0x08000000
)

// GetWindowLong indexes (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-getwindowlongptrw).
const (
	GWL_STYLE     = -16
	GWL_EXSTYLE   = -20
	GWLP_USERDATA = -21
)

// ShowWindow commands (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-showwindow).
const (
	SW_HIDE            = 0
	SW_SHOWNORMAL      = 1
	SW_SHOWMINIMIZED   = 2
	SW_MAXIMIZE        = 3
	SW_SHOWNOACTIVATE  = 4
	SW_SHOW            = 5
	SW_MINIMIZE        = 6
	SW_SHOWMINNOACTIVE = 7
	SW_SHOWNA          = 8
	SW_RESTORE         = 9
)

// SetWindowPos flags (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-setwindowpos).
const (
	SWP_NOSIZE       = 0x0001
	SWP_NOMOVE       = 0x0002
	SWP_NOZORDER     = 0x0004
	SWP_NOACTIVATE   = 0x0010
	SWP_FRAMECHANGED = 0x0020
	SWP_SHOWWINDOW   = 0x0040
)

// Special HWND values for SetWindowPos's insert-after argument.
const (
	HWND_TOP       = 0
	HWND_TOPMOST   = ^uintptr(0) // (HWND)-1
	HWND_NOTOPMOST = ^uintptr(1) // (HWND)-2
	HWND_MESSAGE   = ^uintptr(2) // (HWND)-3
)

// Window messages (https://learn.microsoft.com/windows/win32/winmsg/about-messages-and-message-queues).
const (
	WM_CREATE                = 0x0001
	WM_DESTROY               = 0x0002
	WM_MOVE                  = 0x0003
	WM_SIZE                  = 0x0005
	WM_ACTIVATE              = 0x0006
	WM_SETFOCUS              = 0x0007
	WM_KILLFOCUS             = 0x0008
	WM_PAINT                 = 0x000F
	WM_CLOSE                 = 0x0010
	WM_QUIT                  = 0x0012
	WM_ERASEBKGND            = 0x0014
	WM_SHOWWINDOW            = 0x0018
	WM_ACTIVATEAPP           = 0x001C
	WM_SETCURSOR             = 0x0020
	WM_MOUSEACTIVATE         = 0x0021
	WM_GETMINMAXINFO         = 0x0024
	WM_WINDOWPOSCHANGING     = 0x0046
	WM_WINDOWPOSCHANGED      = 0x0047
	WM_NCCALCSIZE            = 0x0083
	WM_NCHITTEST             = 0x0084
	WM_NCLBUTTONDOWN         = 0x00A1
	WM_INPUT                 = 0x00FF
	WM_KEYDOWN               = 0x0100
	WM_KEYUP                 = 0x0101
	WM_CHAR                  = 0x0102
	WM_DEADCHAR              = 0x0103
	WM_SYSKEYDOWN            = 0x0104
	WM_SYSKEYUP              = 0x0105
	WM_SYSCHAR               = 0x0106
	WM_UNICHAR               = 0x0109
	WM_IME_STARTCOMPOSITION  = 0x010D
	WM_IME_ENDCOMPOSITION    = 0x010E
	WM_IME_COMPOSITION       = 0x010F
	WM_SYSCOMMAND            = 0x0112
	WM_MOUSEMOVE             = 0x0200
	WM_LBUTTONDOWN           = 0x0201
	WM_LBUTTONUP             = 0x0202
	WM_RBUTTONDOWN           = 0x0204
	WM_RBUTTONUP             = 0x0205
	WM_MBUTTONDOWN           = 0x0207
	WM_MBUTTONUP             = 0x0208
	WM_MOUSEWHEEL            = 0x020A
	WM_XBUTTONDOWN           = 0x020B
	WM_XBUTTONUP             = 0x020C
	WM_MOUSEHWHEEL           = 0x020E
	WM_POINTERUPDATE         = 0x0245
	WM_POINTERDOWN           = 0x0246
	WM_POINTERUP             = 0x0247
	WM_POINTERENTER          = 0x0249
	WM_POINTERLEAVE          = 0x024A
	WM_POINTERCAPTURECHANGED = 0x024C
	WM_ENTERSIZEMOVE         = 0x0231
	WM_EXITSIZEMOVE          = 0x0232
	WM_CAPTURECHANGED        = 0x0215
	WM_MOUSELEAVE            = 0x02A3
	WM_DPICHANGED            = 0x02E0
	WM_APP                   = 0x8000
)

// Hit-test results and system commands.
const (
	HTCLIENT       = 1
	HTCAPTION      = 2
	HTLEFT         = 10
	HTRIGHT        = 11
	HTTOP          = 12
	HTTOPLEFT      = 13
	HTTOPRIGHT     = 14
	HTBOTTOM       = 15
	HTBOTTOMLEFT   = 16
	HTBOTTOMRIGHT  = 17
	SC_SIZE        = 0xF000
	SC_MOVE        = 0xF010
	SC_KEYMENU     = 0xF100
	SC_MAXIMIZE    = 0xF030
	SC_RESTORE     = 0xF120
	SIZE_RESTORED  = 0
	SIZE_MINIMIZED = 1
	SIZE_MAXIMIZED = 2
	WA_INACTIVE    = 0
	MA_NOACTIVATE  = 3
)

// PeekMessage options.
const (
	PM_NOREMOVE = 0
	PM_REMOVE   = 1
)

// Class styles and system resource identifiers.
const (
	CS_HREDRAW      = 0x0002
	CS_VREDRAW      = 0x0001
	CS_OWNDC        = 0x0020
	IDC_ARROW       = 32512
	IDC_IBEAM       = 32513
	IDC_WAIT        = 32514
	IDC_CROSS       = 32515
	IDC_SIZENWSE    = 32642
	IDC_SIZENESW    = 32643
	IDC_SIZEWE      = 32644
	IDC_SIZENS      = 32645
	IDC_SIZEALL     = 32646
	IDC_NO          = 32648
	IDC_HAND        = 32649
	IDC_APPSTARTING = 32650
	IDC_HELP        = 32651
)

// Clipboard formats and memory flags.
const (
	CF_UNICODETEXT = 13
	GMEM_MOVEABLE  = 0x0002
)

// Pointer flags and types (https://learn.microsoft.com/windows/win32/inputmsg/pointer-flags-contants).
const (
	PT_POINTER             = 1
	PT_TOUCH               = 2
	PT_PEN                 = 3
	PT_MOUSE               = 4
	POINTER_FLAG_INCONTACT = 0x00000004
	POINTER_FLAG_PRIMARY   = 0x00002000
	POINTER_FLAG_CANCELED  = 0x00008000
	POINTER_FLAG_DOWN      = 0x00010000
	POINTER_FLAG_UPDATE    = 0x00020000
	POINTER_FLAG_UP        = 0x00040000
)

// IME composition string flags and indexes
// (https://learn.microsoft.com/windows/win32/intl/ime-composition-string-values).
const (
	GCS_COMPSTR          = 0x0008
	GCS_COMPATTR         = 0x0010
	GCS_CURSORPOS        = 0x0080
	GCS_RESULTSTR        = 0x0800
	CFS_POINT            = 0x0002
	CFS_CANDIDATEPOS     = 0x0040
	IACE_DEFAULT         = 0x0010
	IACE_IGNORENOCONTEXT = 0x0020
)

// DPI awareness contexts (https://learn.microsoft.com/windows/win32/hidpi/dpi-awareness-context).
const (
	DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = ^uintptr(3) // (HANDLE)-4
)

// Raw input (https://learn.microsoft.com/windows/win32/inputdev/raw-input).
const (
	RIDEV_INPUTSINK     = 0x00000100
	RIDEV_REMOVE        = 0x00000001
	RID_INPUT           = 0x10000003
	RIM_TYPEMOUSE       = 0
	MOUSE_MOVE_ABSOLUTE = 1
)

// GDI constants.
const (
	BI_RGB         = 0
	DIB_RGB_COLORS = 0
	SRCCOPY        = 0x00CC0020
)

// System parameters and metrics.
const (
	SPI_GETWORKAREA          = 0x0030
	SM_CXSCREEN              = 0
	SM_CYSCREEN              = 1
	MONITOR_DEFAULTTONEAREST = 2
	MONITOR_DEFAULTTOPRIMARY = 1
	TME_LEAVE                = 0x00000002
	LWA_ALPHA                = 0x00000002
	VK_SHIFT                 = 0x10
	VK_CONTROL               = 0x11
	VK_MENU                  = 0x12
	VK_CAPITAL               = 0x14
	VK_PROCESSKEY            = 0xE5
	VK_NUMLOCK               = 0x90
	ASFW_ANY                 = ^uintptr(0)
	MAPVK_VK_TO_VSC          = 0
	MAPVK_VSC_TO_VK_EX       = 3
)

// Input method context flags (https://learn.microsoft.com/windows/win32/intl/wm-ime-setcontext).
const (
	WM_IME_SETCONTEXT            = 0x0281
	ISC_SHOWUICOMPOSITIONWINDOW  = 0x80000000
	ISC_SHOWUIALLCANDIDATEWINDOW = 0x0000000F
	WM_CLIPBOARDUPDATE           = 0x031D
	CW_USEDEFAULT                = 0x80000000
)
