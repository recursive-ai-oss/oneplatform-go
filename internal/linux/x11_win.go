//go:build linux

package linux

import (
	"context"
	"os"
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/x11"
	"recursiveai.org/go/oneplatform/placement"
)

// x11Win is one X window.
type x11Win struct {
	acceptDrops bool
	drag        *x11Drag // the drag over the window
	rotation    float64  // of the pinch in progress, in degrees

	b      *x11Backend
	id     event.WindowID
	xid    x11.Window
	spec   backend.WindowSpec
	parent *x11Win
	gc     x11.GC

	// Geometry of the content in pixels, relative to the root.
	x, y, pw, ph int
	scale        float32
	limits       backend.Limits
	title        string

	focused, maximized, minimized, fullscreen, keepAbove bool
	frame                                                [4]int // left, right, top, bottom from _NET_FRAME_EXTENTS
	haveFrame                                            bool
	clickThrough                                         bool
	cursorHidden, cursorLocked                           bool
	textActive                                           bool
	textArea                                             placement.Rect
	closed                                               bool
	hidden                                               bool
	mapped                                               bool
	pointerIn                                            bool
	px, py                                               float32
	posInParent                                          [2]int
	overrideRedirect                                     bool
	wantPos                                              bool
	fixPos                                               *[2]int // content position to restore once the frame's extents are known
	cursor                                               x11.Cursor
	pres                                                 *presenter
	dma                                                  *dmaPresenter
	decor                                                backend.Decorations
}

const baseEvents = x11.MaskKeyPress | x11.MaskKeyRelease | x11.MaskButtonPress | x11.MaskButtonRelease |
	x11.MaskEnterWindow | x11.MaskLeaveWindow | x11.MaskPointerMotion | x11.MaskExposure |
	x11.MaskStructureNotify | x11.MaskFocusChange | x11.MaskPropertyChange | x11.MaskVisibilityChange

