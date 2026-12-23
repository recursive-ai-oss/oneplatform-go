//go:build darwin && !ios && (amd64 || arm64)

package darwin

import (
	"errors"
	"image"
	"math"
	"slices"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/placement"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
	"recursiveai.org/go/oneplatform/internal/macgesture"
)

// maxWindowDim bounds a requested window size in points.
const maxWindowDim = 16384

// AppKit constants (NSWindow.h, NSTrackingArea.h).
const (
	styleBorderless     = 0
	styleTitled         = 1 << 0
	styleClosable       = 1 << 1
	styleMiniaturizable = 1 << 2
	styleResizable      = 1 << 3
	styleFullScreen     = 1 << 14

	backingBuffered = 2
	windowAbove     = 1

	levelNormal   = 0
	levelFloating = 3
	levelStatus   = 25
	levelPopUp    = 101

	behaviorAllSpaces   = 1 << 0
	behaviorStationary  = 1 << 4
	behaviorFullPrimary = 1 << 7
	behaviorFullAux     = 1 << 8

	// fullscreenSettle is the pause, in seconds, before a fullscreen toggle
	// that follows another.
	fullscreenSettle = 0.1

	trackEnteredExited = 0x01
	trackMoved         = 0x02
	trackCursorUpdate  = 0x04
	trackActiveAlways  = 0x80
	trackInVisibleRect = 0x200
)

// win is one window. Main thread only.
type win struct {
	b     *be
	id    event.WindowID
	spec  backend.WindowSpec
	owner *win

	win, view, delegate, layer, tracking ns.ID
	pixels                               ns.ID // sublayer showing presented pixels
	pixelSize                            ns.Size

	title  string
	closed bool

	dragImage *image.RGBA // of the next drag
	dragHot   image.Point
	// The last state reported in events.
	w, h, x, y int
	scale      float64
	states     [3]bool
	focused    bool

	popup                     bool // never takes the keyboard
	grab, wasPressed          bool
	posInParent               [2]int
	keepAbove, clickThrough   bool
	fsBusy, fsWant            bool // a fullscreen animation and the state wanted after it
	fsShown                   bool // the state the last animation ended in
	cursor                    backend.Cursor
	cursorHidden, cursorOff   bool
	hidden                    bool
	pinch                     macgesture.Pinch
	locked, lockedNow, inside bool
	lastX, lastY              float32
	haveLast                  bool
	textActive                bool
	textArea                  placement.Rect
	marked                    string
	imeEvents                 []event.Event // collected while the input method handles a key
	collecting                bool
	lastDown                  ns.ID // the NSEvent of the held left press
	resizeEdge                int
	resizeMouse               ns.Point
	resizeFrame               ns.Rect
	limits                    backend.Limits
	a11y                      *a11yBridge
}

func (w *win) target() event.Target { return event.Target{Window: w.id} }

func round(v float64) int { return int(math.Round(v)) }

// NewWindow creates and shows a window.
func (b *be) NewWindow(s backend.WindowSpec) (backend.Window, error) {
	if b.closed.Load() || !ns.IsMainThread() {
		return nil, backend.ErrClosed
	}
	var w *win
	var err error
	ns.Pool(func() { w, err = b.create(s) })
	if err != nil {
		return nil, err
	}
	return w, nil
}

