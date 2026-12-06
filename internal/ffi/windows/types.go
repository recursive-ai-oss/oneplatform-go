//go:build windows

package windows

// Point is POINT (https://learn.microsoft.com/windows/win32/api/windef/ns-windef-point).
type Point struct{ X, Y int32 }

// Rect is RECT (https://learn.microsoft.com/windows/win32/api/windef/ns-windef-rect).
type Rect struct{ Left, Top, Right, Bottom int32 }

// W returns the width.
func (r Rect) W() int { return int(r.Right - r.Left) }

// H returns the height.
func (r Rect) H() int { return int(r.Bottom - r.Top) }

// Msg is MSG (https://learn.microsoft.com/windows/win32/api/winuser/ns-winuser-msg).
type Msg struct {
	HWND    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      Point
}

// WndClassEx is WNDCLASSEXW (https://learn.microsoft.com/windows/win32/api/winuser/ns-winuser-wndclassexw).
type WndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

// MinMaxInfo is MINMAXINFO (https://learn.microsoft.com/windows/win32/api/winuser/ns-winuser-minmaxinfo).
type MinMaxInfo struct {
	Reserved                   Point
	MaxSize, MaxPosition       Point
	MinTrackSize, MaxTrackSize Point
}

// WindowPos is WINDOWPOS (https://learn.microsoft.com/windows/win32/api/winuser/ns-winuser-windowpos).
type WindowPos struct {
	HWND, InsertAfter uintptr
	X, Y, CX, CY      int32
	Flags             uint32
}

// MonitorInfo is MONITORINFO (https://learn.microsoft.com/windows/win32/api/winuser/ns-winuser-monitorinfo).
type MonitorInfo struct {
	Size    uint32
	Monitor Rect
	Work    Rect
	Flags   uint32
}

// TrackMouseEventData is TRACKMOUSEEVENT (https://learn.microsoft.com/windows/win32/api/winuser/ns-winuser-trackmouseevent).
type TrackMouseEventData struct {
	Size      uint32
	Flags     uint32
	HWND      uintptr
	HoverTime uint32
}

// PaintStruct is PAINTSTRUCT (https://learn.microsoft.com/windows/win32/api/winuser/ns-winuser-paintstruct).
type PaintStruct struct {
	HDC      uintptr
	Erase    int32
	Paint    Rect
	Restore  int32
	IncUpd   int32
	Reserved [32]byte
}

// BitmapInfoHeader is BITMAPINFOHEADER (https://learn.microsoft.com/windows/win32/api/wingdi/ns-wingdi-bitmapinfoheader).
type BitmapInfoHeader struct {
	Size          uint32
	Width, Height int32
	Planes, Bits  uint16
	Compression   uint32
	SizeImage     uint32
	XPels, YPels  int32
	ClrUsed       uint32
	ClrImportant  uint32
}

// RawInputDevice is RAWINPUTDEVICE (https://learn.microsoft.com/windows/win32/api/winuser/ns-winuser-rawinputdevice).
type RawInputDevice struct {
	UsagePage, Usage uint16
	Flags            uint32
	Target           uintptr
}

// PointerInfo is POINTER_INFO (https://learn.microsoft.com/windows/win32/api/winuser/ns-winuser-pointer_info).
type PointerInfo struct {
	Type        uint32
	ID          uint32
	Frame       uint32
	Flags       uint32
	Source      uintptr
	HWND        uintptr
	PixelLoc    Point
	HimetricLoc Point
	PixelRaw    Point
	HimetricRaw Point
	Time        uint32
	History     uint32
	InputData   uint32
	Keys        uint32
	PerfCount   uint64
	Button      uint32
}

// PointerTouchInfo is POINTER_TOUCH_INFO (https://learn.microsoft.com/windows/win32/api/winuser/ns-winuser-pointer_touch_info).
type PointerTouchInfo struct {
	Pointer     PointerInfo
	TouchFlags  uint32
	TouchMask   uint32
	Contact     Rect
	ContactRaw  Rect
	Orientation uint32
	Pressure    uint32
}

// PointerPenInfo is POINTER_PEN_INFO (https://learn.microsoft.com/windows/win32/api/winuser/ns-winuser-pointer_pen_info).
type PointerPenInfo struct {
	Pointer  PointerInfo
	PenFlags uint32
	PenMask  uint32
	Pressure uint32
	Rotation uint32
	TiltX    int32
	TiltY    int32
}

// CompositionForm is COMPOSITIONFORM (https://learn.microsoft.com/windows/win32/api/imm/ns-imm-compositionform).
type CompositionForm struct {
	Style   uint32
	Current Point
	Area    Rect
}

// CandidateForm is CANDIDATEFORM (https://learn.microsoft.com/windows/win32/api/imm/ns-imm-candidateform).
type CandidateForm struct {
	Index   uint32
	Style   uint32
	Current Point
	Area    Rect
}
