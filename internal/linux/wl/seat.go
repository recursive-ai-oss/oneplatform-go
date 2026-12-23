//go:build linux

package wl

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"recursiveai.org/go/oneplatform/internal/wayland"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/xkb"
)

// maxKeymapBytes bounds the keymap text a compositor may send. Real keymaps
// are 50 to 200 KiB.
const maxKeymapBytes = 1 << 20

// Cursor names a pointer cursor shape. The values are the wp-cursor-shape
// shape numbers, so the compositor draws its own theme's cursor.
type Cursor uint32

// The cursor shapes in use. CursorHidden removes the cursor.
const (
	CursorHidden     Cursor = 0
	CursorDefault    Cursor = 1
	CursorHelp       Cursor = 3
	CursorPointer    Cursor = 4
	CursorProgress   Cursor = 5
	CursorWait       Cursor = 6
	CursorCrosshair  Cursor = 8
	CursorText       Cursor = 9
	CursorMove       Cursor = 13
	CursorNoDrop     Cursor = 14
	CursorNotAllowed Cursor = 15
	CursorGrab       Cursor = 16
	CursorGrabbing   Cursor = 17
	CursorEResize    Cursor = 18
	CursorNResize    Cursor = 19
	CursorNEResize   Cursor = 20
	CursorNWResize   Cursor = 21
	CursorSResize    Cursor = 22
	CursorSEResize   Cursor = 23
	CursorSWResize   Cursor = 24
	CursorWResize    Cursor = 25
	CursorEWResize   Cursor = 26
	CursorNSResize   Cursor = 27
	CursorNESWResize Cursor = 28
	CursorNWSEResize Cursor = 29
	CursorAllScroll  Cursor = 32
	CursorContext    Cursor = 2
	CursorCell       Cursor = 7
	CursorVText      Cursor = 10
	CursorAlias      Cursor = 11
	CursorCopy       Cursor = 12
	CursorColResize  Cursor = 30
	CursorRowResize  Cursor = 31
	CursorZoomIn     Cursor = 33
	CursorZoomOut    Cursor = 34
)

// Seat is the user's input devices: pointer, keyboard and touch.
type Seat struct {
	d     *Display
	proxy *wayland.Seat
	caps  wayland.SeatCapability

	ptr     *wayland.Pointer
	ptrGone bool
	kbd     *wayland.Keyboard
	touch   *wayland.Touch

	// serial is the serial of the latest input event that may start a grab,
	// move, resize, clipboard write or activation.
	serial uint32

	ptrFocus *Window
	// ptrHidden is the window under the pointer that hid itself: a compositor
	// need not send leave for a surface unmapped by a null buffer.
	ptrHidden  *Window
	ptrX, ptrY float64 // surface-logical coordinates of the pointer
	enterSer   uint32
	cursor     Cursor
	ddm        *wayland.DataDeviceManager
	ddev       *wayland.DataDevice
	source     *dragSource // the drag this client started
	// pressSerial is the latest button or touch press, which a drag needs.
	pressSerial uint32
	themed      *themeCursors // set where the client draws the pointer
	cursorDev   *wayland.WpCursorShapeDeviceV1
	lastClick   time.Time

	// Scroll accumulated until wl_pointer.frame, in notches: raw is the
	// plain axis value, notch the value of an event that names notches
	// (value120, discrete).
	rawX, rawY     float64
	notchX, notchY float64
	haveNotch      bool

	kbdFocus *Window
	km       *xkb.Keymap
	xst      *xkb.State
	rate     int // repeats per second; 0 disables repeat
	delay    time.Duration
	rep      struct {
		active bool
		code   uint32
		at     time.Time
	}

	rel    *wayland.ZwpRelativePointerV1
	locked *wayland.ZwpLockedPointerV1
	lockOn *Window
	cons   *wayland.ZwpPointerConstraintsV1

	ti       textInput
	dd       dataState
	drag     *Drag // the drag over one of our surfaces
	hasDrops bool  // there is a data device to receive drags on
}

// ErrNoSeat is returned by input operations on a compositor without a seat.
var ErrNoSeat = errors.New("wl: the compositor has no input seat")

func (d *Display) bindSeat(g wayland.Global) error {
	p, err := wayland.Bind[wayland.Seat](d.reg, g, 7)
	if err != nil {
		return err
	}
	s := &Seat{d: d, proxy: p, cursor: CursorDefault, rate: 25, delay: 600 * time.Millisecond}
	d.seat = s
	p.OnCapabilities(s.onCaps)
	s.initData()
	s.initTextInput()
	return nil
}