func (b *x11Backend) NewWindow(s backend.WindowSpec) (backend.Window, error) {
	w := &x11Win{b: b, id: s.ID, spec: s, scale: b.scale, title: s.Title, decor: s.Decorations, limits: s.Limits()}
	if p, ok := s.Parent.(*x11Win); ok {
		w.parent = p
	}
	sc := float64(w.scale)
	pw, ph := s.Width, s.Height
	if !s.Pixels {
		pw, ph = int(float64(pw)*sc+0.5), int(float64(ph)*sc+0.5)
	}
	pw, ph = max(pw, 1), max(ph, 1)
	if pw > 16384 || ph > 16384 {
		pw, ph = min(pw, 16384), min(ph, 16384)
	}
	w.pw, w.ph = pw, ph
	if s.Placement != nil && s.Placement.Width > 0 && s.Placement.Height > 0 {
		w.pw, w.ph = int(float64(s.Placement.Width)*sc+0.5), int(float64(s.Placement.Height)*sc+0.5)
	}
	if err := w.create(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *x11Win) create() error {
	b := w.b
	s := w.spec
	id, err := b.c.NewWindowID()
	if err != nil {
		return err
	}
	w.xid = id
	attrs := x11.WindowAttributes{Mask: x11.CWBackPixel | x11.CWEventMask | x11.CWBitGravity, BackPixel: b.scr.BlackPixel,
		EventMask: baseEvents, BitGravity: 1}
	parent := b.root
	x, y := 0, 0
	switch s.Role {
	case backend.Popup:
		attrs.Mask |= x11.CWOverrideRedirect | x11.CWSaveUnder
		attrs.OverrideRedirect = true
		attrs.SaveUnder = true
		w.overrideRedirect = true
		x, y = w.popupPosition()
	case backend.Overlay:
		if s.Overlay != nil {
			x, y, w.pw, w.ph = w.overlayGeometry()
		}
	}
	if s.Placement != nil && s.Placement.HasPosition && s.Role == backend.Toplevel {
		x, y = s.Placement.X, s.Placement.Y
		w.wantPos = true
		w.fixPos = &[2]int{x, y}
	}
	if s.Role == backend.Overlay {
		w.wantPos = true
	}
	w.x, w.y = x, y
	params := x11.CreateWindowParams{Parent: parent, X: int16(x), Y: int16(y),
		Width: uint16(w.pw), Height: uint16(w.ph), Class: x11.InputOutput}
	if s.Transparent {
		visual, err := b.argbVisual()
		if err != nil {
			return err
		}
		cmap, err := b.c.NewColormapID()
		if err != nil {
			return err
		}
		if err := b.c.CreateColormap(cmap, 0, b.root, visual); err != nil {
			return err
		}
		defer func() { _ = b.c.FreeColormap(cmap) }() // the window keeps what it needs
		// A depth other than the parent's needs a border pixel and a colormap.
		attrs.Mask |= x11.CWColormap | x11.CWBorderPixel
		attrs.Colormap, attrs.BackPixel, params.Depth, params.Visual = cmap, 0, 32, visual
	}
	params.Attrs = attrs
	if err := b.c.CreateWindow(id, params); err != nil {
		return err
	}
	b.wins[w.xid] = w
	b.order = append(b.order, w)
	gc, err := b.c.NewGCID()
	if err == nil {
		w.gc = gc
		_ = b.c.CreateGC(gc, x11.Drawable(id), x11.GCValues{})
	}
	if b.xi != nil {
		w.selectXI()
	}
	if s.Role != backend.Popup {
		w.setHints()
	}
	if s.Role == backend.Popup && s.Popup != nil && s.Popup.Grab {
		// grabbed after mapping
	}
	if s.Role == backend.Overlay && s.Overlay != nil && s.Overlay.ClickThrough {
		_ = w.SetClickThrough(true) // before mapping, so the window manager sees the shape when it frames the window
	}
	// A window manager that reads no _NET_WM_ICON when it first manages a window
	// may write its own default, so the icon goes on before the window is mapped.
	if len(s.Icons) > 0 {
		w.SetIcon(s.Icons, s.AppID)
	}
	_ = b.c.MapWindow(id)
	w.mapped = true
	if s.Role == backend.Popup {
		w.grabPopup()
	}
	if s.Role == backend.Toplevel || s.Role == backend.Dialog {
		w.afterMap()
	}
	if err := b.c.Sync(context.Background()); err != nil {
		return err
	}
	return nil
}

// afterMap waits briefly for the window manager's first configure so the
// geometry the program reads is the real one.
func (w *x11Win) afterMap() {
	if !w.b.hasWM() {
		return
	}
	w.b.waitFor(1500*time.Millisecond, func() bool { return w.haveFrame || w.b.c.Err() != nil })
}

func (w *x11Win) selectXI() {
	b := w.b
	mask := x11.XIMask(x11.XITouchBegin, x11.XITouchUpdate, x11.XITouchEnd)
	if w.Gestures() != 0 {
		mask |= x11.XIMask(x11.XIGesturePinchBegin, x11.XIGesturePinchUpdate, x11.XIGesturePinchEnd,
			x11.XIGestureSwipeBegin, x11.XIGestureSwipeUpdate, x11.XIGestureSwipeEnd)
	}
	_ = b.xi.SelectEvents(w.xid, x11.XIEventMask{Device: x11.XIAllMasterDevices, Mask: mask})
}

func (w *x11Win) setHints() {
	b := w.b
	c := b.c
	s := w.spec
	name := s.AppID
	if name == "" {
		name = "oneplatform"
	}
	_ = c.ChangeProperty(x11.PropModeReplace, w.xid, x11.AtomWMClass, x11.AtomString, 8, []byte(name+"\x00"+name+"\x00"))
	w.setTitle(s.Title)
	if h, err := os.Hostname(); err == nil {
		_ = c.SetPropertyString(w.xid, x11.AtomWMClientMachine, x11.AtomString, h)
	}
	b.setCard32(w.xid, b.atom("_NET_WM_PID"), x11.AtomCardinal, uint32(os.Getpid()))
	b.setCard32(w.xid, b.atom("WM_PROTOCOLS"), x11.AtomAtom, uint32(b.atom("WM_DELETE_WINDOW")), uint32(b.atom("_NET_WM_PING")))
	b.setCard32(w.xid, x11.AtomWMHints, x11.AtomWMHints, 1, 1, 1, 0, 0, 0, 0, 0, 0) // InputHint: input true, NormalState
	w.setSizeHints(w.limits)
	typ := "_NET_WM_WINDOW_TYPE_NORMAL"
	var state []uint32
	switch s.Role {
	case backend.Dialog:
		typ = "_NET_WM_WINDOW_TYPE_DIALOG"
		if w.parent != nil {
			b.setCard32(w.xid, x11.AtomWMTransientFor, x11.AtomWindow, uint32(w.parent.xid))
		}
	case backend.Overlay:
		typ = "_NET_WM_WINDOW_TYPE_DOCK"
		state = append(state, uint32(b.atom("_NET_WM_STATE_ABOVE")), uint32(b.atom("_NET_WM_STATE_STICKY")),
			uint32(b.atom("_NET_WM_STATE_SKIP_TASKBAR")), uint32(b.atom("_NET_WM_STATE_SKIP_PAGER")))
		w.keepAbove = true
		w.setStrut()
	}
	b.setCard32(w.xid, b.atom("_NET_WM_WINDOW_TYPE"), x11.AtomAtom, uint32(b.atom(typ)))
	if s.Fullscreen {
		state = append(state, uint32(b.atom("_NET_WM_STATE_FULLSCREEN")))
		w.fullscreen = true
	}
	if s.Placement != nil && s.Role == backend.Toplevel {
		switch s.Placement.State {
		case placement.Maximized:
			state = append(state, uint32(b.atom("_NET_WM_STATE_MAXIMIZED_HORZ")), uint32(b.atom("_NET_WM_STATE_MAXIMIZED_VERT")))
			w.maximized = true
		case placement.Fullscreen:
			state = append(state, uint32(b.atom("_NET_WM_STATE_FULLSCREEN")))
			w.fullscreen = true
		}
	}
	if len(state) > 0 {
		b.setCard32(w.xid, b.atom("_NET_WM_STATE"), x11.AtomAtom, state...)
	}
	if s.Decorations != backend.DecorAuto {
		// Motif hints: flags=decorations, decorations=0 asks for no frame.
		b.setCard32(w.xid, b.atom("_MOTIF_WM_HINTS"), b.atom("_MOTIF_WM_HINTS"), 2, 0, 0, 0, 0)
	}
	if s.Role == backend.Overlay {
		b.setCard32(w.xid, b.atom("_MOTIF_WM_HINTS"), b.atom("_MOTIF_WM_HINTS"), 2, 0, 0, 0, 0)
	}
}

func (w *x11Win) setTitle(t string) {
	b := w.b
	w.title = t
	_ = b.c.SetPropertyString(w.xid, x11.AtomWMName, b.atom("UTF8_STRING"), t)
	_ = b.c.SetPropertyString(w.xid, b.atom("_NET_WM_NAME"), b.atom("UTF8_STRING"), t)
}

// setSizeHints writes WM_NORMAL_HINTS. Zero limits are none; a window that is
// not resizable gets equal minimum and maximum.
func (w *x11Win) setSizeHints(limits backend.Limits) {
	w.b.setCard32(w.xid, x11.AtomWMNormalHints, x11.AtomWMSizeHints, w.sizeHints(limits)...)
}

// sizeHints is the content of WM_NORMAL_HINTS, in the server's pixels.
func (w *x11Win) sizeHints(limits backend.Limits) []uint32 {
	const (
		pMin = 1 << 4
		pMax = 1 << 5
		pSz  = 1 << 3
		uSz  = 1 << 1
	)
	flags := uint32(uSz | pSz) // size given by the user
	if w.wantPos {
		flags |= 1 // USPosition
	}
	l := limits.Pixels(float64(w.scale))
	var mn, mx [2]uint32
	if l.MinW > 0 || l.MinH > 0 {
		flags |= pMin
		mn = [2]uint32{uint32(max(l.MinW, 1)), uint32(max(l.MinH, 1))}
	}
	if l.MaxW > 0 || l.MaxH > 0 {
		flags |= pMax
		mx = [2]uint32{uint32(max(l.MaxW, 0)), uint32(max(l.MaxH, 0))}
		if l.MaxW <= 0 {
			mx[0] = 32767
		}
		if l.MaxH <= 0 {
			mx[1] = 32767
		}
	}
	if !w.spec.Resizable && w.spec.Role != backend.Popup {
		flags |= pMin | pMax
		mn, mx = [2]uint32{uint32(w.pw), uint32(w.ph)}, [2]uint32{uint32(w.pw), uint32(w.ph)}
	}
	return []uint32{flags, uint32(int32(w.x)), uint32(int32(w.y)), uint32(w.pw), uint32(w.ph),
		mn[0], mn[1], mx[0], mx[1], 0, 0, 0, 0, 0, 0, uint32(w.pw), uint32(w.ph), 1}
}

func (w *x11Win) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	b := w.b
	if g := w.drag; g != nil && g.offer != nil {
		// A source waiting on a dropped drag is told it failed.
		g.finish(g.offer.Dropped(), event.DragNone)
		g.offer.End()
		w.drag = nil
	}
	if b.grab == w {
		b.grab = nil
		_ = b.c.UngrabPointer(x11.CurrentTime)
		_ = b.c.UngrabKeyboard(x11.CurrentTime)
	}
	if w.dma != nil {
		w.dma.free()
	}
	if w.pres != nil {
		w.pres.free()
	}
	if w.cursorLocked {
		_ = b.c.UngrabPointer(x11.CurrentTime)
	}
	_ = b.c.DestroyWindow(w.xid)
	_ = b.c.Sync(context.Background())
	delete(b.wins, w.xid)
	for i, o := range b.order {
		if o == w {
			b.order = append(b.order[:i], b.order[i+1:]...)
			break
		}
	}
	return nil
}

