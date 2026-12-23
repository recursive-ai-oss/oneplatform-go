//go:build linux

package wlbackend

import (
	"errors"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/linux/wl"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/placement"
)

type wlWindow struct {
	b    *wlBackend
	id   event.WindowID
	spec backend.WindowSpec
	win  *wl.Window

	title        string
	scale        float32
	focused      bool
	maximized    bool
	fullscreen   bool
	clickThrough bool
	keepAbove    bool
	minimized    bool
	cursorHidden bool
	locked       bool
	textActive   bool
	insets       [4]int
	px, py       int // popup position in the parent
	lastX, lastY float32
	closed       bool
	fellBack     bool
	dma          map[dmaKey]*wl.DmabufBuffer
	drag         *wlDrag // the drag over the window, or the unfinished drop
}

func (w *wlWindow) target() event.Target { return event.Target{Window: w.id} }

func (w *wlWindow) send(e event.Event) { w.b.emit(e) }

// onEvent translates the Wayland layer's events into the portable ones.
func (w *wlWindow) onEvent(e wl.Event) {
	t := w.target()
	switch e := e.(type) {
	case wl.ResizeEvent:
		l, tp, r, b := w.win.Frame()
		if ins := [4]int{l, tp, r, b}; ins != w.insets {
			w.insets = ins
			w.send(event.InsetsChanged{Target: t, Left: l, Top: tp, Right: r, Bottom: b})
		}
		w.send(event.Resize{Target: t, Width: e.Width, Height: e.Height})
	case wl.StateEvent:
		changed := e.Maximized != w.maximized || e.Fullscreen != w.fullscreen
		w.maximized, w.fullscreen = e.Maximized, e.Fullscreen
		if changed {
			w.send(event.StateChanged{Target: t, Maximized: e.Maximized, Fullscreen: e.Fullscreen})
		}
		if w.win.Kind() == wl.KindToplevel && e.Activated != w.focused {
			w.focused = e.Activated
			if e.Activated {
				w.minimized = false // a minimised window cannot be active
			}
			w.send(event.Focus{Target: t, Focused: e.Activated})
		}
	case wl.FocusEvent:
		if w.win.Kind() != wl.KindToplevel && e.In != w.focused {
			w.focused = e.In
			w.send(event.Focus{Target: t, Focused: e.In})
		}
	case wl.CloseEvent:
		w.send(event.CloseRequested{Target: t})
	case wl.ScaleEvent:
		w.scale = float32(e.Scale)
		w.send(event.ScaleChanged{Target: t, Scale: float32(e.Scale)})
	case wl.GestureEvent:
		ph := event.GesturePhase(e.Phase)
		x, y := float32(e.X), float32(e.Y)
		dx, dy := float32(e.DX), float32(e.DY)
		switch e.Kind {
		case wl.GesturePinch:
			w.send(event.Pinch{Target: t, Phase: ph, Scale: float32(e.Scale), Rotation: float32(e.Rotation), DX: dx, DY: dy, Fingers: e.Fingers, X: x, Y: y})
		case wl.GestureSwipe:
			w.send(event.Swipe{Target: t, Phase: ph, Fingers: e.Fingers, DX: dx, DY: dy, X: x, Y: y})
		case wl.GestureHold:
			w.send(event.Hold{Target: t, Phase: ph, Fingers: e.Fingers, X: x, Y: y})
		}
	case wl.PointerEvent:
		switch e.Kind {
		case wl.PointerEnter:
			w.lastX, w.lastY = float32(e.X), float32(e.Y)
			w.send(event.PointerInside{Target: t, Inside: true, X: w.lastX, Y: w.lastY})
			// A Wayland pointer appears with a position: report it as a move too,
			// so a program tracking the position sees where it entered.
			w.send(event.PointerMove{Target: t, X: w.lastX, Y: w.lastY})
		case wl.PointerLeave:
			w.send(event.PointerInside{Target: t, Inside: false, X: float32(e.X), Y: float32(e.Y)})
		case wl.PointerMove:
			x, y := float32(e.X), float32(e.Y)
			w.send(event.PointerMove{Target: t, X: x, Y: y, DX: x - w.lastX, DY: y - w.lastY})
			w.lastX, w.lastY = x, y
		case wl.PointerRelative:
			w.send(event.RelativeMotion{Target: t, DX: float32(e.DX), DY: float32(e.DY)})
		}
	case wl.DragEvent:
		w.onDrag(e)
	case wl.ButtonEvent:
		if b, ok := button(e.Button); ok {
			w.send(event.PointerButton{Target: t, Button: b, Down: e.Down, X: float32(e.X), Y: float32(e.Y), Modifiers: w.modifiers()})
		}
	case wl.ScrollEvent:
		w.send(event.Scroll{Target: t, DX: float32(e.DX), DY: float32(e.DY)})
	case wl.KeyEvent:
		w.send(event.Key{Target: t, Key: e.Key, Modifiers: e.Mods, Down: e.Down, Repeat: e.Repeat})
		if e.Text != "" {
			w.send(event.Text{Target: t, Text: e.Text})
		}
	case wl.TextEvent:
		w.send(event.Text{Target: t, Text: e.Text})
	case wl.CompositionEvent:
		// The protocol counts bytes; the portable event counts UTF-16 units.
		w.send(event.Composition{Target: t, Text: e.Text, CursorStart: utf16At(e.Text, e.CursorStart), CursorEnd: utf16At(e.Text, e.CursorEnd)})
	case wl.TouchEvent:
		w.send(event.Touch{Target: t, Phase: touchPhase(e.Kind), ID: e.ID, X: float32(e.X), Y: float32(e.Y),
			Pointer: event.PointerTouch, Primary: e.ID == 0})
	case wl.PopupDoneEvent:
		w.send(event.PopupDismissed{Target: t})
	case wl.PopupConfigureEvent:
		w.px, w.py = e.X, e.Y
	}
}