func (b *be) create(s backend.WindowSpec) (*win, error) {
	w := &win{b: b, id: s.ID, spec: s, title: s.Title, popup: s.Role == backend.Popup, limits: s.Limits()}
	if p, ok := s.Parent.(*win); ok && p != nil && !p.closed {
		w.owner = p
	}
	screen := ns.Send(ns.Class("NSScreen"), "mainScreen")
	if w.owner != nil {
		if sc := ns.Send(w.owner.win, "screen"); sc != 0 {
			screen = sc
		}
	}
	scale := ns.Float(screen, "backingScaleFactor")
	if scale <= 0 {
		scale = 1
	}
	width, height := float64(s.Width), float64(s.Height)
	if s.Pixels {
		width, height = width/scale, height/scale
	}
	if s.Placement != nil && s.Placement.Width > 0 && s.Placement.Height > 0 {
		width, height = float64(s.Placement.Width), float64(s.Placement.Height)
	}
	width, height = min(max(width, 1), maxWindowDim), min(max(height, 1), maxWindowDim)

	style := uintptr(styleBorderless)
	if s.Role == backend.Toplevel || s.Role == backend.Dialog {
		if s.Decorations != backend.DecorNone {
			style = styleTitled | styleClosable | styleMiniaturizable
		} else {
			style = styleMiniaturizable
		}
		if s.Resizable {
			style |= styleResizable
		}
	}
	content := ns.Rect{W: width, H: height}
	switch s.Role {
	case backend.Overlay:
		content = overlayRect(s.Overlay, ns.GetRect(screen, "frame"), content)
	case backend.Popup:
		content = w.popupRect(screen, content)
	}

	w.win = ns.SendRect(ns.Send(ns.Class("OnePlatformWindow"), "alloc"), "initWithContentRect:styleMask:backing:defer:",
		content, style, backingBuffered, 0)
	if w.win == 0 {
		return nil, backend.ErrNoDisplay
	}
	owners[w.win] = w
	ns.Send(w.win, "setReleasedWhenClosed:", 0)
	ns.Send(w.win, "setRestorable:", 0)
	ns.Send(w.win, "setTabbingMode:", 2) // NSWindowTabbingModeDisallowed
	ns.Send(w.win, "setTitle:", ns.String(s.Title))

	bounds := ns.Rect{W: content.W, H: content.H}
	w.view = ns.SendRect(ns.Send(ns.Class("OnePlatformView"), "alloc"), "initWithFrame:", bounds)
	owners[w.view] = w
	// A layer-hosting view: the layer is set before the view wants one. It is
	// a CAMetalLayer so that a graphics library can render into the window.
	w.layer = ns.New("CAMetalLayer")
	// What is rendered into the layer is sRGB, as pictures given to Present are.
	space := ns.Func("CGColorSpaceCreateWithName", []uintptr{ns.Constant("kCGColorSpaceSRGB")})
	ns.Send(w.layer, "setColorspace:", space)
	ns.Func("CGColorSpaceRelease", []uintptr{space})
	ns.Send(w.view, "setLayer:", w.layer)
	if s.Transparent {
		// What is drawn, premultiplied, blends with what is behind the window.
		ns.Send(w.layer, "setOpaque:", 0)
		ns.Send(w.win, "setOpaque:", 0)
		ns.Send(w.win, "setBackgroundColor:", ns.Send(ns.Class("NSColor"), "clearColor"))
	}
	ns.Send(w.view, "setWantsLayer:", 1)
	ns.Send(w.win, "setContentView:", w.view)
	ns.Send(w.win, "makeFirstResponder:", w.view)
	ns.Send(w.win, "setAcceptsMouseMovedEvents:", 1)
	w.tracking = ns.SendRect(ns.Send(ns.Class("NSTrackingArea"), "alloc"), "initWithRect:options:owner:userInfo:",
		ns.Rect{}, trackEnteredExited|trackMoved|trackCursorUpdate|trackActiveAlways|trackInVisibleRect, w.view, 0)
	ns.Send(w.view, "addTrackingArea:", w.tracking)
	w.delegate = ns.New("OnePlatformWindowDelegate")
	owners[w.delegate] = w
	ns.Send(w.win, "setDelegate:", w.delegate)
	b.wins = append(b.wins, w)

	w.scale = ns.Float(w.win, "backingScaleFactor")
	w.applyLimits()
	w.sizeLayer()
	w.show()
	g := w.geometry()
	w.w, w.h, w.x, w.y = g.Width, g.Height, g.X, g.Y
	if s.Role == backend.Toplevel && (s.Fullscreen || s.Placement != nil && s.Placement.State == placement.Fullscreen) {
		w.setFullscreen(true)
	}
	return w, nil
}