func (w *x11Win) Snapshot() backend.State {
	b := w.b
	sc := w.scale
	st := backend.State{Title: w.title, X: w.x, Y: w.y, Width: int(float32(w.pw)/sc + 0.5), Height: int(float32(w.ph)/sc + 0.5),
		Scale: sc, DensityDPI: b.dpi, Focused: w.focused, Maximized: w.maximized, Minimized: w.minimized, Fullscreen: w.fullscreen,
		KeepAbove: w.keepAbove, CanKeepAbove: b.wmSupports("_NET_WM_STATE_ABOVE"), CanPlace: true, CanPresentPixels: true,
		ClickThrough: w.clickThrough, CursorHidden: w.cursorHidden, CursorLocked: w.cursorLocked, TextInputActive: w.textActive,
		Closed: w.closed, Hidden: w.hidden, Transparent: w.spec.Transparent, PosInParentX: w.posInParent[0], PosInParentY: w.posInParent[1]}
	switch {
	case w.decor == backend.DecorNone || w.spec.Role == backend.Popup:
		st.Decoration = backend.FrameNone
	case w.haveFrame && (w.frame[0]|w.frame[1]|w.frame[2]|w.frame[3]) != 0:
		st.Decoration = backend.FrameServer
	case w.decor == backend.DecorClient:
		st.Decoration = backend.FrameClient
	default:
		st.Decoration = backend.FrameNone
	}
	return st
}

