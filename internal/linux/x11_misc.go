//go:build linux

package linux

import (
	"context"
	"encoding/binary"
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/x11"
	"recursiveai.org/go/oneplatform/placement"
)

// popupPosition solves the popup against its parent with the xdg_positioner
// rules (package placement) and returns the root position in pixels. The
// screen is the constraint, as a compositor would apply.
func (w *x11Win) popupPosition() (x, y int) {
	ps := w.spec.Popup
	par := w.parent
	if ps == nil || par == nil {
		return 0, 0
	}
	sc := float64(w.scale)
	scr := w.b.screenRect()
	par.refreshPosition()
	// The constraint in the parent's logical coordinates.
	con := placement.Rect{X: int(float64(scr.X-par.x) / sc), Y: int(float64(scr.Y-par.y) / sc),
		Width: int(float64(scr.Width) / sc), Height: int(float64(scr.Height) / sc)}
	p := placement.Popup{AnchorRect: ps.Anchor, Size: placement.Size{Width: int(float64(w.pw)/sc + 0.5), Height: int(float64(w.ph)/sc + 0.5)},
		Anchor: ps.AnchorEdge, Gravity: ps.Gravity, Offset: ps.Offset, Adjust: ps.Adjust, Constraint: &con}
	r := p.Solve()
	w.pw, w.ph = int(float64(r.Width)*sc+0.5), int(float64(r.Height)*sc+0.5)
	w.posInParent = [2]int{r.X, r.Y}
	return par.x + int(float64(r.X)*sc+0.5), par.y + int(float64(r.Y)*sc+0.5)
}

// grabPopup takes the pointer for a popup so a click outside dismisses it.
func (w *x11Win) grabPopup() {
	ps := w.spec.Popup
	if ps == nil || !ps.Grab {
		return
	}
	b := w.b
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	mask := uint16(x11.MaskButtonPress | x11.MaskButtonRelease | x11.MaskPointerMotion | x11.MaskEnterWindow | x11.MaskLeaveWindow)
	if st, err := b.c.GrabPointer(ctx, w.xid, true, mask, true, true, 0, 0, x11.CurrentTime); err == nil && st == 0 {
		b.grab = w
		// The grab owns the keyboard as well: key presses go to the popup.
		_, _ = b.c.GrabKeyboard(ctx, w.xid, false, true, true, x11.CurrentTime)
	}
}

// overlayGeometry places an overlay (a dock window) from its anchors and
// margins on the screen, in pixels.
func (w *x11Win) overlayGeometry() (x, y, pw, ph int) {
	o := w.spec.Overlay
	sc := float64(w.scale)
	scr := w.b.screenRect()
	pw, ph = w.pw, w.ph
	const top, bottom, left, right = 1, 2, 4, 8
	m := func(v int) int { return int(float64(v)*sc + 0.5) }
	if o.Anchors&left != 0 && o.Anchors&right != 0 {
		pw = scr.Width - m(o.MarginLeft) - m(o.MarginRight)
	}
	if o.Anchors&top != 0 && o.Anchors&bottom != 0 {
		ph = scr.Height - m(o.MarginTop) - m(o.MarginBottom)
	}
	switch {
	case o.Anchors&left != 0:
		x = scr.X + m(o.MarginLeft)
	case o.Anchors&right != 0:
		x = scr.X + scr.Width - pw - m(o.MarginRight)
	default:
		x = scr.X + (scr.Width-pw)/2
	}
	switch {
	case o.Anchors&top != 0:
		y = scr.Y + m(o.MarginTop)
	case o.Anchors&bottom != 0:
		y = scr.Y + scr.Height - ph - m(o.MarginBottom)
	default:
		y = scr.Y + (scr.Height-ph)/2
	}
	return x, y, max(pw, 1), max(ph, 1)
}

// setStrut reserves screen space for an overlay with an exclusive zone, as
// _NET_WM_STRUT_PARTIAL on the anchored edge (EWMH).
func (w *x11Win) setStrut() {
	o := w.spec.Overlay
	if o == nil || o.ExclusiveZone <= 0 {
		return
	}
	const top, bottom, left, right = 1, 2, 4, 8
	z := uint32(float64(o.ExclusiveZone)*float64(w.scale) + 0.5)
	scr := w.b.screenRect()
	var s [12]uint32
	switch {
	case o.Anchors&top != 0 && o.Anchors&bottom == 0:
		s[2], s[8], s[9] = z+uint32(w.y), uint32(w.x), uint32(w.x+w.pw-1)
	case o.Anchors&bottom != 0 && o.Anchors&top == 0:
		s[3], s[10], s[11] = z+uint32(scr.Height-w.y-w.ph), uint32(w.x), uint32(w.x+w.pw-1)
	case o.Anchors&left != 0 && o.Anchors&right == 0:
		s[0], s[4], s[5] = z+uint32(w.x), uint32(w.y), uint32(w.y+w.ph-1)
	case o.Anchors&right != 0 && o.Anchors&left == 0:
		s[1], s[6], s[7] = z+uint32(scr.Width-w.x-w.pw), uint32(w.y), uint32(w.y+w.ph-1)
	default:
		return
	}
	w.b.setCard32(w.xid, w.b.atom("_NET_WM_STRUT_PARTIAL"), x11.AtomCardinal, s[:]...)
	w.b.setCard32(w.xid, w.b.atom("_NET_WM_STRUT"), x11.AtomCardinal, s[:4]...)
}