// show places the window and orders it on screen.
func (w *win) show() {
	s := w.spec
	switch s.Role {
	case backend.Overlay:
		ns.Send(w.win, "setMovable:", 0)
		ns.Send(w.win, "setCollectionBehavior:", behaviorAllSpaces|behaviorStationary|behaviorFullAux)
		level := uintptr(levelFloating)
		if o := s.Overlay; o != nil && o.Layer == 1 {
			level = levelStatus
		}
		ns.Send(w.win, "setLevel:", level)
		w.keepAbove = true
		if s.Overlay != nil && s.Overlay.ClickThrough {
			w.setClickThrough(true)
		}
		if s.Overlay != nil && s.Overlay.Keyboard != 0 {
			w.activate()
		} else {
			ns.Send(w.win, "orderFrontRegardless")
		}
	case backend.Popup:
		ns.Send(w.win, "setLevel:", levelPopUp)
		ns.Send(w.win, "setHasShadow:", 1)
		if w.owner != nil {
			ns.Send(w.owner.win, "addChildWindow:ordered:", w.win, windowAbove)
			ns.Send(w.win, "setLevel:", levelPopUp) // a child window takes its parent's level
		}
		ns.Send(w.win, "orderFront:", 0)
		if s.Popup != nil && s.Popup.Grab {
			w.grab = true
			w.wasPressed = ns.Send(ns.Class("NSEvent"), "pressedMouseButtons") != 0
		}
	default:
		if s.Resizable {
			ns.Send(w.win, "setCollectionBehavior:", behaviorFullPrimary)
		}
		p := s.Placement
		switch {
		case p != nil && p.HasPosition:
			w.moveTo(p.X, p.Y)
		case w.owner != nil:
			par, r := ns.GetRect(w.owner.win, "frame"), ns.GetRect(w.win, "frame")
			ns.SendF(w.win, "setFrameOrigin:", nil, math.Round(par.X+(par.W-r.W)/2), math.Round(par.Y+(par.H-r.H)/2))
		default:
			ns.Send(w.win, "center")
		}
		w.activate()
		if w.owner != nil {
			ns.Send(w.owner.win, "addChildWindow:ordered:", w.win, windowAbove)
		}
		if p != nil && p.State == placement.Maximized {
			ns.Send(w.win, "zoom:", 0)
		}
	}
}

// SetVisible orders the window off the screen, or back onto it.
func (w *win) SetVisible(on bool) error {
	if !ns.IsMainThread() {
		return errors.New("darwin: windows are shown and hidden on the main thread")
	}
	w.do(func() {
		if w.hidden == !on {
			return
		}
		w.hidden = !on
		switch {
		case !on:
			ns.Send(w.win, "orderOut:", 0)
			return
		case w.spec.Role == backend.Overlay && (w.spec.Overlay == nil || w.spec.Overlay.Keyboard == 0):
			ns.Send(w.win, "orderFrontRegardless")
		default:
			w.activate()
		}
		// Ordering a child window out takes it from its parent.
		if w.owner != nil && !w.owner.closed {
			ns.Send(w.owner.win, "addChildWindow:ordered:", w.win, windowAbove)
		}
	})
	return nil
}

// activate brings the program and the window to the front.
func (w *win) activate() {
	ns.Send(w.b.app, "activateIgnoringOtherApps:", 1)
	ns.Send(w.win, "makeKeyAndOrderFront:", 0)
}

// overlayRect places an overlay from its anchors and margins on a screen
// frame, in AppKit coordinates.
func overlayRect(o *backend.OverlaySpec, scr, c ns.Rect) ns.Rect {
	r := ns.Rect{X: scr.X + (scr.W-c.W)/2, Y: scr.Y + (scr.H-c.H)/2, W: c.W, H: c.H}
	if o == nil {
		return r
	}
	const top, bottom, left, right = 1, 2, 4, 8
	if o.Anchors&left != 0 && o.Anchors&right != 0 {
		r.W = max(scr.W-float64(o.MarginLeft+o.MarginRight), 1)
	}
	if o.Anchors&top != 0 && o.Anchors&bottom != 0 {
		r.H = max(scr.H-float64(o.MarginTop+o.MarginBottom), 1)
	}
	switch {
	case o.Anchors&left != 0:
		r.X = scr.X + float64(o.MarginLeft)
	case o.Anchors&right != 0:
		r.X = scr.X + scr.W - r.W - float64(o.MarginRight)
	default:
		r.X = scr.X + (scr.W-r.W)/2
	}
	switch {
	case o.Anchors&top != 0:
		r.Y = scr.Y + scr.H - r.H - float64(o.MarginTop)
	case o.Anchors&bottom != 0:
		r.Y = scr.Y + float64(o.MarginBottom)
	default:
		r.Y = scr.Y + (scr.H-r.H)/2
	}
	return r
}