func (w *x11Win) Native() backend.Handle {
	return backend.Handle{Kind: backend.X11, Display: uintptr(w.b.disp + 1), Window: uint64(w.xid)}
}

func (w *x11Win) SetTitle(t string) { w.setTitle(t); w.b.flush() }

func (w *x11Win) SetIcon(icons []backend.Icon, name string) bool {
	var data []uint32
	for _, ic := range icons {
		if ic.Width <= 0 || ic.Height <= 0 || ic.Width > 1024 || ic.Height > 1024 || len(ic.RGBA) < ic.Width*ic.Height*4 {
			continue
		}
		data = append(data, uint32(ic.Width), uint32(ic.Height))
		for i := 0; i < ic.Width*ic.Height; i++ {
			p := ic.RGBA[i*4:]
			data = append(data, uint32(p[3])<<24|uint32(p[0])<<16|uint32(p[1])<<8|uint32(p[2])) // ARGB
		}
	}
	if len(data) == 0 {
		return false
	}
	w.b.setCard32(w.xid, w.b.atom("_NET_WM_ICON"), x11.AtomCardinal, data...)
	return true
}

// flush round-trips so queued requests have reached the server.
func (b *x11Backend) flush() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = b.c.Sync(ctx)
}

func (w *x11Win) Resize(lw, lh int) {
	pw, ph := int(float32(lw)*w.scale+0.5), int(float32(lh)*w.scale+0.5)
	w.configure(x11.WindowConfig{Mask: x11.ConfigWidth | x11.ConfigHeight, Width: uint32(max(pw, 1)), Height: uint32(max(ph, 1))})
}