// modifiers are the keys held, which the protocol reports on the keyboard and
// not with pointer events.
func (w *wlWindow) modifiers() keys.Modifiers {
	if seat := w.b.d.Seat(); seat != nil {
		return seat.Modifiers()
	}
	return 0
}

// button maps a Linux input event code to a button (linux/input-event-codes.h:
// BTN_LEFT 0x110, BTN_RIGHT, BTN_MIDDLE, BTN_SIDE, BTN_EXTRA).
func button(code uint32) (event.Button, bool) {
	switch code {
	case 0x110:
		return event.ButtonLeft, true
	case 0x111:
		return event.ButtonRight, true
	case 0x112:
		return event.ButtonMiddle, true
	case 0x113, 0x116: // BTN_SIDE, BTN_BACK
		return event.ButtonBack, true
	case 0x114, 0x115: // BTN_EXTRA, BTN_FORWARD
		return event.ButtonForward, true
	}
	return 0, false
}

func touchPhase(k wl.TouchKind) event.TouchPhase {
	switch k {
	case wl.TouchMove:
		return event.TouchMove
	case wl.TouchUp:
		return event.TouchUp
	case wl.TouchCancel:
		return event.TouchCancel
	}
	return event.TouchDown
}

func (w *wlWindow) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	if w.drag != nil {
		w.drag.offer.End()
		w.drag.g.Finish(false)
		w.drag = nil
	}
	for k, b := range w.dma {
		b.Destroy()
		delete(w.dma, k)
	}
	w.win.Close()
	delete(w.b.windows, w.id)
	return nil
}

func (w *wlWindow) Snapshot() backend.State {
	cw, ch := w.win.Size()
	sc := w.scale
	if sc == 0 {
		sc = float32(w.win.Scale())
	}
	l, t, r, b := w.win.Frame()
	st := backend.State{
		Title: w.title, Width: cw, Height: ch, Scale: sc, DensityDPI: 96 * sc,
		Hidden: w.win.Hidden(), Transparent: w.spec.Transparent,
		Focused: w.focused, Minimized: w.minimized, Maximized: w.maximized, Fullscreen: w.fullscreen,
		CanPresentPixels: true, KeepAbove: w.keepAbove, CanKeepAbove: w.win.Kind() == wl.KindToplevel && w.b.kw.available(), ClickThrough: w.clickThrough, FellBack: w.fellBack,
		CursorHidden: w.cursorHidden || w.locked, CursorLocked: w.locked, TextInputActive: w.textActive,
		InsetLeft: l, InsetTop: t, InsetRight: r, InsetBottom: b, Closed: w.closed,
		PosInParentX: w.px, PosInParentY: w.py,
	}
	if w.title == "" {
		st.Title = w.spec.Title
	}
	switch {
	case w.win.Kind() != wl.KindToplevel || w.spec.Decorations == backend.DecorNone:
		st.Decoration = backend.FrameNone
	case w.win.ClientSideFrame():
		st.Decoration = backend.FrameClient
	default:
		st.Decoration = backend.FrameServer
	}
	return st
}