func (s *Seat) onCaps(c wayland.SeatCapability) {
	s.caps = c
	// A pointer that disappears (an input device unplugged, or a virtual one
	// closed) keeps its wl_pointer object: constraints can still name it and
	// compositors accept that, and the next device with a pointer replaces it.
	if c&wayland.SeatCapabilityPointer != 0 {
		if s.ptr != nil && s.ptrGone {
			s.ptr.Release()
			s.ptr, s.cursorDev, s.rel = nil, nil, nil
		}
		s.ptrGone = false
		if s.ptr == nil {
			s.bindPointer()
		}
	} else if s.ptr != nil {
		s.ptrGone = true
	}
	if c&wayland.SeatCapabilityKeyboard != 0 && s.kbd == nil {
		s.bindKeyboard()
	} else if c&wayland.SeatCapabilityKeyboard == 0 && s.kbd != nil {
		s.kbd.Release()
		s.kbd = nil
		s.rep.active = false
	}
	if c&wayland.SeatCapabilityTouch != 0 && s.touch == nil {
		s.bindTouch()
	} else if c&wayland.SeatCapabilityTouch == 0 && s.touch != nil {
		s.touch.Release()
		s.touch = nil
	}
}

// HasPointer reports whether the seat has a pointer.
func (s *Seat) HasPointer() bool { return s.ptr != nil && !s.ptrGone }

// HasKeyboard reports whether the seat has a keyboard.
func (s *Seat) HasKeyboard() bool { return s.kbd != nil }

// HasTouch reports whether the seat has a touch device.
func (s *Seat) HasTouch() bool { return s.touch != nil }

// forget drops references to a window that is closing.
func (s *Seat) forget(w *Window) {
	if s.ptrFocus == w {
		s.ptrFocus = nil
	}
	if s.kbdFocus == w {
		s.kbdFocus = nil
		s.rep.active = false
	}
	if s.lockOn == w {
		s.Unlock()
	}
	s.ti.forget(w)
}

// ---- pointer ----

func (s *Seat) bindPointer() {
	p := s.proxy.GetPointer()
	s.ptr = p
	if s.d.cursor != nil && shapesByCompositor() {
		s.cursorDev = s.d.cursor.GetPointer(p)
	}
	p.OnEnter(func(serial uint32, surf *wayland.Surface, x, y wayland.Fixed) {
		w := s.d.windows[surf]
		s.serial, s.enterSer = serial, serial
		s.ptrFocus, s.ptrHidden = w, nil
		s.ptrX, s.ptrY = x.Float64(), y.Float64()
		s.applyCursor()
		if w != nil {
			s.pointerEvent(w, PointerEnter)
		}
	})
	p.OnLeave(func(serial uint32, surf *wayland.Surface) {
		w := s.ptrFocus
		s.ptrFocus, s.ptrHidden = nil, nil
		if w != nil {
			w.hoverClose = false
			w.emit(PointerEvent{Kind: PointerLeave, X: s.ptrX, Y: s.ptrY})
		}
	})
	p.OnMotion(func(_ uint32, x, y wayland.Fixed) {
		s.ptrX, s.ptrY = x.Float64(), y.Float64()
		s.pointerBack()
		if w := s.ptrFocus; w != nil {
			s.pointerEvent(w, PointerMove)
		}
	})
	p.OnButton(func(serial, _ uint32, button uint32, state wayland.PointerButtonState) {
		s.serial = serial
		if state == wayland.PointerButtonStatePressed {
			s.pressSerial = serial
		}
		w := s.ptrFocus
		if w == nil {
			return
		}
		down := state == wayland.PointerButtonStatePressed
		if w.csd && s.frameButton(w, button, down) {
			return
		}
		cx, cy := s.contentPos(w)
		w.emit(ButtonEvent{Button: button, Down: down, X: cx, Y: cy})
	})
	p.OnAxis(func(_ uint32, axis wayland.PointerAxis, v wayland.Fixed) {
		if axis == wayland.PointerAxisHorizontalScroll {
			s.rawX += v.Float64()
		} else {
			s.rawY += v.Float64()
		}
	})
	notch := func(axis wayland.PointerAxis, n float64) {
		s.haveNotch = true
		if axis == wayland.PointerAxisHorizontalScroll {
			s.notchX += n
		} else {
			s.notchY += n
		}
	}
	if p.Version() >= 5 && p.Version() < 8 {
		p.OnAxisDiscrete(func(axis wayland.PointerAxis, d int32) { notch(axis, float64(d)) })
	}
	if p.Version() >= 8 {
		// wl_pointer.axis_value120: 120 units per wheel notch.
		p.OnAxisValue120(func(axis wayland.PointerAxis, v int32) { notch(axis, float64(v)/120) })
	}
	p.OnFrame(func() {
		w := s.ptrFocus
		dx, dy := s.rawX, s.rawY
		if s.haveNotch { // a wheel reports notches; its raw value is a pixel distance
			dx, dy = s.notchX, s.notchY
		}
		s.rawX, s.rawY, s.notchX, s.notchY, s.haveNotch = 0, 0, 0, 0, false
		if w == nil || (dx == 0 && dy == 0) {
			return
		}
		// Positive Y is away from the user; the protocol's axis is positive
		// downwards.
		w.emit(ScrollEvent{DX: dx, DY: -dy})
	})
	s.bindRelative()
	s.bindGestures(p)
}