func (w *x11Win) configure(cfg x11.WindowConfig) {
	_ = w.b.c.ConfigureWindow(w.xid, cfg)
	w.b.flush()
}

func (w *x11Win) SetSizeLimits(minW, minH, maxW, maxH int) {
	w.limits = backend.Limits{MinW: minW, MinH: minH, MaxW: maxW, MaxH: maxH}
	w.setSizeHints(w.limits)
	w.b.flush()
}

func (w *x11Win) MoveTo(x, y int) error {
	// ConfigureWindow on a framed window names the frame's corner (default
	// north-west gravity), so the content lands at x plus the frame's left.
	w.configure(x11.WindowConfig{Mask: x11.ConfigX | x11.ConfigY, X: int32(x), Y: int32(y)})
	return nil
}

func (w *x11Win) wmState(action uint32, props ...string) {
	b := w.b
	var a1, a2 uint32
	if len(props) > 0 {
		a1 = uint32(b.atom(props[0]))
	}
	if len(props) > 1 {
		a2 = uint32(b.atom(props[1]))
	}
	_ = b.c.SendClientMessage(b.root, x11.MaskSubstructureRedirect|x11.MaskSubstructureNotify, w.xid, b.atom("_NET_WM_STATE"), action, a1, a2, 1, 0)
	b.flush()
}

const (
	stateRemove = 0
	stateAdd    = 1
)

func (w *x11Win) Maximize() {
	w.minimized = false
	w.wmState(stateAdd, "_NET_WM_STATE_MAXIMIZED_HORZ", "_NET_WM_STATE_MAXIMIZED_VERT")
}

func (w *x11Win) Minimize() {
	b := w.b
	_ = b.c.SendClientMessage(b.root, x11.MaskSubstructureRedirect|x11.MaskSubstructureNotify, w.xid, b.atom("WM_CHANGE_STATE"), 3)
	b.flush()
}

func (w *x11Win) Restore() {
	b := w.b
	if w.minimized {
		_ = b.c.SendClientMessage(b.root, x11.MaskSubstructureRedirect|x11.MaskSubstructureNotify, w.xid, b.atom("_NET_ACTIVE_WINDOW"), 1, 0, 0)
		_ = b.c.MapWindow(w.xid)
	}
	if w.fullscreen {
		w.wmState(stateRemove, "_NET_WM_STATE_FULLSCREEN")
	}
	if w.maximized {
		w.wmState(stateRemove, "_NET_WM_STATE_MAXIMIZED_HORZ", "_NET_WM_STATE_MAXIMIZED_VERT")
	}
	b.flush()
}

func (w *x11Win) SetFullscreen(on bool) {
	act := uint32(stateRemove)
	if on {
		act = stateAdd
	}
	w.wmState(act, "_NET_WM_STATE_FULLSCREEN")
}

func (w *x11Win) SetKeepAbove(on bool) error {
	b := w.b
	if !b.wmSupports("_NET_WM_STATE_ABOVE") {
		return &backend.KeepAboveUnavailableError{Message: "this X server has no window manager that supports _NET_WM_STATE_ABOVE",
			Requirement: "a window manager that supports _NET_WM_STATE_ABOVE (EWMH)"}
	}
	act := uint32(stateRemove)
	if on {
		act = stateAdd
	}
	w.wmState(act, "_NET_WM_STATE_ABOVE")
	return nil
}

