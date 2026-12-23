//go:build windows

package windows

var pUpdateLayeredWindow = lazy(user32, "UpdateLayeredWindow")

// UpdateLayered shows the width by height premultiplied BGRA picture selected
// into dc as the content of a WS_EX_LAYERED window, blended per pixel with what
// is behind it. The window keeps its place and takes that size
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-updatelayeredwindow).
func UpdateLayered(h, dc uintptr, width, height int) bool {
	size := Point{X: int32(width), Y: int32(height)} // SIZE has POINT's layout
	var origin Point
	blend := [4]byte{0 /* AC_SRC_OVER */, 0, 255, 1 /* AC_SRC_ALPHA */}
	r, _ := pUpdateLayeredWindow.invoke(val(h), val(0), val(0), ref(&size), val(dc), ref(&origin), val(0),
		ref(&blend), val(2 /* ULW_ALPHA */))
	return r != 0
}