// popupRect solves the popup's placement against its parent, constrained to
// the visible frame of the parent's screen, and returns AppKit coordinates.
func (w *win) popupRect(screen ns.ID, c ns.Rect) ns.Rect {
	ps, par := w.spec.Popup, w.owner
	if ps == nil || par == nil {
		return c
	}
	_, ph := screens()
	pc := toDesktop(par.contentRect(), ph)
	work := toDesktop(ns.GetRect(screen, "visibleFrame"), ph)
	con := placement.Rect{X: work.X - pc.X, Y: work.Y - pc.Y, Width: work.Width, Height: work.Height}
	p := placement.Popup{AnchorRect: ps.Anchor, Size: placement.Size{Width: round(c.W), Height: round(c.H)},
		Anchor: ps.AnchorEdge, Gravity: ps.Gravity, Offset: ps.Offset, Adjust: ps.Adjust, Constraint: &con}
	r := p.Solve()
	w.posInParent = [2]int{r.X, r.Y}
	return ns.Rect{X: float64(pc.X + r.X), Y: ph - float64(pc.Y+r.Y+r.Height), W: float64(max(r.Width, 1)), H: float64(max(r.Height, 1))}
}

// contentRect is the content area in AppKit screen coordinates.
func (w *win) contentRect() ns.Rect {
	return ns.RectRect(w.win, "contentRectForFrameRect:", ns.GetRect(w.win, "frame"))
}

// geometry is the frame's top left in desktop points with the content size.
func (w *win) geometry() placement.Rect {
	_, ph := screens()
	f := toDesktop(ns.GetRect(w.win, "frame"), ph)
	c := ns.GetRect(w.view, "bounds")
	return placement.Rect{X: f.X, Y: f.Y, Width: round(c.W), Height: round(c.H)}
}

func (w *win) fullscreen() bool {
	return !w.closed && ns.Send(w.win, "styleMask")&styleFullScreen != 0
}

func (w *win) maximized() bool {
	if w.closed || w.fullscreen() || w.spec.Role != backend.Toplevel && w.spec.Role != backend.Dialog {
		return false
	}
	return ns.Send(w.win, "styleMask")&styleResizable != 0 && ns.Bool(w.win, "isZoomed")
}

func (w *win) minimized() bool { return !w.closed && ns.Bool(w.win, "isMiniaturized") }

// sizeLayer matches the layers to the view's size and the window's scale.
func (w *win) sizeLayer() {
	c := ns.GetRect(w.view, "bounds")
	ns.SendF(w.layer, "setContentsScale:", nil, w.scale)
	ns.SendF(w.layer, "setDrawableSize:", nil, math.Max(math.Round(c.W*w.scale), 1), math.Max(math.Round(c.H*w.scale), 1))
	w.placePixels(c)
}

// sync reports changes of geometry and state since the last call. AppKit
// changes them from notifications and from its own tracking loops.
func (w *win) sync() {
	if w.closed || w.win == 0 {
		return
	}
	scale := ns.Float(w.win, "backingScaleFactor")
	g := w.geometry()
	resized := g.Width != w.w || g.Height != w.h
	if scale != w.scale && scale > 0 {
		w.scale = scale
		w.sizeLayer()
		w.b.emit(event.ScaleChanged{Target: w.target(), Scale: float32(scale)})
	}
	if resized {
		w.w, w.h = g.Width, g.Height
		w.sizeLayer()
		w.b.emit(event.Resize{Target: w.target(), Width: g.Width, Height: g.Height})
	}
	if g.X != w.x || g.Y != w.y {
		w.x, w.y = g.X, g.Y
		w.b.emit(event.Move{Target: w.target(), X: g.X, Y: g.Y})
	}
	st := [3]bool{w.maximized(), w.minimized(), w.shownFullscreen()}
	if st != w.states {
		w.states = st
		w.b.emit(event.StateChanged{Target: w.target(), Maximized: st[0], Minimized: st[1], Fullscreen: st[2]})
	}
}

// resized reports a new size. While the user drags an edge, AppKit runs its
// own event loop inside sendEvent: and Pump does not come back, so the events
// are delivered from here for the program to draw at the new size.
func (w *win) resized() {
	// A window being built reports nothing until its creation is done.
	if w.scale == 0 || w.w == 0 {
		return
	}
	w.sync()
	if w.b.delivering || !ns.Bool(w.view, "inLiveResize") {
		return
	}
	// The program may close the window while AppKit is still using it.
	ns.Send(ns.Retain(w.win), "autorelease")
	w.b.delivering = true
	defer func() { w.b.delivering = false }()
	w.b.drain()
}