// Native returns protocol object ids: Display is wl_display's (always 1) and
// Window the wl_surface's. A pure-Go client has no libwayland pointers, so GPU
// presentation takes the surface through the connection instead
// (wl.Window.Surface).
func (w *wlWindow) Native() backend.Handle {
	return backend.Handle{Kind: backend.Wayland, Display: 1, Window: uint64(w.win.Surface().ID())}
}

// ForeignHandle is the window's xdg-foreign export handle.
func (w *wlWindow) ForeignHandle() string { return w.win.ForeignHandle() }

// WlWindow returns the Wayland layer's window, for GPU presentation.
func (w *wlWindow) WlWindow() *wl.Window { return w.win }

func (w *wlWindow) SetTitle(title string) {
	w.title = title
	w.win.SetTitle(title)
}

// SetIcon hands the icon to a compositor with xdg-toplevel-icon.
func (w *wlWindow) SetIcon(icons []backend.Icon, name string) bool {
	images := make([]wl.Icon, len(icons))
	for i, ic := range icons {
		images[i] = wl.Icon{Width: ic.Width, Height: ic.Height, RGBA: ic.RGBA}
	}
	return w.win.SetIcon(images, name)
}

func (w *wlWindow) Resize(width, height int) { w.win.SetSize(width, height) }

func (w *wlWindow) SetSizeLimits(minW, minH, maxW, maxH int) { w.win.SetLimits(minW, minH, maxW, maxH) }

func (w *wlWindow) MoveTo(x, y int) error { return backend.ErrUnsupported }

func (w *wlWindow) Maximize() { w.win.Maximize() }

// Minimize minimises the window. xdg-shell reports no minimised state, so the
// window remembers the request until it becomes active again.
func (w *wlWindow) Minimize() {
	if !w.win.CanMinimize() {
		return
	}
	w.minimized = true
	w.win.Minimize()
}

// CanMinimize reports whether the compositor offers minimizing.
func (w *wlWindow) CanMinimize() bool { return w.win.CanMinimize() }

// SetVisible unmaps or maps a toplevel.
func (w *wlWindow) SetVisible(on bool) error {
	if w.win.Kind() != wl.KindToplevel {
		return backend.ErrUnsupported
	}
	if on {
		w.win.Show()
	} else {
		w.win.Hide()
	}
	return nil
}

func (w *wlWindow) Restore() {
	w.minimized = false
	w.win.Unmaximize()
	w.win.Unfullscreen()
}
func (w *wlWindow) SetFullscreen(on bool) {
	if on {
		w.win.Fullscreen(nil)
	} else {
		w.win.Unfullscreen()
	}
}

func (w *wlWindow) SetKeepAbove(on bool) error {
	if err := w.b.kw.set(w.spec.AppID, on); err != nil {
		return err
	}
	w.keepAbove = on
	return nil
}

// utf16At converts a byte offset into text to a UTF-16 unit offset.
func utf16At(text string, off int) int {
	off = min(max(off, 0), len(text))
	return keys.UTF16Len(text[:off])
}

func (w *wlWindow) Activate(token string) error {
	w.minimized = false
	if err := w.win.ActivateWith(token); err != nil {
		if errors.Is(err, wl.ErrUnsupported) {
			return &backend.ActivationUnavailableError{Message: "the compositor has no xdg-activation protocol", Requirement: "xdg_activation_v1"}
		}
		return err
	}
	return nil
}

var cursorMap = map[backend.Cursor]wl.Cursor{
	backend.CursorDefault:      wl.CursorDefault,
	backend.CursorText:         wl.CursorText,
	backend.CursorPointer:      wl.CursorPointer,
	backend.CursorCrosshair:    wl.CursorCrosshair,
	backend.CursorMove:         wl.CursorMove,
	backend.CursorWait:         wl.CursorWait,
	backend.CursorNotAllowed:   wl.CursorNotAllowed,
	backend.CursorResizeEW:     wl.CursorEWResize,
	backend.CursorResizeNS:     wl.CursorNSResize,
	backend.CursorResizeNESW:   wl.CursorNESWResize,
	backend.CursorResizeNWSE:   wl.CursorNWSEResize,
	backend.CursorContextMenu:  wl.CursorContext,
	backend.CursorHelp:         wl.CursorHelp,
	backend.CursorProgress:     wl.CursorProgress,
	backend.CursorCell:         wl.CursorCell,
	backend.CursorVerticalText: wl.CursorVText,
	backend.CursorAlias:        wl.CursorAlias,
	backend.CursorCopy:         wl.CursorCopy,
	backend.CursorNoDrop:       wl.CursorNoDrop,
	backend.CursorGrab:         wl.CursorGrab,
	backend.CursorGrabbing:     wl.CursorGrabbing,
	backend.CursorAllScroll:    wl.CursorAllScroll,
	backend.CursorColResize:    wl.CursorColResize,
	backend.CursorRowResize:    wl.CursorRowResize,
	backend.CursorResizeN:      wl.CursorNResize,
	backend.CursorResizeE:      wl.CursorEResize,
	backend.CursorResizeS:      wl.CursorSResize,
	backend.CursorResizeW:      wl.CursorWResize,
	backend.CursorResizeNE:     wl.CursorNEResize,
	backend.CursorResizeNW:     wl.CursorNWResize,
	backend.CursorResizeSE:     wl.CursorSEResize,
	backend.CursorResizeSW:     wl.CursorSWResize,
	backend.CursorZoomIn:       wl.CursorZoomIn,
	backend.CursorZoomOut:      wl.CursorZoomOut,
}