// pointerHidden takes the pointer away from a window that is unmapping.
func (s *Seat) pointerHidden(w *Window) {
	if s.ptrFocus != w {
		return
	}
	s.ptrFocus, s.ptrHidden = nil, w
	w.hoverClose = false
	w.emit(PointerEvent{Kind: PointerLeave, X: s.ptrX, Y: s.ptrY})
}

// pointerBack gives the pointer back to a window shown again under it, at the
// first motion after.
func (s *Seat) pointerBack() {
	w := s.ptrHidden
	if w == nil || w.hidden {
		return
	}
	s.ptrFocus, s.ptrHidden = w, nil
	s.applyCursor()
	s.pointerEvent(w, PointerEnter)
}

func (s *Seat) pointerEvent(w *Window, k PointerKind) {
	if w.csd {
		h, edge := hitTest(s.ptrX, s.ptrY, w.surfaceW(), w.surfaceH(), w.state.Maximized)
		w.hoverClose = h == hitClose
		if h != hitContent {
			s.setShape(shapeForHit(h, edge))
			return
		}
		s.setShape(s.cursor)
	}
	cx, cy := s.contentPos(w)
	w.emit(PointerEvent{Kind: k, X: cx, Y: cy})
}

func (w *Window) surfaceW() int { l, _, r, _ := w.Frame(); return w.cw + l + r }
func (w *Window) surfaceH() int { _, t, _, b := w.Frame(); return w.ch + t + b }

func (s *Seat) contentPos(w *Window) (float64, float64) {
	l, t, _, _ := w.Frame()
	return s.ptrX - float64(l), s.ptrY - float64(t)
}

func shapeForHit(h hit, edge uint32) Cursor {
	if h != hitEdge {
		return CursorDefault
	}
	switch edge {
	case 1:
		return CursorNResize
	case 2:
		return CursorSResize
	case 4:
		return CursorWResize
	case 8:
		return CursorEResize
	case 5:
		return CursorNWResize
	case 9:
		return CursorNEResize
	case 6:
		return CursorSWResize
	case 10:
		return CursorSEResize
	}
	return CursorDefault
}

// frameButton handles a press on a client-side frame. It reports whether the
// frame consumed the event.
func (s *Seat) frameButton(w *Window, button uint32, down bool) bool {
	h, edge := hitTest(s.ptrX, s.ptrY, w.surfaceW(), w.surfaceH(), w.state.Maximized)
	const btnLeft = 0x110
	if h == hitContent || h == hitNone {
		return false
	}
	if button != btnLeft {
		return true
	}
	toggle := func() {
		if w.state.Maximized {
			w.Unmaximize()
		} else {
			w.Maximize()
		}
	}
	switch h {
	case hitTitle:
		if down {
			now := time.Now()
			if now.Sub(s.lastClick) < 400*time.Millisecond {
				toggle()
				s.lastClick = time.Time{}
				return true
			}
			s.lastClick = now
			w.Move()
		}
	case hitEdge:
		if down {
			w.top.Resize(s.proxy, s.serial, wayland.XdgToplevelResizeEdge(edge))
		}
	case hitClose:
		if !down {
			w.emit(CloseEvent{})
		}
	case hitMaximize:
		if !down {
			toggle()
		}
	case hitMinimize:
		if !down {
			w.Minimize()
		}
	}
	return true
}