// do runs fn in an autorelease pool if the window is open and the caller is on
// the main thread, then reports the changes it made.
func (w *win) do(fn func()) {
	if w.closed || !ns.IsMainThread() {
		return
	}
	ns.Pool(func() {
		fn()
		w.sync()
	})
}

// Snapshot returns the window's current properties.
func (w *win) Snapshot() backend.State {
	st := backend.State{Title: w.title, Scale: float32(w.scale), DensityDPI: float32(96 * w.scale), Closed: w.closed,
		CanKeepAbove: true, CanPlace: true, CanPresentPixels: true, Hidden: w.hidden, Transparent: w.spec.Transparent, KeepAbove: w.keepAbove, ClickThrough: w.clickThrough,
		CursorHidden: w.cursorHidden || w.locked, CursorLocked: w.locked, TextInputActive: w.textActive,
		PosInParentX: w.posInParent[0], PosInParentY: w.posInParent[1]}
	if w.closed || !ns.IsMainThread() {
		return st
	}
	ns.Pool(func() {
		g := w.geometry()
		st.X, st.Y, st.Width, st.Height = g.X, g.Y, g.Width, g.Height
		st.Focused = ns.Bool(w.win, "isKeyWindow")
		st.Maximized, st.Minimized, st.Fullscreen = w.maximized(), w.minimized(), w.shownFullscreen()
		if ns.Send(w.win, "styleMask")&(styleTitled|styleFullScreen) == styleTitled {
			st.Decoration = backend.FrameServer
		}
	})
	return st
}

// Native returns the CAMetalLayer of the window's view.
func (w *win) Native() backend.Handle {
	return backend.Handle{Kind: backend.Cocoa, Window: uint64(w.layer)}
}

func (w *win) Close() error {
	if !w.closed && ns.IsMainThread() {
		ns.Pool(w.destroy)
	}
	return nil
}

func (w *win) destroy() {
	if w.closed {
		return
	}
	// Owned popups and dialogs go with their owner.
	for i := len(w.b.wins) - 1; i >= 0; i-- {
		if i < len(w.b.wins) && w.b.wins[i].owner == w {
			w.b.wins[i].destroy()
		}
	}
	if w.a11y != nil {
		w.a11y.Close()
	}
	w.unlock()
	w.showCursor()
	if w.focused {
		// No window will report the release of keys held now.
		for k := range keys.All() {
			if w.b.keyst.Down(k) {
				w.b.keyst.Key(k, false)
			}
		}
	}
	w.closed, w.grab = true, false
	w.dropMenus()
	w.b.wins = slices.DeleteFunc(w.b.wins, func(o *win) bool { return o == w })
	ns.Send(w.win, "setDelegate:", 0)
	if w.owner != nil && !w.owner.closed {
		ns.Send(w.owner.win, "removeChildWindow:", w.win)
	}
	ns.Send(w.view, "removeTrackingArea:", w.tracking)
	delete(owners, w.win)
	delete(owners, w.view)
	delete(owners, w.delegate)
	ns.Send(w.win, "orderOut:", 0)
	ns.Send(w.win, "close")
	for _, o := range []ns.ID{w.tracking, w.pixels, w.lastDown, w.view, w.layer, w.delegate, w.win} {
		ns.Release(o)
	}
}

func (w *win) SetTitle(t string) {
	w.do(func() {
		w.title = t
		ns.Send(w.win, "setTitle:", ns.String(t))
	})
}

// SetIcon reports false: a macOS window has no icon of its own.
func (w *win) SetIcon([]backend.Icon, string) bool { return false }

func (w *win) setContentSize(width, height float64) {
	f := ns.GetRect(w.win, "frame")
	n := ns.RectRect(w.win, "frameRectForContentRect:", ns.Rect{W: width, H: height})
	// Keep the top left corner where it is.
	ns.SendRect(w.win, "setFrame:display:", ns.Rect{X: f.X, Y: f.Y + f.H - n.H, W: n.W, H: n.H}, 1)
}

