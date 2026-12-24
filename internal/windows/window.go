//go:build windows

package windows

import (
	"fmt"
	"math"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/winshare"
	"recursiveai.org/go/oneplatform/placement"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// maxWindowDim bounds a requested window size in pixels.
const maxWindowDim = 16384

// useDefault is CW_USEDEFAULT (0x80000000) as a signed coordinate.
const useDefault int32 = -1 << 31

// win is one top-level, dialog, overlay or popup window. Fields are used only
// on the loop thread.
type win struct {
	taskbar taskbarStatus
	// layered is a window blended with what is behind it, pixel by pixel.
	layered   bool
	popupMenu *contextMenu // the context menu being tracked
	bar       *menuBar     // native menu bar, nil when none; see menubar.go
	b         *be
	hwnd      uintptr
	id        event.WindowID
	spec      backend.WindowSpec
	owner     *win

	scale float64
	dpi   uint32
	title string
	decor backend.Decorations
	// frame is who draws the frame; style and ex are the styles of the window
	// outside fullscreen.
	frame     backend.DecorationKind
	style, ex uint32

	limits backend.Limits

	cw, ch  int // client size in physical pixels
	x, y    int // client origin on the desktop
	created bool
	closed  bool
	focused bool

	fullscreen bool
	saved      struct {
		rect   w32.Rect
		style  uint32
		zoomed bool
	}
	lastState [3]bool

	keepAbove, clickThrough, cursorHidden, locked bool
	cursorOff                                     bool
	textActive                                    bool
	textArea                                      placement.Rect
	cursor                                        backend.Cursor
	grab                                          bool
	posInParent                                   [2]int

	inside, haveLast bool
	lastX, lastY     float32
	btnMask          uint8
	highSurrogate    uint16
	touching         map[uint32]bool
	composing        bool
	preedit          bool // a non-empty composition string was last reported

	dib *w32.DIB

	revokeDrop func()      // set while the window takes drops
	source     *dragSource // the drag this window started

	iconSmall, iconBig uintptr // set by SetIcon, destroyed with the window

	// A hidden window is left hidden by the calls that change its state:
	// ShowWindow and fullscreen would put it on the screen, so what was asked
	// for waits here for Show.
	hidden   bool
	showCmd  int   // SW_MAXIMIZE, SW_MINIMIZE, SW_RESTORE or 0
	wantFull *bool // fullscreen asked for while hidden
}

func (b *be) NewWindow(s backend.WindowSpec) (backend.Window, error) {
	var out *win
	var err error
	if !b.do(func() { out, err = b.create(s) }) {
		return nil, backend.ErrClosed
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (w *win) lg(v int) float64 { return float64(v) / w.scale }
func (w *win) ph(v int) int     { return int(math.Round(float64(v) * w.scale)) }

func (b *be) create(s backend.WindowSpec) (*win, error) {
	w := &win{b: b, id: s.ID, spec: s, title: s.Title, decor: s.Decorations, dpi: b.dpi, touching: map[uint32]bool{}}
	if p, ok := s.Parent.(*win); ok && p != nil && !p.closed {
		w.owner = p
		w.dpi = p.dpi
	}
	w.scale = float64(w.dpi) / 96
	w.limits = s.Limits()

	pw, ph := s.Width, s.Height
	if !s.Pixels {
		pw, ph = w.ph(pw), w.ph(ph)
	}
	if s.Placement != nil && s.Placement.Width > 0 && s.Placement.Height > 0 {
		pw, ph = w.ph(s.Placement.Width), w.ph(s.Placement.Height)
	}
	pw, ph = min(max(pw, 1), maxWindowDim), min(max(ph, 1), maxWindowDim)

	w.chooseStyle(s)
	if s.Transparent {
		w.blend()
	}
	x, y := useDefault, useDefault
	var ownerH uintptr
	if w.owner != nil {
		ownerH = w.owner.hwnd
	}
	switch s.Role {
	case backend.Overlay:
		var ax, ay int
		ax, ay, pw, ph = w.overlayGeometry(pw, ph)
		x, y = int32(ax), int32(ay)
	case backend.Popup:
		var ax, ay int
		ax, ay, pw, ph = w.popupGeometry(pw, ph)
		x, y = int32(ax), int32(ay)
	}
	outer := w32.AdjustWindowRectExForDpi(w32.Rect{Right: int32(pw), Bottom: int32(ph)}, w.style, w.ex, w.dpi)
	if s.Role == backend.Toplevel && s.Placement != nil && s.Placement.HasPosition {
		x, y = int32(s.Placement.X)+outer.Left, int32(s.Placement.Y)+outer.Top
	} else if x != useDefault || y != useDefault {
		x, y = x+outer.Left, y+outer.Top
	}
	// A dialog with no saved place opens over the middle of its owner.
	if s.Role == backend.Dialog && w.owner != nil && (s.Placement == nil || !s.Placement.HasPosition) {
		if r, ok := w32.GetWindowRect(ownerH); ok && !w32.IsIconic(ownerH) {
			mi, found := w32.GetMonitorInfo(w32.MonitorFromWindow(ownerH, w32.MONITOR_DEFAULTTONEAREST))
			if !found {
				mi.Work = r
			}
			x, y = centreOver(r, mi.Work, int32(outer.W()), int32(outer.H()))
		}
	}
	cls := w32.UTF16(windowClass)
	title := w32.UTF16(s.Title)
	registry.mu.Lock()
	registry.pending = w
	registry.mu.Unlock()
	h, err := w32.CreateWindowEx(w.ex, &cls[0], &title[0], w.style|w32.WS_CLIPCHILDREN, x, y, int32(outer.W()), int32(outer.H()), ownerH, 0, b.inst)
	registry.mu.Lock()
	registry.pending = nil
	registry.mu.Unlock()
	if err != nil {
		if w.hwnd != 0 {
			registry.mu.Lock()
			delete(registry.wins, w.hwnd)
			registry.mu.Unlock()
		}
		return nil, fmt.Errorf("%w: %v", backend.ErrNoDisplay, err)
	}
	w.hwnd = h
	b.wins[h] = w
	if s.Role == backend.Toplevel || s.Role == backend.Dialog {
		winshare.Add(h)
	}
	if d := w32.GetDpiForWindow(h); d != 0 && d != w.dpi {
		w.dpi, w.scale = d, float64(d)/96
		if s.Role == backend.Toplevel || s.Role == backend.Dialog {
			// A size in pixels stays; a logical one is worked out again. Either
			// way the frame around it is this monitor's.
			if !s.Pixels {
				pw, ph = w.ph(s.Width), w.ph(s.Height)
			}
			if s.Placement != nil && s.Placement.Width > 0 && s.Placement.Height > 0 {
				pw, ph = w.ph(s.Placement.Width), w.ph(s.Placement.Height)
			}
			w.setClientSize(min(max(pw, 1), maxWindowDim), min(max(ph, 1), maxWindowDim))
		}
	}
	w.refreshGeometry()
	w.created = true
	w32.EnableIME(h, false)
	w.show()
	if s.Role == backend.Toplevel && s.Fullscreen {
		w.setFullscreen(true)
	}
	w.lastState = [3]bool{w.isMaximized(), w.isMinimized(), w.fullscreen}
	if s.Role == backend.Overlay && s.Overlay != nil && s.Overlay.ClickThrough {
		w.setClickThrough(true)
	}
	return w, nil
}

// chooseStyle picks the window styles from the role and decoration choice.
func (w *win) chooseStyle(s backend.WindowSpec) {
	resizable := s.Resizable
	switch s.Role {
	case backend.Overlay:
		w.style = w32.WS_POPUP
		w.ex = w32.WS_EX_TOPMOST | w32.WS_EX_TOOLWINDOW
		if s.Overlay == nil || s.Overlay.Keyboard == 0 {
			w.ex |= w32.WS_EX_NOACTIVATE
		}
		w.frame = backend.FrameNone
		w.keepAbove = true
	case backend.Popup:
		w.style = w32.WS_POPUP
		w.ex = w32.WS_EX_TOOLWINDOW
		if s.Popup == nil || !s.Popup.Grab {
			w.ex |= w32.WS_EX_NOACTIVATE
		}
		w.frame = backend.FrameNone
	default:
		w.ex = w32.WS_EX_APPWINDOW
		switch {
		case w.decor == backend.DecorAuto:
			w.style = w32.WS_OVERLAPPEDWINDOW
			w.frame = backend.FrameServer
			if !resizable {
				w.style &^= w32.WS_THICKFRAME | w32.WS_MAXIMIZEBOX
			}
		case w.decor == backend.DecorClient:
			// The program draws the frame: no system caption, but the window keeps
			// its resize borders' hit testing and min/max boxes.
			w.style = w32.WS_POPUP | w32.WS_THICKFRAME | w32.WS_MINIMIZEBOX | w32.WS_MAXIMIZEBOX
			w.frame = backend.FrameClient
		default:
			w.style = w32.WS_POPUP | w32.WS_MINIMIZEBOX
			w.frame = backend.FrameNone
		}
	}
}

// blend makes the window a layered one, whose picture is all there is of it:
// the system cannot draw a frame there, so a window that would have had the
// system's draws its own.
func (w *win) blend() {
	if w.frame == backend.FrameServer {
		resizable := w.spec.Resizable
		w.style = w32.WS_POPUP | w32.WS_THICKFRAME | w32.WS_MINIMIZEBOX | w32.WS_MAXIMIZEBOX
		if !resizable {
			w.style &^= w32.WS_THICKFRAME | w32.WS_MAXIMIZEBOX
		}
		w.frame = backend.FrameClient
	}
	w.layered = true
	w.ex |= w32.WS_EX_LAYERED
}

// show maps the window without taking the focus when the role asks for that.
func (w *win) show() {
	s := w.spec
	cmd := w32.SW_SHOWNORMAL
	switch {
	case w.ex&w32.WS_EX_NOACTIVATE != 0:
		cmd = w32.SW_SHOWNOACTIVATE
	case s.Role == backend.Toplevel && s.Placement != nil && s.Placement.State == placement.Maximized:
		cmd = w32.SW_MAXIMIZE
	}
	w32.ShowWindow(w.hwnd, cmd)
	if s.Role == backend.Popup && s.Popup != nil && s.Popup.Grab {
		w.grab = true
		w.b.grabber = w
		w32.SetForegroundWindow(w.hwnd)
		w32.SetCapture(w.hwnd)
	}
	if s.Role == backend.Toplevel && s.Placement != nil && s.Placement.State == placement.Fullscreen {
		w.setFullscreen(true)
	}
}

// refreshGeometry reads the client size and origin from the system.
func (w *win) refreshGeometry() {
	if r, ok := w32.GetClientRect(w.hwnd); ok {
		w.cw, w.ch = r.W(), r.H()
	}
	if !w32.IsIconic(w.hwnd) {
		p := w32.ClientToScreen(w.hwnd, w32.Point{})
		w.x, w.y = int(p.X), int(p.Y)
	}
}

// primaryWork returns the primary monitor's work area.
func primaryWork() placement.Rect {
	r := w32.PrimaryWorkArea()
	return placement.Rect{X: int(r.Left), Y: int(r.Top), Width: r.W(), Height: r.H()}
}

// overlayGeometry places an overlay on the primary work area from its anchors
// and margins, in physical pixels (the client area of a frameless window).
func (w *win) overlayGeometry(pw, ph int) (x, y, ow, oh int) {
	o := w.spec.Overlay
	scr := primaryWork()
	ow, oh = pw, ph
	if o == nil {
		return scr.X + (scr.Width-ow)/2, scr.Y + (scr.Height-oh)/2, ow, oh
	}
	const top, bottom, left, right = 1, 2, 4, 8
	m := func(v int) int { return w.ph(v) }
	if o.Anchors&left != 0 && o.Anchors&right != 0 {
		ow = scr.Width - m(o.MarginLeft) - m(o.MarginRight)
	}
	if o.Anchors&top != 0 && o.Anchors&bottom != 0 {
		oh = scr.Height - m(o.MarginTop) - m(o.MarginBottom)
	}
	switch {
	case o.Anchors&left != 0:
		x = scr.X + m(o.MarginLeft)
	case o.Anchors&right != 0:
		x = scr.X + scr.Width - ow - m(o.MarginRight)
	default:
		x = scr.X + (scr.Width-ow)/2
	}
	switch {
	case o.Anchors&top != 0:
		y = scr.Y + m(o.MarginTop)
	case o.Anchors&bottom != 0:
		y = scr.Y + scr.Height - oh - m(o.MarginBottom)
	default:
		y = scr.Y + (scr.Height-oh)/2
	}
	return x, y, max(ow, 1), max(oh, 1)
}

// popupGeometry solves the popup against its parent with the xdg_positioner
// rules of package placement, constrained to the parent's work area.
func (w *win) popupGeometry(pw, ph int) (x, y, ow, oh int) {
	ps, par := w.spec.Popup, w.owner
	if ps == nil || par == nil {
		return 0, 0, pw, ph
	}
	par.refreshGeometry()
	sc := w.scale
	work := primaryWork()
	if mi, ok := w32.GetMonitorInfo(w32.MonitorFromWindow(par.hwnd, w32.MONITOR_DEFAULTTONEAREST)); ok {
		work = placement.Rect{X: int(mi.Work.Left), Y: int(mi.Work.Top), Width: mi.Work.W(), Height: mi.Work.H()}
	}
	con := placement.Rect{X: int(float64(work.X-par.x) / sc), Y: int(float64(work.Y-par.y) / sc),
		Width: int(float64(work.Width) / sc), Height: int(float64(work.Height) / sc)}
	p := placement.Popup{AnchorRect: ps.Anchor, Size: placement.Size{Width: int(math.Round(float64(pw) / sc)), Height: int(math.Round(float64(ph) / sc))},
		Anchor: ps.AnchorEdge, Gravity: ps.Gravity, Offset: ps.Offset, Adjust: ps.Adjust, Constraint: &con}
	r := p.Solve()
	w.posInParent = [2]int{r.X, r.Y}
	ow, oh = w.ph(r.Width), w.ph(r.Height)
	// A size the solver left alone is the one asked for, not its rounding
	// through logical units (100 pixels at 150% would come back as 101).
	if r.Width == p.Size.Width {
		ow = pw
	}
	if r.Height == p.Size.Height {
		oh = ph
	}
	return par.x + w.ph(r.X), par.y + w.ph(r.Y), max(ow, 1), max(oh, 1)
}

// frameSize returns the width and height the frame adds around a client area
// of the window's present styles.
func (w *win) frameSize() (dw, dh int) {
	if w.fullscreen {
		return 0, 0
	}
	r := w32.AdjustWindowRectExForDpi(w32.Rect{Right: 100, Bottom: 100}, w.style, w.ex, w.dpi)
	return r.W() - 100, r.H() - 100
}

// frameOffset returns how far the window rectangle reaches left of and above the client area.
func (w *win) frameOffset() (l, t int) {
	if w.fullscreen {
		return 0, 0
	}
	r := w32.AdjustWindowRectExForDpi(w32.Rect{Right: 100, Bottom: 100}, w.style, w.ex, w.dpi)
	return int(-r.Left), int(-r.Top)
}

// setClientSize resizes the window so its client area is pw x ph pixels.
func (w *win) setClientSize(pw, ph int) {
	dw, dh := w.frameSize()
	w32.SetWindowPos(w.hwnd, 0, 0, 0, int32(pw+dw), int32(ph+dh), w32.SWP_NOMOVE|w32.SWP_NOZORDER|w32.SWP_NOACTIVATE)
}

func (w *win) isMaximized() bool { return !w.closed && w32.IsZoomed(w.hwnd) && !w.fullscreen }
func (w *win) isMinimized() bool { return !w.closed && w32.IsIconic(w.hwnd) }

// Close destroys the window; a second call does nothing.
func (w *win) Close() error {
	w.b.do(func() { w.destroy() })
	return nil
}

func (w *win) destroy() {
	if w.closed {
		return
	}
	w32.DestroyWindow(w.hwnd)
}

// Snapshot returns the window's present properties.
func (w *win) Snapshot() backend.State {
	var st backend.State
	if !w.b.do(func() { st = w.snapshot() }) {
		st.Closed = true
		st.Title = w.title
	}
	return st
}

func (w *win) snapshot() backend.State {
	sc := float32(w.scale)
	st := backend.State{Title: w.title, Scale: sc, DensityDPI: float32(w.dpi), Focused: w.focused, KeepAbove: w.keepAbove,
		CanKeepAbove: true, CanPlace: true, CanPresentPixels: true, ClickThrough: w.clickThrough,
		Transparent: w.layered, CursorHidden: w.cursorHidden || w.locked, CursorLocked: w.locked, TextInputActive: w.textActive,
		Closed: w.closed, PosInParentX: w.posInParent[0], PosInParentY: w.posInParent[1], Decoration: w.frame}
	if w.closed {
		return st
	}
	st.Maximized, st.Minimized, st.Fullscreen = w.isMaximized(), w.isMinimized(), w.fullscreen
	if st.Hidden = w.hidden; st.Hidden {
		// What Show will bring back.
		if w.showCmd != 0 {
			st.Maximized, st.Minimized = w.showCmd == w32.SW_MAXIMIZE, w.showCmd == w32.SW_MINIMIZE
		}
		if w.wantFull != nil {
			st.Fullscreen = *w.wantFull
		}
	}
	st.X, st.Y = w.x, w.y
	st.Width, st.Height = int(math.Round(w.lg(w.cw))), int(math.Round(w.lg(w.ch)))
	// Insets stay zero: the frame is reported as Decoration, and the client
	// rectangle (Width, Height, X, Y) is exact, so a program never has to
	// subtract a frame from the content area.
	if w.fullscreen {
		st.Decoration = backend.FrameNone
	}
	return st
}

// Native returns the surface seam: the module handle and the window handle.
func (w *win) Native() backend.Handle {
	return backend.Handle{Kind: backend.Win32, Display: w.b.inst, Window: uint64(w.hwnd)}
}

// SetTitle sets the caption.
func (w *win) SetTitle(t string) {
	w.b.do(func() {
		if w.closed {
			return
		}
		w.title = t
		w32.SetWindowText(w.hwnd, t)
	})
}

// SetIcon gives the window its own title bar and task switcher icons from the
// pictures; it reports false when there is none to use. A theme name has no
// meaning here.
func (w *win) SetIcon(icons []backend.Icon, name string) (ok bool) {
	w.b.do(func() {
		if w.closed {
			return
		}
		// SM_CXSMICON and SM_CXICON: the title bar's and the task switcher's.
		small := makeIcon(icons, int(w32.GetSystemMetrics(49)))
		big := makeIcon(icons, int(w32.GetSystemMetrics(11)))
		// https://learn.microsoft.com/windows/win32/winmsg/wm-seticon
		const wmSetIcon, iconSmall, iconBig = 0x80, 0, 1
		w32.SendMessage(w.hwnd, wmSetIcon, iconSmall, small)
		w32.SendMessage(w.hwnd, wmSetIcon, iconBig, big)
		w.destroyIcons()
		w.iconSmall, w.iconBig = small, big
		ok = small != 0 || big != 0
	})
	return ok
}

func (w *win) destroyIcons() {
	for _, h := range []uintptr{w.iconSmall, w.iconBig} {
		if h != 0 {
			w32.DestroyIcon(h)
		}
	}
	w.iconSmall, w.iconBig = 0, 0
}

// makeIcon builds a size x size icon from the smallest picture at least that
// big, or the biggest there is; 0 when none is usable.
func makeIcon(icons []backend.Icon, size int) uintptr {
	if size <= 0 {
		size = 16
	}
	var best *backend.Icon
	for i := range icons {
		c := &icons[i]
		if c.Width <= 0 || c.Height <= 0 || c.Width > 4096 || c.Height > 4096 || len(c.RGBA) < c.Width*c.Height*4 {
			continue
		}
		if best == nil || (best.Width < size && c.Width > best.Width) || (c.Width >= size && c.Width < best.Width) {
			best = c
		}
	}
	if best == nil {
		return 0
	}
	bgra := make([]byte, size*size*4)
	for y := range size {
		for x := range size {
			src := best.RGBA[((y*best.Height/size)*best.Width+x*best.Width/size)*4:]
			dst := bgra[(y*size+x)*4:]
			dst[0], dst[1], dst[2], dst[3] = src[2], src[1], src[0], src[3]
		}
	}
	h, err := w32.CreateIcon(size, size, bgra)
	if err != nil {
		return 0
	}
	return h
}

// Resize resizes the content area to w x h logical pixels.
func (w *win) Resize(cw, chh int) {
	w.b.do(func() {
		if w.closed || w.fullscreen || w.isMaximized() {
			return
		}
		w.setClientSize(min(max(w.ph(cw), 1), maxWindowDim), min(max(w.ph(chh), 1), maxWindowDim))
	})
}

// SetSizeLimits sets the content size limits in logical pixels; zero is none.
func (w *win) SetSizeLimits(minW, minH, maxW, maxH int) {
	w.b.do(func() {
		w.limits = backend.Limits{MinW: minW, MinH: minH, MaxW: maxW, MaxH: maxH}
		if w.closed || w.fullscreen || w.isMaximized() || w.isMinimized() {
			return
		}
		// Re-apply the size so the new limits clamp it (WM_GETMINMAXINFO runs on a size change).
		w.setClientSize(w.cw, w.ch)
	})
}

// showState applies a show state now, or at the next Show of a hidden window.
func (w *win) showState(cmd int) {
	if w.hidden {
		w.showCmd = cmd
		return
	}
	w32.ShowWindow(w.hwnd, cmd)
}

var _ backend.Hider = (*win)(nil)

// SetVisible implements [backend.Hider] with ShowWindow
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-showwindow).
// Owned windows stay as they are.
func (w *win) SetVisible(on bool) error {
	var err error
	if !w.b.do(func() {
		if w.closed {
			err = backend.ErrClosed
			return
		}
		w.setVisible(on)
	}) {
		return backend.ErrClosed
	}
	return err
}

// setVisible runs on the window's thread.
func (w *win) setVisible(on bool) {
	if w.hidden == !on {
		return
	}
	if !on {
		w.hidden = true
		w32.ShowWindow(w.hwnd, w32.SW_HIDE)
		return
	}
	w.hidden = false
	cmd := w.showCmd
	switch {
	case cmd != 0:
	case w.ex&w32.WS_EX_NOACTIVATE != 0:
		cmd = w32.SW_SHOWNA
	default:
		cmd = w32.SW_SHOW
	}
	full := w.wantFull
	w.showCmd, w.wantFull = 0, nil
	w32.ShowWindow(w.hwnd, cmd)
	if full != nil {
		w.setFullscreen(*full)
	}
}

// MoveTo places the client area's top left corner at x, y on the desktop.
func (w *win) MoveTo(x, y int) error {
	w.b.do(func() {
		if w.closed || w.fullscreen {
			return
		}
		l, t := w.frameOffset()
		w32.SetWindowPos(w.hwnd, 0, int32(x-l), int32(y-t), 0, 0, w32.SWP_NOSIZE|w32.SWP_NOZORDER|w32.SWP_NOACTIVATE)
	})
	return nil
}

// Maximize maximizes the window.
func (w *win) Maximize() {
	w.b.do(func() {
		if w.closed {
			return
		}
		if w.fullscreen || w.hidden {
			w.setFullscreen(false)
		}
		w.showState(w32.SW_MAXIMIZE)
	})
}

// Minimize minimizes the window.
func (w *win) Minimize() {
	w.b.do(func() {
		if !w.closed {
			w.showState(w32.SW_MINIMIZE)
		}
	})
}

// Restore undoes fullscreen, maximize and minimize.
func (w *win) Restore() {
	w.b.do(func() {
		if w.closed {
			return
		}
		if w.fullscreen || w.hidden {
			w.setFullscreen(false)
		}
		if w.hidden || w32.IsIconic(w.hwnd) || w32.IsZoomed(w.hwnd) {
			w.showState(w32.SW_RESTORE)
		}
	})
}

// SetFullscreen covers the whole monitor without a frame, or goes back.
func (w *win) SetFullscreen(on bool) {
	w.b.do(func() {
		if !w.closed {
			w.setFullscreen(on)
		}
	})
}

func (w *win) setFullscreen(on bool) {
	if w.spec.Role == backend.Popup || w.spec.Role == backend.Overlay {
		return
	}
	if w.hidden {
		w.wantFull = &on
		return
	}
	if on == w.fullscreen {
		return
	}
	if on {
		w.saved.zoomed = w32.IsZoomed(w.hwnd)
		w.saved.style = uint32(w32.GetWindowLongPtr(w.hwnd, w32.GWL_STYLE))
		if w.saved.zoomed {
			w32.ShowWindow(w.hwnd, w32.SW_RESTORE)
		}
		w.saved.rect, _ = w32.GetWindowRect(w.hwnd)
		mi, ok := w32.GetMonitorInfo(w32.MonitorFromWindow(w.hwnd, w32.MONITOR_DEFAULTTONEAREST))
		if !ok {
			return
		}
		w.fullscreen = true
		w32.SetWindowLongPtr(w.hwnd, w32.GWL_STYLE, uintptr((w.saved.style&^w32.WS_OVERLAPPEDWINDOW)|w32.WS_POPUP))
		w32.SetWindowPos(w.hwnd, 0, mi.Monitor.Left, mi.Monitor.Top, int32(mi.Monitor.W()), int32(mi.Monitor.H()),
			w32.SWP_NOZORDER|w32.SWP_FRAMECHANGED|w32.SWP_NOACTIVATE)
	} else {
		w.fullscreen = false
		w32.SetWindowLongPtr(w.hwnd, w32.GWL_STYLE, uintptr(w.saved.style))
		r := w.saved.rect
		w32.SetWindowPos(w.hwnd, 0, r.Left, r.Top, int32(r.W()), int32(r.H()), w32.SWP_NOZORDER|w32.SWP_FRAMECHANGED|w32.SWP_NOACTIVATE)
		if w.saved.zoomed {
			w32.ShowWindow(w.hwnd, w32.SW_MAXIMIZE)
		}
	}
	w.refreshGeometry()
	w.emitState()
}

// SetKeepAbove puts the window in the topmost band or back.
func (w *win) SetKeepAbove(on bool) error {
	w.b.do(func() {
		if w.closed {
			return
		}
		after := w32.HWND_NOTOPMOST
		if on {
			after = w32.HWND_TOPMOST
		}
		w32.SetWindowPos(w.hwnd, after, 0, 0, 0, 0, w32.SWP_NOMOVE|w32.SWP_NOSIZE|w32.SWP_NOACTIVATE)
		w.keepAbove = on
	})
	return nil
}

// Activate brings the window to the foreground. Windows lets a process do so
// only when it received the last input event or was allowed by the foreground
// process; otherwise the call returns an *ActivationUnavailableError.
func (w *win) Activate(token string) error {
	var err error
	w.b.do(func() {
		if w.closed {
			err = backend.ErrClosed
			return
		}
		w.setVisible(true)
		if w32.IsIconic(w.hwnd) {
			w32.ShowWindow(w.hwnd, w32.SW_RESTORE)
		}
		if !w32.SetForegroundWindow(w.hwnd) {
			// Joining the foreground thread's input queue is the documented way
			// for a process that is allowed to set the foreground window.
			cur := w32.CurrentThreadID()
			fg := w32.GetForegroundWindow()
			ft, _ := w32.WindowThreadProcess(fg)
			if ft != 0 && ft != cur && w32.AttachThreadInput(cur, ft, true) {
				w32.BringWindowToTop(w.hwnd)
				w32.SetForegroundWindow(w.hwnd)
				w32.AttachThreadInput(cur, ft, false)
			}
		}
		if w32.GetForegroundWindow() != w.hwnd {
			err = &backend.ActivationUnavailableError{
				Message:     "Windows refused to bring the window to the foreground: the process did not receive the last input event",
				Requirement: "the foreground process allows this one (windows.AllowForeground), or the user interacts with the window first",
			}
		}
	})
	return err
}

var cursorIDs = [...]uintptr{backend.CursorDefault: w32.IDC_ARROW, backend.CursorText: w32.IDC_IBEAM, backend.CursorPointer: w32.IDC_HAND,
	backend.CursorCrosshair: w32.IDC_CROSS, backend.CursorMove: w32.IDC_SIZEALL, backend.CursorWait: w32.IDC_WAIT,
	backend.CursorNotAllowed: w32.IDC_NO, backend.CursorResizeEW: w32.IDC_SIZEWE, backend.CursorResizeNS: w32.IDC_SIZENS,
	backend.CursorResizeNESW: w32.IDC_SIZENESW, backend.CursorResizeNWSE: w32.IDC_SIZENWSE,
	backend.CursorContextMenu:  w32.IDC_ARROW,
	backend.CursorHelp:         w32.IDC_HELP,
	backend.CursorProgress:     w32.IDC_APPSTARTING,
	backend.CursorCell:         w32.IDC_CROSS,
	backend.CursorVerticalText: w32.IDC_IBEAM,
	backend.CursorAlias:        w32.IDC_ARROW,
	backend.CursorCopy:         w32.IDC_ARROW,
	backend.CursorNoDrop:       w32.IDC_NO,
	backend.CursorGrab:         w32.IDC_HAND,
	backend.CursorGrabbing:     w32.IDC_SIZEALL,
	backend.CursorAllScroll:    w32.IDC_SIZEALL,
	backend.CursorColResize:    w32.IDC_SIZEWE,
	backend.CursorRowResize:    w32.IDC_SIZENS,
	backend.CursorResizeN:      w32.IDC_SIZENS,
	backend.CursorResizeE:      w32.IDC_SIZEWE,
	backend.CursorResizeS:      w32.IDC_SIZENS,
	backend.CursorResizeW:      w32.IDC_SIZEWE,
	backend.CursorResizeNE:     w32.IDC_SIZENESW,
	backend.CursorResizeNW:     w32.IDC_SIZENWSE,
	backend.CursorResizeSE:     w32.IDC_SIZENWSE,
	backend.CursorResizeSW:     w32.IDC_SIZENESW,
	backend.CursorZoomIn:       w32.IDC_ARROW,
	backend.CursorZoomOut:      w32.IDC_ARROW}

// SetCursor sets the pointer shape over the window.
func (w *win) SetCursor(c backend.Cursor) {
	w.b.do(func() {
		w.cursor = c
		w.applyCursor()
	})
}

// applyCursor shows the cursor the window wants when the pointer is over its client area.
func (w *win) applyCursor() {
	if w.closed || w32.GetForegroundWindow() == 0 && !w.inside {
		return
	}
	p := w32.GetCursorPos()
	if !w.inside && !w.pointOverClient(p) {
		return
	}
	w32.SetCursor(w.cursorHandle())
}

// syncCursorVisibility keeps the system's cursor display counter balanced:
// the cursor is hidden while the program asked for it or the pointer is locked
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-showcursor).
func (w *win) syncCursorVisibility() {
	want := w.cursorHidden || w.locked
	if want == w.cursorOff {
		return
	}
	w.cursorOff = want
	w32.ShowCursor(!want)
}

func (w *win) cursorHandle() uintptr {
	id := cursorIDs[backend.CursorDefault]
	if int(w.cursor) < len(cursorIDs) {
		id = cursorIDs[w.cursor]
	}
	return w32.LoadCursor(id)
}

func (w *win) pointOverClient(screen w32.Point) bool {
	c := w32.ScreenToClient(w.hwnd, screen)
	return c.X >= 0 && c.Y >= 0 && int(c.X) < w.cw && int(c.Y) < w.ch
}

// SetCursorHidden hides the pointer over the window.
func (w *win) SetCursorHidden(hidden bool) {
	w.b.do(func() {
		w.cursorHidden = hidden
		w.syncCursorVisibility()
		w.applyCursor()
	})
}

// SetCursorLocked pins the pointer where it is, hides it and reports raw
// relative motion (WM_INPUT) until unlocked.
func (w *win) SetCursorLocked(locked bool) {
	w.b.do(func() {
		if w.closed || w.locked == locked {
			return
		}
		w.locked = locked
		if locked {
			p := w32.GetCursorPos()
			r := w32.Rect{Left: p.X, Top: p.Y, Right: p.X + 1, Bottom: p.Y + 1}
			w32.ClipCursor(&r)
			w32.RegisterRawMouse(w.hwnd, true)
		} else {
			w32.ClipCursor(nil)
			w32.RegisterRawMouse(w.hwnd, false)
			w.haveLast = false
		}
		w.syncCursorVisibility()
		w.applyCursor()
	})
}

// SetClickThrough lets mouse input fall to the window below
// (WS_EX_TRANSPARENT on a layered window).
func (w *win) SetClickThrough(on bool) error {
	w.b.do(func() { w.setClickThrough(on) })
	return nil
}

func (w *win) setClickThrough(on bool) {
	{
		if w.closed {
			return
		}
		ex := uint32(w32.GetWindowLongPtr(w.hwnd, w32.GWL_EXSTYLE))
		if on {
			ex |= w32.WS_EX_LAYERED | w32.WS_EX_TRANSPARENT
		} else {
			ex &^= w32.WS_EX_TRANSPARENT
		}
		w32.SetWindowLongPtr(w.hwnd, w32.GWL_EXSTYLE, uintptr(ex))
		// Never on a transparent window: UpdateLayeredWindow fails after it.
		if on && !w.layered {
			w32.SetLayeredAlpha(w.hwnd, 255)
		}
		w.ex = ex
		w.clickThrough = on
	}
}

// SetTextInput attaches the input method while a text field is active and
// places its candidate window beside the caret.
func (w *win) SetTextInput(ti backend.TextInput) error {
	w.b.do(func() {
		if w.closed {
			return
		}
		if ti.Active != w.textActive {
			w32.EnableIME(w.hwnd, ti.Active)
		}
		w.textActive, w.textArea = ti.Active, ti.Area
		if !ti.Active {
			return
		}
		if ctx := w32.IMEContext(w.hwnd); ctx != 0 {
			a := ti.Area
			caret := w32.Rect{Left: int32(w.ph(a.X)), Top: int32(w.ph(a.Y)), Right: int32(w.ph(a.X + a.Width)), Bottom: int32(w.ph(a.Y + a.Height))}
			w32.SetIMEWindows(ctx, w32.Point{X: caret.Left, Y: caret.Top}, caret)
			w32.ReleaseIMEContext(w.hwnd, ctx)
		}
	})
	return nil
}

// ApplyPlacement restores a saved position, size and state.
func (w *win) ApplyPlacement(p placement.Window) {
	w.b.do(func() {
		if w.closed {
			return
		}
		if w.fullscreen || w.hidden {
			w.setFullscreen(false)
		}
		if w32.IsZoomed(w.hwnd) || w32.IsIconic(w.hwnd) {
			w.showState(w32.SW_RESTORE)
		} else {
			w.showCmd = 0
		}
		if p.Width > 0 && p.Height > 0 {
			w.setClientSize(w.ph(p.Width), w.ph(p.Height))
		}
		if p.HasPosition {
			l, t := w.frameOffset()
			w32.SetWindowPos(w.hwnd, 0, int32(p.X-l), int32(p.Y-t), 0, 0, w32.SWP_NOSIZE|w32.SWP_NOZORDER|w32.SWP_NOACTIVATE)
		}
		switch p.State {
		case placement.Maximized:
			w.showState(w32.SW_MAXIMIZE)
		case placement.Fullscreen:
			w.setFullscreen(true)
		}
	})
}

// StartMove begins an interactive move from the press that is down.
func (w *win) StartMove() { w.startDrag(w32.HTCAPTION) }

// StartResize begins an interactive resize; edge is 1 top, 2 bottom, 4 left, 8 right.
func (w *win) StartResize(edge int) {
	ht := map[int]uintptr{1: w32.HTTOP, 2: w32.HTBOTTOM, 4: w32.HTLEFT, 8: w32.HTRIGHT, 5: w32.HTTOPLEFT, 9: w32.HTTOPRIGHT,
		6: w32.HTBOTTOMLEFT, 10: w32.HTBOTTOMRIGHT}[edge]
	if ht != 0 {
		w.startDrag(ht)
	}
}

// startDrag hands the held press to the system's move or size loop. The loop
// runs inside the window procedure, so the request is posted, not waited for.
func (w *win) startDrag(ht uintptr) {
	w.b.post(func() {
		if w.closed {
			return
		}
		p := w32.GetCursorPos()
		w32.ReleaseCapture()
		w32.PostMessage(w.hwnd, w32.WM_NCLBUTTONDOWN, ht, uintptr(uint16(p.X))|uintptr(uint16(p.Y))<<16)
	})
}

// ShowWindowMenu opens the system menu at a client point.
func (w *win) ShowWindowMenu(x, y int) {
	w.b.post(func() {
		if w.closed {
			return
		}
		p := w32.ClientToScreen(w.hwnd, w32.Point{X: int32(w.ph(x)), Y: int32(w.ph(y))})
		if cmd := w32.ShowSystemMenu(w.hwnd, p.X, p.Y); cmd != 0 {
			w32.PostMessage(w.hwnd, w32.WM_SYSCOMMAND, cmd, 0)
		}
	})
}

// PresentWouldBlock reports false: presenting copies into a bitmap and blits at once.
func (w *win) PresentWouldBlock(strict bool) bool { return false }

func (w *win) emitState() {
	st := [3]bool{w.isMaximized(), w.isMinimized(), w.fullscreen}
	if st == w.lastState || !w.created {
		return
	}
	w.lastState = st
	w.b.emit(event.StateChanged{Target: event.Target{Window: w.id}, Maximized: st[0], Minimized: st[1], Fullscreen: st[2]})
}

// centreOver is where a frame of the given size sits over the middle of owner,
// kept inside work; one too large for it starts at its top left, where the
// title bar is.
func centreOver(owner, work w32.Rect, width, height int32) (x, y int32) {
	x = owner.Left + (int32(owner.W())-width)/2
	y = owner.Top + (int32(owner.H())-height)/2
	return max(min(x, work.Right-width), work.Left), max(min(y, work.Bottom-height), work.Top)
}
