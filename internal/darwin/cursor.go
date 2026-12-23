//go:build darwin && !ios && (amd64 || arm64)

package darwin

import (
	"recursiveai.org/go/oneplatform/internal/backend"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// cursorSelectors are NSCursor's class methods. There is no public busy
// cursor and no diagonal resize cursor.
var cursorSelectors = map[backend.Cursor]string{
	backend.CursorDefault:      "arrowCursor",
	backend.CursorText:         "IBeamCursor",
	backend.CursorPointer:      "pointingHandCursor",
	backend.CursorCrosshair:    "crosshairCursor",
	backend.CursorMove:         "openHandCursor",
	backend.CursorNotAllowed:   "operationNotAllowedCursor",
	backend.CursorResizeEW:     "resizeLeftRightCursor",
	backend.CursorResizeNS:     "resizeUpDownCursor",
	backend.CursorResizeNESW:   "crosshairCursor",
	backend.CursorResizeNWSE:   "crosshairCursor",
	backend.CursorContextMenu:  "contextualMenuCursor",
	backend.CursorCell:         "crosshairCursor",
	backend.CursorVerticalText: "IBeamCursorForVerticalLayout",
	backend.CursorAlias:        "dragLinkCursor",
	backend.CursorCopy:         "dragCopyCursor",
	backend.CursorNoDrop:       "operationNotAllowedCursor",
	backend.CursorGrab:         "openHandCursor",
	backend.CursorGrabbing:     "closedHandCursor",
	backend.CursorAllScroll:    "openHandCursor",
	backend.CursorColResize:    "resizeLeftRightCursor",
	backend.CursorRowResize:    "resizeUpDownCursor",
	backend.CursorResizeN:      "resizeUpDownCursor",
	backend.CursorResizeS:      "resizeUpDownCursor",
	backend.CursorResizeE:      "resizeLeftRightCursor",
	backend.CursorResizeW:      "resizeLeftRightCursor",
	backend.CursorResizeNE:     "crosshairCursor",
	backend.CursorResizeNW:     "crosshairCursor",
	backend.CursorResizeSE:     "crosshairCursor",
	backend.CursorResizeSW:     "crosshairCursor",
}

func cursorSelector(c backend.Cursor) string {
	if s, ok := cursorSelectors[c]; ok {
		return s
	}
	return "arrowCursor"
}

// applyCursor sets the window's shape and visibility while the pointer is over
// its content. NSCursor's hide and unhide calls are counted, so cursorOff
// keeps them paired.
func (w *win) applyCursor() {
	if !w.inside && !w.locked {
		return
	}
	class := ns.Class("NSCursor")
	ns.Send(ns.Send(class, cursorSelector(w.cursor)), "set")
	switch hide := w.cursorHidden || w.locked; {
	case hide && !w.cursorOff:
		w.cursorOff = true
		ns.Send(class, "hide")
	case !hide && w.cursorOff:
		w.showCursor()
	}
}

func (w *win) showCursor() {
	if w.cursorOff {
		w.cursorOff = false
		ns.Send(ns.Class("NSCursor"), "unhide")
	}
}

func (w *win) SetCursor(c backend.Cursor) {
	w.do(func() {
		w.cursor = c
		w.applyCursor()
	})
}

func (w *win) SetCursorHidden(hidden bool) {
	w.do(func() {
		w.cursorHidden = hidden
		if !hidden && !w.locked {
			w.showCursor()
		}
		w.applyCursor()
	})
}

// SetCursorLocked holds the pointer at the window's centre and reports its
// movement as relative motion, while the window has the keyboard.
func (w *win) SetCursorLocked(locked bool) {
	w.do(func() {
		w.locked = locked
		if locked {
			if ns.Bool(w.win, "isKeyWindow") {
				w.lock()
			}
		} else {
			w.unlock()
			if !w.cursorHidden {
				w.showCursor()
			}
		}
	})
}

func (w *win) lock() {
	if !w.locked || w.lockedNow {
		return
	}
	w.lockedNow = true
	_, ph := screens()
	r := w.contentRect()
	// CoreGraphics has its origin at the top left of the primary display.
	ns.Func("CGWarpMouseCursorPosition", nil, r.X+r.W/2, ph-(r.Y+r.H/2))
	ns.Func("CGAssociateMouseAndMouseCursorPosition", []uintptr{0})
	w.applyCursor()
}

func (w *win) unlock() {
	if !w.lockedNow {
		return
	}
	w.lockedNow = false
	ns.Func("CGAssociateMouseAndMouseCursorPosition", []uintptr{1})
}