func (w *win) clamp(width, height int) (int, int) {
	l := w.limits // AppKit counts in points, the logical unit
	width, height = max(width, l.MinW, 1), max(height, l.MinH, 1)
	if l.MaxW > 0 {
		width = min(width, l.MaxW)
	}
	if l.MaxH > 0 {
		height = min(height, l.MaxH)
	}
	return min(width, maxWindowDim), min(height, maxWindowDim)
}

func (w *win) Resize(width, height int) {
	w.do(func() {
		if w.fullscreen() {
			return
		}
		cw, ch := w.clamp(width, height)
		w.setContentSize(float64(cw), float64(ch))
	})
}

func (w *win) applyLimits() {
	const none = math.MaxFloat32
	l := w.limits // AppKit counts in points, the logical unit
	maxW, maxH := float64(none), float64(none)
	if l.MaxW > 0 {
		maxW = float64(l.MaxW)
	}
	if l.MaxH > 0 {
		maxH = float64(l.MaxH)
	}
	ns.SendF(w.win, "setContentMinSize:", nil, float64(max(l.MinW, 0)), float64(max(l.MinH, 0)))
	ns.SendF(w.win, "setContentMaxSize:", nil, maxW, maxH)
}

func (w *win) SetSizeLimits(minW, minH, maxW, maxH int) {
	w.do(func() {
		w.limits = backend.Limits{MinW: minW, MinH: minH, MaxW: maxW, MaxH: maxH}
		w.applyLimits()
		if w.fullscreen() || w.minimized() {
			return
		}
		c := ns.GetRect(w.view, "bounds")
		if cw, ch := w.clamp(round(c.W), round(c.H)); cw != round(c.W) || ch != round(c.H) {
			w.setContentSize(float64(cw), float64(ch))
		}
	})
}

func (w *win) moveTo(x, y int) {
	_, ph := screens()
	ns.SendF(w.win, "setFrameTopLeftPoint:", nil, float64(x), ph-float64(y))
}

// MoveTo puts the frame's top left corner at x, y in desktop points.
func (w *win) MoveTo(x, y int) error {
	w.do(func() {
		if !w.fullscreen() {
			w.moveTo(x, y)
		}
	})
	return nil
}

func (w *win) Maximize() {
	w.do(func() {
		if w.fullscreen() {
			w.setFullscreen(false)
			return
		}
		if !ns.Bool(w.win, "isZoomed") {
			ns.Send(w.win, "zoom:", 0)
		}
	})
}

func (w *win) Minimize() {
	w.do(func() { ns.Send(w.win, "miniaturize:", 0) })
}

func (w *win) Restore() {
	w.do(func() {
		switch {
		case w.minimized():
			ns.Send(w.win, "deminiaturize:", 0)
		case w.fullscreen() || w.fsBusy:
			w.setFullscreen(false)
		case w.maximized():
			ns.Send(w.win, "zoom:", 0)
		}
	})
}

func (w *win) SetFullscreen(on bool) {
	w.do(func() { w.setFullscreen(on) })
}

// shownFullscreen is the fullscreen state the window reports: while the system
// animates a change it is still the one before, since the window takes no keys
// until the animation ends.
func (w *win) shownFullscreen() bool {
	if w.fsBusy {
		return w.fsShown
	}
	return w.fullscreen()
}

// setFullscreen starts the system's animated transition. A request made while
// one runs is applied when it ends, because AppKit ignores it until then.
func (w *win) setFullscreen(on bool) {
	if w.spec.Role != backend.Toplevel && w.spec.Role != backend.Dialog {
		return
	}
	w.fsWant = on
	if w.fsBusy || on == w.fullscreen() {
		return
	}
	w.fsBusy = true
	ns.Send(w.win, "setCollectionBehavior:", behaviorFullPrimary)
	ns.Send(w.win, "toggleFullScreen:", 0)
}

// fullscreenDone ends a transition.
func (w *win) fullscreenDone(failed bool) {
	w.fsBusy, w.fsShown = false, w.fullscreen()
	if failed {
		w.fsWant = w.fullscreen()
		return
	}
	if w.fsWant != w.fullscreen() {
		// AppKit ignores a toggle asked for from inside the notification that
		// ends the last one, so ask on the next turn of the run loop.
		w.fsBusy = true
		ns.SendF(w.win, "performSelector:withObject:afterDelay:", []uintptr{ns.Sel("toggleFullScreen:"), 0}, fullscreenSettle)
	}
}