// SetCursor sets the cursor shape shown over the application's windows.
// CursorHidden hides it. Without wp-cursor-shape the compositor's default
// cursor stays, except that hiding works everywhere.
func (s *Seat) SetCursor(c Cursor) {
	s.cursor = c
	s.applyCursor()
}

func (s *Seat) applyCursor() {
	c := s.cursor
	if w := s.ptrFocus; w != nil && w.csd {
		if h, e := hitTest(s.ptrX, s.ptrY, w.surfaceW(), w.surfaceH(), w.state.Maximized); h != hitContent {
			c = shapeForHit(h, e)
		}
	}
	s.setShape(c)
}

func (s *Seat) setShape(c Cursor) {
	if s.ptr == nil || s.ptrFocus == nil || s.enterSer == 0 {
		return
	}
	if c == CursorHidden {
		s.ptr.SetCursor(s.enterSer, nil, 0, 0)
		return
	}
	if s.cursorDev != nil {
		s.cursorDev.SetShape(s.enterSer, wayland.WpCursorShapeDeviceV1Shape(c))
		return
	}
	s.themeCursor(c)
}

// ---- relative motion and pointer lock ----

func (s *Seat) bindRelative() {
	g, ok := wayland.Find(s.d.globals, "zwp_relative_pointer_manager_v1")
	if !ok || s.rel != nil {
		return
	}
	m, err := wayland.Bind[wayland.ZwpRelativePointerManagerV1](s.d.reg, g, 1)
	if err != nil {
		return
	}
	s.rel = m.GetRelativePointer(s.ptr)
	s.rel.OnRelativeMotion(func(_, _ uint32, dx, dy, _, _ wayland.Fixed) {
		if s.lockOn != nil {
			s.lockOn.emit(PointerEvent{Kind: PointerRelative, DX: dx.Float64(), DY: dy.Float64()})
		}
	})
}

// Lock locks the pointer to w: it stops moving and PointerRelative events
// carry its motion, until Unlock or the compositor releases the lock (focus
// loss). It needs zwp_pointer_constraints_v1 and a pointer.
func (s *Seat) Lock(w *Window) error {
	if s.ptr == nil {
		return ErrNoSeat
	}
	if s.cons == nil {
		g, ok := wayland.Find(s.d.globals, "zwp_pointer_constraints_v1")
		if !ok {
			return fmt.Errorf("%w: pointer-constraints", ErrUnsupported)
		}
		c, err := wayland.Bind[wayland.ZwpPointerConstraintsV1](s.d.reg, g, 1)
		if err != nil {
			return err
		}
		s.cons = c
	}
	s.Unlock()
	s.lockOn = w
	s.locked = s.cons.LockPointer(w.surf, s.ptr, nil, wayland.ZwpPointerConstraintsV1LifetimePersistent)
	return nil
}

// Unlock releases a pointer lock.
func (s *Seat) Unlock() {
	if s.locked != nil {
		s.locked.Destroy()
		s.locked = nil
	}
	s.lockOn = nil
}

// ---- keyboard ----

func (s *Seat) bindKeyboard() {
	k := s.proxy.GetKeyboard()
	s.kbd = k
	k.OnKeymap(func(format wayland.KeyboardKeymapFormat, fd *os.File, size uint32) {
		defer fd.Close()
		if format != wayland.KeyboardKeymapFormatXkbV1 {
			return
		}
		// The descriptor shares its file offset with the compositor, which may have
		// left it at the end: read from offset 0 explicitly.
		km, err := readKeymap(io.NewSectionReader(fd, 0, int64(size)), size)
		if err != nil {
			if os.Getenv("WAYLAND_DEBUG") != "" {
				fmt.Fprintln(os.Stderr, "wl: keymap:", err)
			}
			return // keep the keymap we have; a malformed one must not end the connection
		}
		s.km, s.xst = km, km.NewState()
	})
	k.OnEnter(func(serial uint32, surf *wayland.Surface, _ []byte) {
		s.serial = serial
		w := s.d.windows[surf]
		s.kbdFocus = w
		if w != nil {
			w.emit(FocusEvent{In: true})
		}
		s.ti.focus(w)
	})
	k.OnLeave(func(serial uint32, surf *wayland.Surface) {
		s.rep.active = false
		w := s.kbdFocus
		s.kbdFocus = nil
		s.ti.focus(nil)
		if w != nil {
			w.emit(FocusEvent{In: false})
		}
	})
	k.OnKey(func(serial, _ uint32, code uint32, state wayland.KeyboardKeyState) {
		s.serial = serial
		down := state == wayland.KeyboardKeyStatePressed
		s.keyEvent(code, down, false)
		switch {
		case down && s.rate > 0 && s.xst != nil && s.xst.Keymap().Repeats(code+8):
			s.rep.active, s.rep.code, s.rep.at = true, code, time.Now().Add(s.delay)
		case !down && s.rep.code == code:
			s.rep.active = false
		}
	})
	k.OnModifiers(func(_, dep, lat, lock, group uint32) {
		if s.xst != nil {
			s.xst.UpdateMask(xkb.Mask{Depressed: xkb.ModMask(dep), Latched: xkb.ModMask(lat), Locked: xkb.ModMask(lock), Group: group})
		}
	})
	if k.Version() >= 4 {
		k.OnRepeatInfo(func(rate, delay int32) {
			// wl_keyboard.repeat_info: rate 0 disables repeat.
			if rate <= 0 || rate > 1000 || delay < 0 || delay > 10000 {
				s.rate, s.rep.active = 0, false
				return
			}
			s.rate, s.delay = int(rate), time.Duration(delay)*time.Millisecond
		})
	}
}

