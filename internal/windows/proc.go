//go:build windows

package windows

import (
	"math"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/winshare"
	"recursiveai.org/go/oneplatform/keys"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

func loword(v uintptr) int { return int(int16(v & 0xFFFF)) }
func hiword(v uintptr) int { return int(int16((v >> 16) & 0xFFFF)) }

func (w *win) target() event.Target { return event.Target{Window: w.id} }

// logical converts a client pixel to logical pixels.
func (w *win) logical(v int) float32 { return float32(float64(v) / w.scale) }

// proc is the window procedure of one window.
func (w *win) proc(msg uint32, wp, lp uintptr) uintptr {
	b := w.b
	if msg == b.buttonCreated && msg != 0 && w.taskbar.set {
		_ = w.showTaskbar(w.taskbar) // the next call reports a shell that refuses
		return 0
	}
	if msg == b.runOnWindow && msg != 0 {
		winshare.Dispatch(wp)
		return 0
	}
	switch msg {
	case wmSettingChange, wmSysColorChange, wmThemeChanged, wmColorizationChange:
		b.checkLook()
	case wmGetObject:
		if r, ok := w.getObject(wp, lp); ok {
			return r
		}
		return w32.DefWindowProc(w.hwnd, msg, wp, lp)
	case w32.WM_GETMINMAXINFO:
		w.minMax(lp)
		return 0
	case w32.WM_NCCALCSIZE:
		if wp != 0 && w.frame != backend.FrameServer && !w.fullscreen && w.spec.Role != backend.Overlay && w.spec.Role != backend.Popup {
			// The program draws the frame: the client area is the whole window.
			// A maximized window overhangs its monitor by the border, so trim it.
			if w32.IsZoomed(w.hwnd) {
				r := w32.Load[w32.Rect](lp)
				bx := int32(w32.GetSystemMetrics(32) + w32.GetSystemMetrics(92)) // SM_CXSIZEFRAME + SM_CXPADDEDBORDER
				by := int32(w32.GetSystemMetrics(33) + w32.GetSystemMetrics(92))
				r.Left, r.Right, r.Top, r.Bottom = r.Left+bx, r.Right-bx, r.Top+by, r.Bottom-by
				w32.Store(lp, r)
			}
			return 0
		}
	case w32.WM_NCHITTEST:
		if w.frame == backend.FrameClient && w.spec.Resizable && !w32.IsZoomed(w.hwnd) && !w.fullscreen {
			if ht := w.edgeHit(lp); ht != 0 {
				return ht
			}
		}
	case w32.WM_SIZE:
		if wp != w32.SIZE_MINIMIZED {
			cw, ch := loword(lp)&0xFFFF, hiword(lp)&0xFFFF
			changed := cw != w.cw || ch != w.ch
			w.cw, w.ch = cw, ch
			if w.created && changed {
				b.emit(event.Resize{Target: w.target(), Width: int(math.Round(w.lg(cw))), Height: int(math.Round(w.lg(ch)))})
			}
		}
		w.emitState()
		return 0
	case w32.WM_MOVE:
		if !w32.IsIconic(w.hwnd) {
			w.x, w.y = loword(lp), hiword(lp)
			if w.created {
				b.emit(event.Move{Target: w.target(), X: w.x, Y: w.y})
			}
		}
		return 0
	case w32.WM_DPICHANGED:
		dpi := uint32(wp>>16) & 0xFFFF
		if dpi == 0 {
			dpi = uint32(wp & 0xFFFF)
		}
		if dpi != 0 {
			w.dpi, w.scale = dpi, float64(dpi)/96
			r := w32.Load[w32.Rect](lp)
			w32.SetWindowPos(w.hwnd, 0, r.Left, r.Top, int32(r.W()), int32(r.H()), w32.SWP_NOZORDER|w32.SWP_NOACTIVATE)
			w.refreshGeometry()
			b.emit(event.ScaleChanged{Target: w.target(), Scale: float32(w.scale)})
			b.checkDisplays()
		}
		return 0
	case w32.WM_CLOSE:
		b.emit(event.CloseRequested{Target: w.target()})
		return 0
	case wmSetText:
		r := w32.DefWindowProc(w.hwnd, msg, wp, lp)
		w.titleChanged(lp)
		return r
	case w32.WM_DESTROY:
		getObjectHooks.Delete(w.hwnd)
		titles.Delete(w.hwnd)
		winshare.Remove(w.hwnd)
		w.onDestroy()
		return 0
	case w32.WM_ERASEBKGND:
		if w.dib != nil || w.layered {
			return 1
		}
	case w32.WM_PAINT:
		w.paint()
		return 0
	case w32.WM_SETFOCUS:
		if !w.focused {
			w.focused = true
			b.emit(event.Focus{Target: w.target(), Focused: true})
		}
		return 0
	case w32.WM_KILLFOCUS:
		w.onKillFocus()
		return 0
	case w32.WM_MOUSEACTIVATE:
		if w.ex&w32.WS_EX_NOACTIVATE != 0 {
			return w32.MA_NOACTIVATE
		}
	case w32.WM_SETCURSOR:
		if loword(lp)&0xFFFF == w32.HTCLIENT {
			w32.SetCursor(w.cursorHandle())
			return 1
		}
	case w32.WM_SYSCOMMAND:
		// A bare Alt or F10 press would enter the (empty) menu loop and hold the
		// program's keyboard; only Alt+Space, the window menu, is wanted.
		if wp&0xFFF0 == w32.SC_KEYMENU && lp != ' ' && w.bar == nil {
			return 0
		}
	case w32.WM_COMMAND:
		if w.bar != nil && lp == 0 && wp>>16 == 0 { // from a menu, not a control or accelerator table
			w.bar.command(uint32(wp & 0xFFFF))
			return 0
		}
	case w32.WM_KEYDOWN, w32.WM_SYSKEYDOWN:
		if w.bar != nil && w.bar.accelerator(uint16(wp)) {
			return 0
		}
		w.onKey(wp, lp, true)
		if msg == w32.WM_KEYDOWN {
			return 0
		}
	case w32.WM_KEYUP, w32.WM_SYSKEYUP:
		w.onKey(wp, lp, false)
		if msg == w32.WM_KEYUP {
			return 0
		}
	case w32.WM_CHAR:
		w.onChar(wp)
		return 0
	case w32.WM_SYSCHAR:
		// With a menu bar, DefWindowProc turns Alt+letter into SC_KEYMENU, which
		// opens the menu whose mnemonic it is (WM_SYSCHAR documentation). Alt+Space
		// reaches the window menu the same way; other letters would only beep.
		if w.bar != nil || wp == ' ' {
			return w32.DefWindowProc(w.hwnd, msg, wp, lp)
		}
		return 0
	case w32.WM_IME_SETCONTEXT:
		// The program draws the pre-edit text itself: hide the system's composition window.
		return w32.DefWindowProc(w.hwnd, msg, wp, lp&^w32.ISC_SHOWUICOMPOSITIONWINDOW)
	case w32.WM_IME_STARTCOMPOSITION:
		w.composing = true
		return 0
	case w32.WM_IME_ENDCOMPOSITION:
		w.endComposition()
		return 0
	case w32.WM_IME_COMPOSITION:
		return w.onIME(lp)
	case w32.WM_MOUSEMOVE:
		w.onMouseMove(lp)
		return 0
	case w32.WM_MOUSELEAVE:
		if w.inside && w.btnMask == 0 {
			w.inside = false
			b.emit(event.PointerInside{Target: w.target(), Inside: false, X: w.lastX, Y: w.lastY})
		} else {
			w.inside = false
		}
		return 0
	case w32.WM_LBUTTONDOWN:
		w.onButton(event.ButtonLeft, true, lp)
		return 0
	case w32.WM_LBUTTONUP:
		w.onButton(event.ButtonLeft, false, lp)
		return 0
	case w32.WM_RBUTTONDOWN:
		w.onButton(event.ButtonRight, true, lp)
		return 0
	case w32.WM_RBUTTONUP:
		w.onButton(event.ButtonRight, false, lp)
		return 0
	case w32.WM_MBUTTONDOWN:
		w.onButton(event.ButtonMiddle, true, lp)
		return 0
	case w32.WM_MBUTTONUP:
		w.onButton(event.ButtonMiddle, false, lp)
		return 0
	case w32.WM_XBUTTONDOWN, w32.WM_XBUTTONUP:
		btn := event.ButtonBack
		if (wp>>16)&0xFFFF == 2 { // XBUTTON2
			btn = event.ButtonForward
		}
		w.onButton(btn, msg == w32.WM_XBUTTONDOWN, lp)
		return 1 // TRUE: the message was handled (XBUTTON messages' documented result)
	case w32.WM_MOUSEWHEEL:
		b.emit(event.Scroll{Target: w.target(), DY: float32(int16(wp>>16)) / 120, Modifiers: wheelModifiers(w.modifiers(), wp)})
		return 0
	case w32.WM_MOUSEHWHEEL:
		b.emit(event.Scroll{Target: w.target(), DX: float32(int16(wp>>16)) / 120, Modifiers: wheelModifiers(w.modifiers(), wp)})
		return 0
	case w32.WM_INPUT:
		if w.locked {
			if dx, dy, ok := w32.RawMouseDelta(lp); ok && (dx != 0 || dy != 0) {
				b.emit(event.RelativeMotion{Target: w.target(), DX: float32(dx), DY: float32(dy)})
			}
		}
		return w32.DefWindowProc(w.hwnd, msg, wp, lp) // required to release the raw input buffer
	case w32.WM_POINTERDOWN, w32.WM_POINTERUPDATE, w32.WM_POINTERUP, w32.WM_POINTERCAPTURECHANGED:
		if w.onPointer(msg, wp) {
			return 0
		}
	case w32.WM_CAPTURECHANGED:
		w.btnMask = 0
	}
	return w32.DefWindowProc(w.hwnd, msg, wp, lp)
}

// minMax answers WM_GETMINMAXINFO with the content limits grown by the frame.
func (w *win) minMax(lp uintptr) {
	l := w.limits.Pixels(w.scale)
	// Without the system's frame Windows maximizes over the whole monitor,
	// taskbar included.
	frameless := w.frame != backend.FrameServer && !w.fullscreen &&
		(w.spec.Role == backend.Toplevel || w.spec.Role == backend.Dialog)
	if !frameless && l.MinW == 0 && l.MinH == 0 && l.MaxW == 0 && l.MaxH == 0 {
		return
	}
	dw, dh := w.frameSize()
	mm := w32.Load[w32.MinMaxInfo](lp)
	if frameless {
		if mi, ok := w32.GetMonitorInfo(w32.MonitorFromWindow(w.hwnd, w32.MONITOR_DEFAULTTONEAREST)); ok {
			// SM_CXSIZEFRAME, SM_CYSIZEFRAME, SM_CXPADDEDBORDER: the border
			// WM_NCCALCSIZE takes back.
			pad := int32(w32.GetSystemMetrics(92))
			maximizedOnWork(&mm, mi, int32(w32.GetSystemMetrics(32))+pad, int32(w32.GetSystemMetrics(33))+pad)
		}
	}
	if l.MinW > 0 {
		mm.MinTrackSize.X = int32(l.MinW + dw)
	}
	if l.MinH > 0 {
		mm.MinTrackSize.Y = int32(l.MinH + dh)
	}
	if l.MaxW > 0 {
		mm.MaxTrackSize.X = int32(l.MaxW + dw)
		mm.MaxSize.X = mm.MaxTrackSize.X
	}
	if l.MaxH > 0 {
		mm.MaxTrackSize.Y = int32(l.MaxH + dh)
		mm.MaxSize.Y = mm.MaxTrackSize.Y
	}
	w32.Store(lp, mm)
}

// edgeHit gives the resize border a program-drawn frame still needs.
func (w *win) edgeHit(lp uintptr) uintptr {
	r, ok := w32.GetWindowRect(w.hwnd)
	if !ok {
		return 0
	}
	x, y := int32(int16(lp&0xFFFF)), int32(int16((lp>>16)&0xFFFF))
	bw := int32(w.ph(6))
	l, rt, t, bt := x < r.Left+bw, x >= r.Right-bw, y < r.Top+bw, y >= r.Bottom-bw
	switch {
	case t && l:
		return w32.HTTOPLEFT
	case t && rt:
		return w32.HTTOPRIGHT
	case bt && l:
		return w32.HTBOTTOMLEFT
	case bt && rt:
		return w32.HTBOTTOMRIGHT
	case l:
		return w32.HTLEFT
	case rt:
		return w32.HTRIGHT
	case t:
		return w32.HTTOP
	case bt:
		return w32.HTBOTTOM
	}
	return 0
}

func (w *win) onDestroy() {
	if w.closed {
		return
	}
	w.closed = true
	w.destroyIcons()
	w.dropDrags()
	if w.locked {
		w32.ClipCursor(nil)
		w.locked = false
	}
	w.cursorHidden = false
	w.syncCursorVisibility()
	if w.grab {
		w32.ReleaseCapture()
		if w.b.grabber == w {
			w.b.grabber = nil
			// A submenu closing leaves the menu it came from holding the grab.
			if o := w.owner; o != nil && o.grab && !o.closed {
				w.b.grabber = o
				w32.SetCapture(o.hwnd)
			}
		}
	}
	if w.dib != nil {
		w.dib.Close()
		w.dib = nil
	}
	registry.mu.Lock()
	delete(registry.wins, w.hwnd)
	registry.mu.Unlock()
	delete(w.b.wins, w.hwnd)
	if w.focused {
		w.focused = false
		w.b.emit(event.Focus{Target: w.target(), Focused: false})
	}
}

func (w *win) onKillFocus() {
	b := w.b
	if !w.focused {
		return
	}
	w.focused = false
	for k := range keys.All() {
		if b.keyst.Down(k) {
			b.keyst.Key(k, false)
			b.emit(event.Key{Target: w.target(), Key: k, Down: false})
		}
	}
	w.btnMask = 0
	b.emit(event.Focus{Target: w.target(), Focused: false})
}

// wheelModifiers adds what the wheel message itself says is held (MK_SHIFT and
// MK_CONTROL): a precision touchpad's pinch is a wheel turn with MK_CONTROL
// and no key down.
func wheelModifiers(m keys.Modifiers, wp uintptr) keys.Modifiers {
	if wp&0x0004 != 0 {
		m |= keys.Shift
	}
	if wp&0x0008 != 0 {
		m |= keys.Control
	}
	return m
}

// modifiers returns the held modifiers plus the lock keys' toggles.
func (w *win) modifiers() keys.Modifiers {
	m := w.b.keyst.Modifiers()
	if w32.GetKeyState(w32.VK_CAPITAL)&1 != 0 {
		m |= keys.CapsLock
	}
	if w32.GetKeyState(w32.VK_NUMLOCK)&1 != 0 {
		m |= keys.NumLock
	}
	return m
}

func (w *win) onKey(wp, lp uintptr, down bool) {
	scan := int(lp>>16) & 0xFF
	ext := lp&(1<<24) != 0
	key := keys.FromWindowsScan(scan, ext)
	if wp == 0x13 { // VK_PAUSE: its scan code (0x45) is NumLock's, only the virtual key tells them apart
		key = keys.FromWindowsVK(int(wp))
	}
	if key == keys.KeyUnknown {
		key = keys.FromWindowsVK(int(wp))
	}
	ke := w.b.keyst.Key(key, down)
	if key == keys.KeyUnknown {
		return
	}
	// The virtual key of a press the input method took is VK_PROCESSKEY; the
	// scan code still says which key it was (WM_KEYDOWN, ImmGetVirtualKey).
	w.b.emit(event.Key{Target: w.target(), Key: key, Modifiers: w.modifiers(), Down: down, Repeat: down && ke.Repeat,
		Processed: down && wp == w32.VK_PROCESSKEY})
}

// onChar delivers typed text. Control codes are keys, not text; a UTF-16
// surrogate pair arrives as two WM_CHAR messages.
func (w *win) onChar(wp uintptr) {
	u := uint16(wp)
	switch {
	case u >= 0xD800 && u < 0xDC00:
		w.highSurrogate = u
		return
	case u >= 0xDC00 && u < 0xE000:
		hi := w.highSurrogate
		w.highSurrogate = 0
		if hi == 0 {
			return
		}
		r := (rune(hi)-0xD800)<<10 | (rune(u) - 0xDC00) + 0x10000
		w.b.emit(event.Text{Target: w.target(), Text: string(r)})
		return
	}
	w.highSurrogate = 0
	if u < 0x20 || u == 0x7f {
		return
	}
	w.b.emit(event.Text{Target: w.target(), Text: string(rune(u))})
}

// endComposition is WM_IME_ENDCOMPOSITION. A composition given up, as Escape
// does, can end with no message that empties its string, so the program is told
// here when it still shows one.
func (w *win) endComposition() {
	w.composing = false
	if w.preedit {
		w.preedit = false
		w.b.emit(event.Composition{Target: w.target(), CursorStart: -1, CursorEnd: -1})
	}
}

// onIME turns a composition message into Composition and Text events; the
// message is not passed on, so the system sends no WM_CHAR for the result.
func (w *win) onIME(lp uintptr) uintptr {
	ctx := w32.IMEContext(w.hwnd)
	if ctx == 0 {
		return 0
	}
	defer w32.ReleaseIMEContext(w.hwnd, ctx)
	if lp&w32.GCS_RESULTSTR != 0 {
		if s := w32.IMEString(ctx, w32.GCS_RESULTSTR); s != "" {
			w.preedit = false
			w.b.emit(event.Composition{Target: w.target(), Text: "", CursorStart: -1, CursorEnd: -1})
			w.b.emit(event.Text{Target: w.target(), Text: s})
		}
	}
	if lp&w32.GCS_COMPSTR != 0 {
		s := w32.IMEString(ctx, w32.GCS_COMPSTR)
		cur := -1
		if s != "" && lp&w32.GCS_CURSORPOS != 0 {
			cur = w32.IMECursor(ctx)
		}
		end := cur
		// A clause under conversion is reported as the cursor range.
		if a, b, ok := w32.IMETargetClause(ctx); s != "" && ok {
			cur, end = a, b
		}
		w.preedit = s != ""
		w.b.emit(event.Composition{Target: w.target(), Text: s, CursorStart: cur, CursorEnd: end})
	}
	return 0
}

func (w *win) onMouseMove(lp uintptr) {
	x, y := w.logical(loword(lp)), w.logical(hiword(lp))
	if !w.inside {
		w.inside = true
		w32.TrackMouseLeave(w.hwnd)
		w.b.emit(event.PointerInside{Target: w.target(), Inside: true, X: x, Y: y})
	}
	if w.locked {
		return
	}
	var dx, dy float32
	if w.haveLast {
		dx, dy = x-w.lastX, y-w.lastY
	}
	w.lastX, w.lastY, w.haveLast = x, y, true
	w.b.emit(event.PointerMove{Target: w.target(), X: x, Y: y, DX: dx, DY: dy, Modifiers: w.modifiers()})
}

func (w *win) onButton(btn event.Button, down bool, lp uintptr) {
	px, py := loword(lp), hiword(lp)
	x, y := w.logical(px), w.logical(py)
	if w.grab && (px < 0 || py < 0 || px >= w.cw || py >= w.ch) {
		// The popup holds the pointer. A press or release over another window of
		// this program belongs to that window, as with an xdg_popup grab; a press
		// over nothing of ours dismisses the popup.
		pt := w32.ClientToScreen(w.hwnd, w32.Point{X: int32(px), Y: int32(py)})
		if t := w.b.windowAt(pt, w); t != nil {
			w.b.forwardButton(t, btn, down, pt)
		} else if down {
			// As when an xdg_popup grab ends: the popups holding it, innermost
			// first.
			for p := w; p != nil && p.grab && !p.closed; {
				owner := p.owner
				p.grab = false // nothing to hand back
				w.b.emit(event.PopupDismissed{Target: p.target()})
				w32.DestroyWindow(p.hwnd)
				p = owner
			}
		}
		return
	}
	bit := uint8(1) << btn
	if down {
		if w.btnMask == 0 && !w.grab && w.b.grabber == nil { // a grabbing popup keeps the capture
			w32.SetCapture(w.hwnd)
		}
		w.btnMask |= bit
	} else {
		w.btnMask &^= bit
		if w.btnMask == 0 && !w.grab && w.b.grabber == nil {
			w32.ReleaseCapture()
		}
	}
	w.lastX, w.lastY, w.haveLast = x, y, true
	w.b.emit(event.PointerButton{Target: w.target(), Button: btn, Down: down, X: x, Y: y, Modifiers: w.modifiers()})
}

// onPointer handles touch and pen contacts (WM_POINTER). It reports false for
// mouse pointers, which the mouse messages already cover. Handled contacts do
// not reach DefWindowProc, so the system adds no emulated mouse messages: the
// application layer decides whether a touch drives the pointer.
func (w *win) onPointer(msg uint32, wp uintptr) bool {
	id := uint32(wp & 0xFFFF)
	kind := w32.PointerKind(id)
	var pk event.PointerKind
	switch kind {
	case w32.PT_TOUCH:
		pk = event.PointerTouch
	case w32.PT_PEN:
		pk = event.PointerPen
	default:
		return false
	}
	if msg == w32.WM_POINTERCAPTURECHANGED {
		if w.touching[id] {
			delete(w.touching, id)
			w.b.emit(event.Touch{Target: w.target(), Phase: event.TouchCancel, ID: int(id), Pointer: pk})
		}
		return true
	}
	var pi w32.PointerInfo
	pressure := float32(1)
	if kind == w32.PT_TOUCH {
		ti, ok := w32.GetPointerTouchInfo(id)
		if !ok {
			return true
		}
		pi = ti.Pointer
		if ti.TouchMask&0x4 != 0 { // TOUCH_MASK_PRESSURE
			pressure = float32(ti.Pressure) / 1024
		}
	} else {
		pn, ok := w32.GetPointerPenInfo(id)
		if !ok {
			return true
		}
		pi = pn.Pointer
		if pn.PenMask&0x1 != 0 { // PEN_MASK_PRESSURE
			pressure = float32(pn.Pressure) / 1024
		}
	}
	c := w32.ScreenToClient(w.hwnd, pi.PixelLoc)
	x, y := w.logical(int(c.X)), w.logical(int(c.Y))
	primary := pi.Flags&w32.POINTER_FLAG_PRIMARY != 0
	contact := pi.Flags&w32.POINTER_FLAG_INCONTACT != 0
	t := event.Touch{Target: w.target(), ID: int(id), X: x, Y: y, Pressure: pressure, Pointer: pk, Primary: primary, Modifiers: w.modifiers()}
	switch {
	case msg == w32.WM_POINTERDOWN && contact:
		w.touching[id] = true
		t.Phase = event.TouchDown
	case msg == w32.WM_POINTERUP:
		if !w.touching[id] {
			return true
		}
		delete(w.touching, id)
		t.Phase = event.TouchUp
	case w.touching[id]:
		if pi.Flags&w32.POINTER_FLAG_CANCELED != 0 {
			delete(w.touching, id)
			t.Phase = event.TouchCancel
		} else {
			t.Phase = event.TouchMove
		}
	default:
		if pk == event.PointerPen { // hovering pen
			w.b.emit(event.PointerMove{Target: w.target(), X: x, Y: y, Pointer: pk, Modifiers: w.modifiers()})
		}
		return true
	}
	w.b.emit(t)
	return true
}

// windowAt returns the window of this backend under a screen point, other than skip.
func (b *be) windowAt(pt w32.Point, skip *win) *win {
	for _, t := range b.winList() {
		if t == skip || t.closed || w32.IsIconic(t.hwnd) {
			continue
		}
		if r, ok := w32.GetWindowRect(t.hwnd); ok && pt.X >= r.Left && pt.X < r.Right && pt.Y >= r.Top && pt.Y < r.Bottom {
			return t
		}
	}
	return nil
}

// forwardButton posts a button press or release at a screen point to t.
func (b *be) forwardButton(t *win, btn event.Button, down bool, pt w32.Point) {
	down4 := [...]uint32{event.ButtonLeft: w32.WM_LBUTTONDOWN, event.ButtonRight: w32.WM_RBUTTONDOWN, event.ButtonMiddle: w32.WM_MBUTTONDOWN,
		event.ButtonBack: w32.WM_XBUTTONDOWN, event.ButtonForward: w32.WM_XBUTTONDOWN}[btn]
	msg := down4
	if !down {
		msg++ // each UP message follows its DOWN message by one
	}
	var wp uintptr
	switch btn {
	case event.ButtonBack:
		wp = 1 << 16
	case event.ButtonForward:
		wp = 2 << 16
	}
	c := w32.ScreenToClient(t.hwnd, pt)
	w32.PostMessage(t.hwnd, msg, wp, uintptr(uint16(c.X))|uintptr(uint16(c.Y))<<16)
}

// maximizedOnWork places a maximized window on its monitor's work area, wider
// on each side by the border that overhangs it. MINMAXINFO's position is
// relative to the monitor.
func maximizedOnWork(mm *w32.MinMaxInfo, mi w32.MonitorInfo, bx, by int32) {
	mm.MaxPosition = w32.Point{X: mi.Work.Left - mi.Monitor.Left - bx, Y: mi.Work.Top - mi.Monitor.Top - by}
	mm.MaxSize = w32.Point{X: int32(mi.Work.W()) + 2*bx, Y: int32(mi.Work.H()) + 2*by}
}