func (w *x11Win) Activate(token string) error {
	b := w.b
	if !b.wmSupports("_NET_ACTIVE_WINDOW") {
		_ = b.c.SetInputFocus(w.xid, 1, x11.CurrentTime)
		b.flush()
		return nil
	}
	_ = b.c.SendClientMessage(b.root, x11.MaskSubstructureRedirect|x11.MaskSubstructureNotify, w.xid, b.atom("_NET_ACTIVE_WINDOW"), 2, uint32(b.lastKey), 0)
	b.flush()
	return nil
}

func (w *x11Win) ApplyPlacement(p placement.Window) {
	sc := float64(w.scale)
	cfg := x11.WindowConfig{Mask: x11.ConfigWidth | x11.ConfigHeight, Width: uint32(max(float64(p.Width)*sc, 1)), Height: uint32(max(float64(p.Height)*sc, 1))}
	if p.HasPosition {
		cfg.Mask |= x11.ConfigX | x11.ConfigY
		// Placement positions name the content, so the frame's extent is taken off.
		cfg.X, cfg.Y = int32(p.X-w.frame[0]), int32(p.Y-w.frame[2])
	}
	if p.Width > 0 && p.Height > 0 {
		w.configure(cfg)
	}
	switch p.State {
	case placement.Maximized:
		w.Maximize()
	case placement.Fullscreen:
		w.SetFullscreen(true)
	}
}

func (w *x11Win) StartMove() { w.beginDrag(8) } // _NET_WM_MOVERESIZE_MOVE

// StartResize begins an interactive resize; the direction numbers are
// _NET_WM_MOVERESIZE_SIZE_TOPLEFT (0) clockwise to _LEFT (7).
func (w *x11Win) StartResize(edge int) {
	const top, bottom, left, right = 1, 2, 4, 8
	dir := -1
	switch edge {
	case top | left:
		dir = 0
	case top:
		dir = 1
	case top | right:
		dir = 2
	case right:
		dir = 3
	case bottom | right:
		dir = 4
	case bottom:
		dir = 5
	case bottom | left:
		dir = 6
	case left:
		dir = 7
	}
	if dir >= 0 {
		w.beginDrag(uint32(dir))
	}
}

// beginDrag hands the pointer to the window manager: release our implicit
// grab and send _NET_WM_MOVERESIZE with the pointer's root position.
func (w *x11Win) beginDrag(dir uint32) {
	b := w.b
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ps, err := b.c.QueryPointer(ctx, b.root)
	if err != nil {
		return
	}
	btn := uint32(1)
	switch {
	case ps.Mask&(1<<8) != 0:
		btn = 1
	case ps.Mask&(1<<9) != 0:
		btn = 2
	case ps.Mask&(1<<10) != 0:
		btn = 3
	}
	_ = b.c.UngrabPointer(x11.CurrentTime)
	_ = b.c.SendClientMessage(b.root, x11.MaskSubstructureRedirect|x11.MaskSubstructureNotify, w.xid, b.atom("_NET_WM_MOVERESIZE"),
		uint32(int32(ps.RootX)), uint32(int32(ps.RootY)), dir, btn, 1)
	b.flush()
}

// WindowMenuSupported is true under a window manager that offers its menu to
// programs.
func (w *x11Win) WindowMenuSupported() bool {
	return !w.overrideRedirect && w.b.wmSupports("_GTK_SHOW_WINDOW_MENU")
}

func (w *x11Win) ShowWindowMenu(x, y int) {
	b := w.b
	_ = b.c.SendClientMessage(b.root, x11.MaskSubstructureRedirect|x11.MaskSubstructureNotify, w.xid, b.atom("_GTK_SHOW_WINDOW_MENU"),
		0, uint32(int32(float32(x)*w.scale))+uint32(w.x), uint32(int32(float32(y)*w.scale))+uint32(w.y))
	b.flush()
}