// SetClickThrough empties the window's input region, so the server's hit test
// falls through to the window below (XFixes SetWindowShapeRegion, kind Input).
func (w *x11Win) SetClickThrough(on bool) error {
	b := w.b
	if b.xfixes == nil {
		return backend.ErrUnsupported
	}
	rid, err := b.c.NewID()
	if err != nil {
		return err
	}
	if on {
		err = b.xfixes.CreateRegion(x11.Region(rid))
	} else {
		err = b.xfixes.CreateRegion(x11.Region(rid), x11.Rectangle{Width: uint16(w.pw), Height: uint16(w.ph)})
	}
	if err != nil {
		return err
	}
	_ = b.xfixes.SetWindowShapeRegion(w.xid, x11.ShapeInput, 0, 0, x11.Region(rid))
	_ = b.xfixes.DestroyRegion(x11.Region(rid))
	if on {
		// A reparenting window manager copies the client's input shape to its
		// frame only for a client that has a bounding shape, so give the
		// window one that covers all of it.
		if full, err := b.c.NewID(); err == nil {
			_ = b.xfixes.CreateRegion(x11.Region(full), x11.Rectangle{Width: uint16(w.pw), Height: uint16(w.ph)})
			_ = b.xfixes.SetWindowShapeRegion(w.xid, x11.ShapeBounding, 0, 0, x11.Region(full))
			_ = b.xfixes.DestroyRegion(x11.Region(full))
		}
	}
	w.clickThrough = on
	b.flush()
	return nil
}

// Cursor font glyphs (X11/cursorfont.h declarations).
var glyphs = map[backend.Cursor]uint16{
	backend.CursorDefault: 68, backend.CursorText: 152, backend.CursorPointer: 60, backend.CursorCrosshair: 34,
	backend.CursorMove: 52, backend.CursorWait: 150, backend.CursorNotAllowed: 0, backend.CursorResizeEW: 108,
	backend.CursorResizeNS: 116, backend.CursorResizeNESW: 12, backend.CursorResizeNWSE: 14,
	backend.CursorContextMenu:  68,
	backend.CursorHelp:         92,
	backend.CursorProgress:     150,
	backend.CursorCell:         90,
	backend.CursorVerticalText: 152,
	backend.CursorAlias:        68,
	backend.CursorCopy:         68,
	backend.CursorNoDrop:       0,
	backend.CursorGrab:         58,
	backend.CursorGrabbing:     52,
	backend.CursorAllScroll:    52,
	backend.CursorColResize:    108,
	backend.CursorRowResize:    116,
	backend.CursorResizeN:      138,
	backend.CursorResizeE:      96,
	backend.CursorResizeS:      16,
	backend.CursorResizeW:      70,
	backend.CursorResizeNE:     136,
	backend.CursorResizeNW:     134,
	backend.CursorResizeSE:     14,
	backend.CursorResizeSW:     12,
	backend.CursorZoomIn:       68,
	backend.CursorZoomOut:      68,
}

// glyphNames are the names of the cursor font's glyphs (X11/cursorfont.h),
// which cursor themes and tools know the shapes by.
var glyphNames = map[uint16]string{
	68: "left_ptr", 152: "xterm", 60: "hand2", 34: "crosshair", 52: "fleur", 150: "watch", 0: "X_cursor",
	108: "sb_h_double_arrow", 116: "sb_v_double_arrow", 12: "bottom_left_corner", 14: "bottom_right_corner",
	92: "question_arrow", 90: "plus", 58: "hand1", 138: "top_side", 96: "right_side", 16: "bottom_side", 70: "left_side",
	136: "top_right_corner", 134: "top_left_corner",
}