func (w *wlWindow) SetCursor(c backend.Cursor) {
	if s := w.win.Seat(); s != nil {
		if wc, ok := cursorMap[c]; ok {
			s.SetCursor(wc)
		}
	}
}

func (w *wlWindow) SetCursorHidden(hidden bool) {
	s := w.win.Seat()
	if s == nil {
		return
	}
	w.cursorHidden = hidden
	if hidden {
		s.SetCursor(wl.CursorHidden)
	} else {
		s.SetCursor(wl.CursorDefault)
	}
}

// CanLockCursor reports whether the compositor has pointer constraints.
func (w *wlWindow) CanLockCursor() bool { return w.b.d.Has("zwp_pointer_constraints_v1") }

// SetCursorLocked locks the pointer in place and hides it, the way a game or a
// canvas drag wants it; unlocking brings the cursor back unless the program
// hid it separately.
func (w *wlWindow) SetCursorLocked(locked bool) {
	s := w.win.Seat()
	if s == nil {
		return
	}
	if locked {
		if s.Lock(w.win) == nil {
			w.locked = true
			s.SetCursor(wl.CursorHidden)
		}
		return
	}
	s.Unlock()
	w.locked = false
	if !w.cursorHidden {
		s.SetCursor(wl.CursorDefault)
	}
}

func (w *wlWindow) SetClickThrough(on bool) error {
	w.win.SetClickThrough(on)
	w.clickThrough = on
	return nil
}

func (w *wlWindow) SetTextInput(ti backend.TextInput) error {
	s := w.win.Seat()
	if s == nil || !s.SetTextInput(w.win, ti.Active, ti.Area.X, ti.Area.Y, ti.Area.Width, ti.Area.Height) {
		if !ti.Active {
			return nil
		}
		return &backend.TextInputUnavailableError{Capability: "zwp_text_input_v3", Expected: "a compositor with an input method"}
	}
	w.textActive = ti.Active
	return nil
}

func (w *wlWindow) ApplyPlacement(p placement.Window) {
	if p.Width > 0 && p.Height > 0 {
		w.win.SetSize(p.Width, p.Height)
	}
	switch p.State {
	case placement.Maximized:
		w.win.Maximize()
	case placement.Fullscreen:
		w.win.Fullscreen(nil)
	}
}

func (w *wlWindow) StartMove() { _ = w.win.Move() }

func (w *wlWindow) StartResize(edge int) { _ = w.win.ResizeBits(uint32(edge)) }

func (w *wlWindow) ShowWindowMenu(x, y int)   { _ = w.win.ShowMenu(x, y) }
func (w *wlWindow) WindowMenuSupported() bool { return w.win.HasWindowMenu() }

func (w *wlWindow) Present(f backend.Frame) error {
	if w.win.Hidden() {
		return nil
	}
	return w.win.Present(wl.Image{Pix: f.Pix, Width: f.Width, Height: f.Height, Stride: f.Stride}, f.Damage...)
}

func (w *wlWindow) PresentWouldBlock(strict bool) bool {
	return w.win.WouldBlock(strict)
}

// Gestures reports the touchpad gestures the compositor tells.
func (w *wlWindow) Gestures() backend.Gestures {
	var g backend.Gestures
	if swipePinch, hold := w.b.d.Gestures(); swipePinch {
		g = backend.GesturePinch | backend.GestureSwipe
		if hold {
			g |= backend.GestureHold
		}
	}
	return g
}

// CanSetAppMenu and SetAppMenu serve the desktop's global menu.
func (w *wlWindow) CanSetAppMenu() bool { return w.win.HasAppMenu() }

func (w *wlWindow) SetAppMenu(service, path string) { w.win.SetAppMenu(service, path) }