func (w *win) SetKeepAbove(on bool) error {
	w.do(func() {
		if w.spec.Role != backend.Toplevel && w.spec.Role != backend.Dialog {
			return
		}
		level := uintptr(levelNormal)
		if on {
			level = levelFloating
		}
		ns.Send(w.win, "setLevel:", level)
		w.keepAbove = on
	})
	return nil
}

func (w *win) Activate(string) error {
	if w.popup {
		return &backend.ActivationUnavailableError{Message: "a popup never takes the keyboard on macOS", Requirement: "a window that is not a popup"}
	}
	w.do(func() {
		if w.minimized() {
			ns.Send(w.win, "deminiaturize:", 0)
		}
		if w.hidden {
			_ = w.SetVisible(true)
		}
		w.activate()
	})
	return nil
}

func (w *win) setClickThrough(on bool) {
	v := uintptr(0)
	if on {
		v = 1
	}
	ns.Send(w.win, "setIgnoresMouseEvents:", v)
	w.clickThrough = on
}

func (w *win) SetClickThrough(on bool) error {
	w.do(func() { w.setClickThrough(on) })
	return nil
}

func (w *win) ApplyPlacement(p placement.Window) {
	w.do(func() {
		if w.fullscreen() {
			w.setFullscreen(false)
		}
		if w.minimized() {
			ns.Send(w.win, "deminiaturize:", 0)
		}
		if w.maximized() {
			ns.Send(w.win, "zoom:", 0)
		}
		if p.Width > 0 && p.Height > 0 {
			cw, ch := w.clamp(p.Width, p.Height)
			w.setContentSize(float64(cw), float64(ch))
		}
		if p.HasPosition {
			w.moveTo(p.X, p.Y)
		}
		switch p.State {
		case placement.Maximized:
			ns.Send(w.win, "zoom:", 0)
		case placement.Fullscreen:
			w.setFullscreen(true)
		}
	})
}

// StartMove drags the window with the left press being held.
func (w *win) StartMove() {
	w.do(func() {
		if w.lastDown != 0 && ns.Send(ns.Class("NSEvent"), "pressedMouseButtons")&1 != 0 {
			ns.Send(w.win, "performWindowDragWithEvent:", w.lastDown)
		}
	})
}

// StartResize follows the pointer from the held press. AppKit has no call that
// starts a resize; a titled window has the system's own handles.
func (w *win) StartResize(edge int) {
	w.do(func() {
		if w.lastDown == 0 || ns.Send(w.win, "styleMask")&styleTitled != 0 ||
			ns.Send(ns.Class("NSEvent"), "pressedMouseButtons")&1 == 0 {
			return
		}
		w.resizeEdge = edge
		w.resizeMouse = ns.GetPoint(ns.Class("NSEvent"), "mouseLocation")
		w.resizeFrame = ns.GetRect(w.win, "frame")
	})
}

// dragResize applies the pointer's movement since StartResize.
func (w *win) dragResize() {
	p := ns.GetPoint(ns.Class("NSEvent"), "mouseLocation")
	dx, dy := p.X-w.resizeMouse.X, p.Y-w.resizeMouse.Y
	f := w.resizeFrame
	width, height := f.W, f.H
	if w.resizeEdge&4 != 0 {
		width -= dx
	} else if w.resizeEdge&8 != 0 {
		width += dx
	}
	if w.resizeEdge&1 != 0 {
		height += dy
	} else if w.resizeEdge&2 != 0 {
		height -= dy
	}
	cw, ch := w.clamp(round(width), round(height))
	x, y := f.X, f.Y
	if w.resizeEdge&4 != 0 {
		x = f.X + f.W - float64(cw)
	}
	if w.resizeEdge&1 == 0 {
		y = f.Y + f.H - float64(ch)
	}
	ns.SendRect(w.win, "setFrame:display:", ns.Rect{X: x, Y: y, W: float64(cw), H: float64(ch)}, 1)
}

// ShowWindowMenu does nothing: macOS has no window menu.
func (w *win) ShowWindowMenu(int, int) {}

// PresentWouldBlock is false: the layer takes a picture at any time.
func (w *win) PresentWouldBlock(bool) bool { return false }