func (b *x11Backend) glyphCursor(g uint16) x11.Cursor {
	font, err := b.c.NewID()
	if err != nil {
		return 0
	}
	name := "cursor"
	body := make([]byte, 0, 8+len(name)+4)
	body = b.put32(body, font)
	body = b.put16(body, uint16(len(name)))
	body = append(body, 0, 0)
	body = append(body, name...)
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	if b.c.Send(45, 0, body) != nil { // OpenFont
		return 0
	}
	cur, err := b.c.NewID()
	if err != nil {
		return 0
	}
	cb := b.put32(nil, cur)
	cb = b.put32(cb, font)
	cb = b.put32(cb, font)
	cb = b.put16(cb, g)
	cb = b.put16(cb, g+1)
	for _, v := range []uint16{0, 0, 0, 0xffff, 0xffff, 0xffff} { // black foreground, white background
		cb = b.put16(cb, v)
	}
	_ = b.c.Send(94, 0, cb) // CreateGlyphCursor
	_ = b.c.Send(46, 0, b.put32(nil, font))
	return x11.Cursor(cur)
}

func (b *x11Backend) put32(p []byte, v uint32) []byte {
	if b.c.Setup().ImageByteOrder == 1 {
		return binary.BigEndian.AppendUint32(p, v)
	}
	return binary.LittleEndian.AppendUint32(p, v)
}

func (b *x11Backend) put16(p []byte, v uint16) []byte {
	if b.c.Setup().ImageByteOrder == 1 {
		return binary.BigEndian.AppendUint16(p, v)
	}
	return binary.LittleEndian.AppendUint16(p, v)
}

func (w *x11Win) SetCursor(c backend.Cursor) {
	b := w.b
	w.cursor = b.cursorFor(c, w.scale)
	if !w.cursorHidden {
		_ = b.c.ChangeWindowAttributes(w.xid, x11.WindowAttributes{Mask: x11.CWCursor, Cursor: w.cursor})
	}
	b.flush()
}

func (w *x11Win) SetCursorHidden(hidden bool) {
	b := w.b
	if w.cursorHidden == hidden {
		return
	}
	w.cursorHidden = hidden
	if b.xfixes != nil {
		if hidden {
			_ = b.xfixes.HideCursor(w.xid)
		} else {
			_ = b.xfixes.ShowCursor(w.xid)
		}
	}
	b.flush()
}

// SetCursorLocked confines the pointer to the window and reports raw motion
// from XInput2 while it is locked.
func (w *x11Win) SetCursorLocked(locked bool) {
	b := w.b
	if w.cursorLocked == locked {
		return
	}
	if locked {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		mask := uint16(x11.MaskButtonPress | x11.MaskButtonRelease | x11.MaskPointerMotion)
		st, err := b.c.GrabPointer(ctx, w.xid, true, mask, true, true, w.xid, 0, x11.CurrentTime)
		if err != nil || st != 0 {
			return
		}
		w.cursorLocked = true
		if b.xi != nil {
			_ = b.xi.SelectEvents(b.root, x11.XIEventMask{Device: x11.XIAllMasterDevices, Mask: x11.XIMask(x11.XIRawMotion)})
		}
		w.SetCursorHidden(true)
		b.lockWin = w
	} else {
		w.cursorLocked = false
		b.lockWin = nil
		_ = b.c.UngrabPointer(x11.CurrentTime)
		if b.xi != nil {
			_ = b.xi.SelectEvents(b.root, x11.XIEventMask{Device: x11.XIAllMasterDevices, Mask: 0})
		}
		w.SetCursorHidden(false)
	}
	b.flush()
}

// SetTextInput records whether text input is active. X11 has no input method
// in the wire protocol used here, so composition never arrives; the typed text
// of the keyboard layout is delivered either way.
func (w *x11Win) SetTextInput(t backend.TextInput) error {
	w.textActive = t.Active
	w.textArea = t.Area
	return nil
}

func (w *x11Win) imeActive() bool { return false }

func (b *x11Backend) onXIDevice(e *x11.XIDeviceEvent) {
	w := b.winFor(e.Event)
	if w == nil {
		return
	}
	ph := event.TouchDown
	switch e.Type {
	case x11.XITouchBegin:
	case x11.XITouchUpdate:
		ph = event.TouchMove
	case x11.XITouchEnd:
		ph = event.TouchUp
	default:
		return
	}
	b.sink(event.Touch{Target: event.Target{Window: w.id}, Phase: ph, ID: int(e.Detail),
		X: float32(e.EventX) / w.scale, Y: float32(e.EventY) / w.scale, Pressure: 1, Pointer: event.PointerTouch, Modifiers: b.keyst.Modifiers()})
}

func (b *x11Backend) onXIRaw(e *x11.XIRawEvent) {
	w := b.lockWin
	if w == nil || e.Type != x11.XIRawMotion {
		return
	}
	var dx, dy float64
	for _, a := range e.Valuators {
		switch a.Axis {
		case 0:
			dx = a.Value
		case 1:
			dy = a.Value
		}
	}
	if dx != 0 || dy != 0 {
		b.sink(event.RelativeMotion{Target: event.Target{Window: w.id}, DX: float32(dx) / w.scale, DY: float32(dy) / w.scale})
	}
}