func (s *Seat) keyEvent(code uint32, down, repeat bool) {
	w := s.kbdFocus
	if w == nil || s.xst == nil {
		return
	}
	xc := code + 8 // evdev code to XKB keycode
	ev := KeyEvent{Code: code, Key: s.xst.Key(xc), Down: down, Repeat: repeat, Mods: s.xst.Modifiers()}
	if down {
		ev.Text = s.xst.Text(xc)
	}
	w.emit(ev)
}

func (d *Display) nextRepeat() (time.Time, bool) {
	s := d.seat
	if s == nil || !s.rep.active {
		return time.Time{}, false
	}
	return s.rep.at, true
}

func (d *Display) fireRepeats(now time.Time) {
	s := d.seat
	if s == nil || !s.rep.active || now.Before(s.rep.at) {
		return
	}
	// A stalled loop must not fire a burst: one repeat per call, then the
	// next is scheduled from now.
	s.keyEvent(s.rep.code, true, true)
	s.rep.at = now.Add(time.Second / time.Duration(s.rate))
}

// readKeymap reads a keymap of the given size from r and parses it. The
// size is the compositor's claim and is checked against maxKeymapBytes before
// anything is allocated.
func readKeymap(r io.Reader, size uint32) (*xkb.Keymap, error) {
	if size == 0 || size > maxKeymapBytes {
		return nil, fmt.Errorf("wl: keymap size %d out of range", size)
	}
	buf := make([]byte, size)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, fmt.Errorf("wl: read keymap: %w", err)
	}
	for len(buf) > 0 && buf[len(buf)-1] == 0 { // the text is NUL terminated
		buf = buf[:len(buf)-1]
	}
	return xkb.ParseBytes(buf)
}

// Modifiers returns the modifier keys currently held, as the compositor
// last reported them.
func (s *Seat) Modifiers() keys.Modifiers {
	if s.xst == nil {
		return 0
	}
	return s.xst.Modifiers()
}

// ---- touch ----

func (s *Seat) bindTouch() {
	t := s.proxy.GetTouch()
	s.touch = t
	touchWin := map[int32]*Window{}
	t.OnDown(func(serial, _ uint32, surf *wayland.Surface, id int32, x, y wayland.Fixed) {
		s.serial, s.pressSerial = serial, serial
		w := s.d.windows[surf]
		if w == nil || len(touchWin) >= 64 {
			return
		}
		touchWin[id] = w
		l, tp, _, _ := w.Frame()
		w.emit(TouchEvent{Kind: TouchDown, ID: int(id), X: x.Float64() - float64(l), Y: y.Float64() - float64(tp)})
	})
	t.OnMotion(func(_ uint32, id int32, x, y wayland.Fixed) {
		if w := touchWin[id]; w != nil {
			l, tp, _, _ := w.Frame()
			w.emit(TouchEvent{Kind: TouchMove, ID: int(id), X: x.Float64() - float64(l), Y: y.Float64() - float64(tp)})
		}
	})
	t.OnUp(func(serial, _ uint32, id int32) {
		s.serial = serial
		if w := touchWin[id]; w != nil {
			delete(touchWin, id)
			w.emit(TouchEvent{Kind: TouchUp, ID: int(id)})
		}
	})
	t.OnCancel(func() {
		for id, w := range touchWin {
			w.emit(TouchEvent{Kind: TouchCancel, ID: int(id)})
		}
		clear(touchWin)
	})
}
