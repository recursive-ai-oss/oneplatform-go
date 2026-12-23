//go:build linux

package wl

import (
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"sync/atomic"

	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/wayland"
	"recursiveai.org/go/oneplatform/placement"
)

// ErrNotConfigured is returned when a window is used for drawing before the
// compositor sent its first configure (xdg-shell: no buffer may be attached
// before the first xdg_surface.configure has been acknowledged).
var ErrNotConfigured = errors.New("wl: window has not been configured yet")

// ErrClosed is returned by methods of a window that was closed.
var ErrClosed = errors.New("wl: window is closed")

// Kind is a window's role.
type Kind uint8

// The roles a Window can have.
const (
	// KindToplevel is a normal application window.
	KindToplevel Kind = iota + 1
	// KindPopup is a menu or tooltip positioned relative to a parent.
	KindPopup
	// KindLayer is a wlr-layer-shell surface (overlays, panels).
	KindLayer
)

// Image is a frame of pixels: premultiplied alpha, bytes in the order B, G,
// R, A (ARGB8888 on a little-endian machine, the format every compositor
// must accept). Stride is bytes per row, at least 4*Width.
type Image struct {
	Pix           []byte
	Width, Height int
	Stride        int
}

// Config describes a toplevel window.
type Config struct {
	// Title is the window title; AppID the application identifier the
	// compositor groups windows by (the desktop entry name).
	Title, AppID string
	// Width and Height are the initial content size in logical pixels
	// (default 640 x 480).
	Width, Height int
	// MinWidth, MinHeight, MaxWidth and MaxHeight limit interactive
	// resizing; zero means no limit. They are logical pixels like Width and
	// Height.
	MinWidth, MinHeight, MaxWidth, MaxHeight int
	// PixelWidth and PixelHeight, when set, are the initial content size in
	// physical pixels. Width and Height are then only the first guess: the
	// logical size follows from the scale the compositor announces.
	PixelWidth, PixelHeight int
	// NoResize fixes the size at Width x Height.
	NoResize bool
	// Borderless asks for no frame at all: no server decorations are
	// requested and no client-side frame is drawn.
	Borderless bool
	// ClientFrame draws the window's own title bar and border even where the
	// compositor would draw one (xdg-decoration mode client_side is requested).
	ClientFrame bool
	// Parent makes the window a transient child (a dialog) of another.
	Parent *Window
	// Maximized and Fullscreen request the state before the first frame.
	Maximized, Fullscreen bool
}

// Window is one Wayland surface with a role. Its methods belong to the loop
// goroutine of its Display.
type Window struct {
	acceptDrops        bool
	icon               *toplevelIcon
	exportedV1         *wayland.ZxdgExportedV1
	appmenu            *wayland.OrgKdeKwinAppmenu
	noMinimize, hidden bool
	dmaFB              *wayland.ZwpLinuxDmabufFeedbackV1
	dmaState           *surfaceFeedback

	exported *wayland.ZxdgExportedV2
	handle   atomic.Value // the exported handle, a string

	d    *Display
	kind Kind
	cfg  Config

	surf  *wayland.Surface
	xs    *wayland.XdgSurface
	top   *wayland.XdgToplevel
	popup *wayland.XdgPopup
	layer *wayland.ZwlrLayerSurfaceV1
	deco  *wayland.ZxdgToplevelDecorationV1
	fs    *wayland.WpFractionalScaleV1
	vp    *wayland.WpViewport

	parent  *Window
	handler func(Event)
	closed  bool

	configured bool
	pend       struct {
		w, h   int32
		states []byte
	}
	cw, ch     int // content size, logical pixels
	normW      int // size outside maximized, fullscreen and tiled states, restored when
	normH      int // the compositor leaves the size to the client (0 x 0)
	state      StateEvent
	csd        bool // a client-side frame is drawn
	decoClient bool // the compositor leaves the frame to the client
	hoverClose bool

	scale     float64
	fracScale bool // preferred_scale arrived
	prefInt   int  // wl_surface.preferred_buffer_scale, 0 unknown
	entered   []*wayland.Output
	bufScale  int32

	ring    ring
	frameCB *wayland.Callback
	// framePending is set while a frame callback is outstanding.
	framePending bool

	popupX, popupY int
	popupOX        int
	popupOY        int

	// pxW and pxH are the size asked for in physical pixels, until applied.
	pxW, pxH       int
	presented      bool // a buffer has been attached
	layerW, layerH int  // the size asked of a layer surface

	title string

	dragImage *image.RGBA
	dragHot   image.Point
}

// SetHandler sets the function that receives the window's events. It runs on
// the loop goroutine.
func (w *Window) SetHandler(h func(Event)) { w.handler = h }

func (w *Window) emit(e Event) {
	if w.handler != nil && !w.closed {
		w.handler(e)
	}
}

// Kind returns the window's role.
func (w *Window) Kind() Kind { return w.kind }

// Surface returns the wl_surface, for platform seams that need the raw
// object (GPU presentation attaches its own buffers to it).
func (w *Window) Surface() *wayland.Surface { return w.surf }

// Size returns the content size in logical pixels: the area the application
// draws, excluding any client-side frame. Zero before the first configure.
func (w *Window) Size() (width, height int) { return w.cw, w.ch }

// Scale returns the window's scale factor (1 = no scaling).
func (w *Window) Scale() float64 { return w.scale }

// PixelSize returns the pixel size the content image should have: the
// logical size times the scale, rounded.
func (w *Window) PixelSize() (int, int) {
	return int(math.Round(float64(w.cw) * w.scale)), int(math.Round(float64(w.ch) * w.scale))
}

// State returns the compositor-controlled state last reported.
func (w *Window) State() StateEvent { return w.state }

// ClientSideFrame reports whether the window draws its own title bar.
func (w *Window) ClientSideFrame() bool { return w.csd }

// Configured reports whether the first configure was acknowledged.
func (w *Window) Configured() bool { return w.configured }

// Frame returns the client-side frame's insets in logical pixels (left, top,
// right, bottom); all zero when the compositor draws the frame.
func (w *Window) Frame() (l, t, r, b int) {
	if w.csd && !w.state.Fullscreen {
		return csdBorder, csdTitle, csdBorder, csdBorder
	}
	return
}

func (d *Display) newSurface(w *Window) {
	w.d = d
	w.scale, w.bufScale = 1, 1
	w.ring.shm = d.shm
	w.surf = d.comp.CreateSurface()
	d.windows[w.surf] = w
	w.initDmabufFeedback()
	w.surf.OnEnter(func(o *wayland.Output) { w.entered = append(w.entered, o); w.updateScale() })
	w.surf.OnLeave(func(o *wayland.Output) {
		for i, e := range w.entered {
			if e == o {
				w.entered = append(w.entered[:i], w.entered[i+1:]...)
				break
			}
		}
		w.updateScale()
	})
	if w.surf.Version() >= 6 {
		w.surf.OnPreferredBufferScale(func(f int32) {
			if f > 0 && f <= 16 {
				w.prefInt = int(f)
				w.updateScale()
			}
		})
	}
	if d.fscale != nil && d.viewport != nil {
		w.fs = d.fscale.GetFractionalScale(w.surf)
		w.fs.OnPreferredScale(func(s uint32) {
			// wp-fractional-scale: the scale is a numerator over 120.
			if s > 0 && s <= 120*16 {
				w.fracScale = true
				w.setScale(float64(s) / 120)
				// Also when the number did not change: it is now known.
				w.fitPixelSize()
			}
		})
	}
	if d.viewport != nil {
		w.vp = d.viewport.GetViewport(w.surf)
	}
}

func (w *Window) outputsChanged() { w.updateScale() }

func (w *Window) updateScale() {
	if w.fracScale {
		return
	}
	s := 1
	if w.prefInt > 0 {
		s = w.prefInt
	} else {
		for _, p := range w.entered {
			for _, o := range w.d.outputs {
				if o.proxy == p && o.Scale > s {
					s = o.Scale
				}
			}
		}
	}
	w.setScale(float64(s))
	w.fitPixelSize()
}

func (w *Window) setScale(s float64) {
	if s == w.scale {
		return
	}
	w.scale = s
	w.emit(ScaleEvent{Scale: s})
}

// NewToplevel creates a toplevel window and asks the compositor to
// configure it. The first ResizeEvent says the window can be drawn.
func (d *Display) NewToplevel(cfg Config) (*Window, error) {
	if cfg.Width <= 0 {
		cfg.Width = 640
	}
	if cfg.Height <= 0 {
		cfg.Height = 480
	}
	w := &Window{kind: KindToplevel, cfg: cfg, title: cfg.Title, pxW: cfg.PixelWidth, pxH: cfg.PixelHeight}
	d.newSurface(w)
	w.xs = d.wm.GetXdgSurface(w.surf)
	w.top = w.xs.GetToplevel()
	// Exported so a dialog another process shows (a portal's) can be made
	// transient for this window (xdg-foreign).
	w.export()
	w.parent = cfg.Parent
	if cfg.Parent != nil && cfg.Parent.top != nil {
		w.top.SetParent(cfg.Parent.top)
	}
	w.top.SetTitle(clipTitle(cfg.Title))
	w.top.SetAppID(clip(cfg.AppID))
	w.top.OnWmCapabilities(func(caps []byte) {
		// xdg_toplevel.wm_capabilities: an array of 32-bit values; 4 is minimize.
		w.noMinimize = !slices.Contains(statesOf(caps), 4)
	})

	w.decoClient = true
	if d.deco != nil {
		w.deco = d.deco.GetToplevelDecoration(w.top)
		w.deco.OnConfigure(func(m wayland.ZxdgToplevelDecorationV1Mode) {
			w.decoClient = m == wayland.ZxdgToplevelDecorationV1ModeClientSide || cfg.ClientFrame
		})
		if cfg.Borderless || cfg.ClientFrame {
			w.deco.SetMode(wayland.ZxdgToplevelDecorationV1ModeClientSide)
		} else {
			w.deco.SetMode(wayland.ZxdgToplevelDecorationV1ModeServerSide)
			w.decoClient = false // until the compositor says otherwise
		}
		if cfg.ClientFrame {
			w.decoClient = true
		}
	}
	w.csd = w.decoClient && !cfg.Borderless

	w.sendLimits()
	if cfg.Maximized {
		w.top.SetMaximized()
	}
	if cfg.Fullscreen {
		w.top.SetFullscreen(nil)
	}

	w.top.OnConfigure(func(width, height int32, states []byte) {
		w.pend.w, w.pend.h = width, height
		w.pend.states = append(w.pend.states[:0], states...)
	})
	w.top.OnClose(func() { w.emit(CloseEvent{}) })
	w.xs.OnConfigure(w.onXdgConfigure)
	w.surf.Commit() // xdg-shell: the initial commit has no buffer and asks for the first configure
	return w, nil
}

func clipTitle(s string) string {
	// The wire string is bounded by the protocol's 4 KiB message limit.
	if len(s) > 2048 {
		s = s[:2048]
		for len(s) > 0 && s[len(s)-1]&0xc0 == 0x80 { // do not cut a rune
			s = s[:len(s)-1]
		}
	}
	return s
}

// sendLimits sends the configuration's size limits.
func (w *Window) sendLimits() {
	minW, minH, maxW, maxH := w.surfaceLimits()
	w.top.SetMinSize(minW, minH)
	w.top.SetMaxSize(maxW, maxH)
}

// surfaceLimits is the configuration's content-size limits as surface-size
// limits: a client frame adds to the logical pixels.
func (w *Window) surfaceLimits() (minW, minH, maxW, maxH int32) {
	c := w.cfg
	lim := backend.Limits{MinW: c.MinWidth, MinH: c.MinHeight, MaxW: c.MaxWidth, MaxH: c.MaxHeight}
	if c.NoResize {
		lim = backend.Limits{MinW: c.Width, MinH: c.Height, MaxW: c.Width, MaxH: c.Height}
	}
	l, t, r, b := 0, 0, 0, 0
	if w.csd {
		l, t, r, b = csdBorder, csdTitle, csdBorder, csdBorder
	}
	add := func(v, extra int) int32 {
		if v <= 0 {
			return 0
		}
		return int32(v + extra)
	}
	return add(lim.MinW, l+r), add(lim.MinH, t+b), add(lim.MaxW, l+r), add(lim.MaxH, t+b)
}

// SetLimits changes the interactive resize limits, logical pixels (zero =
// none).
func (w *Window) SetLimits(minW, minH, maxW, maxH int) {
	if w.top == nil {
		return
	}
	w.cfg.MinWidth, w.cfg.MinHeight, w.cfg.MaxWidth, w.cfg.MaxHeight = minW, minH, maxW, maxH
	// The limits given apply even to a window made without resizing.
	fixed := w.cfg.NoResize
	w.cfg.NoResize = false
	w.sendLimits()
	w.cfg.NoResize = fixed
	w.surf.Commit()
}

func (w *Window) onXdgConfigure(serial uint32) {
	w.xs.AckConfigure(serial)
	var st StateEvent
	for _, b := range statesOf(w.pend.states) {
		switch b {
		case wayland.XdgToplevelStateMaximized:
			st.Maximized = true
		case wayland.XdgToplevelStateFullscreen:
			st.Fullscreen = true
		case wayland.XdgToplevelStateActivated:
			st.Activated = true
		case wayland.XdgToplevelStateResizing:
			st.Resizing = true
		case wayland.XdgToplevelStateTiledLeft, wayland.XdgToplevelStateTiledRight,
			wayland.XdgToplevelStateTiledTop, wayland.XdgToplevelStateTiledBottom:
			st.Tiled = true
		}
	}
	first := !w.configured
	wasCSD := w.csd
	w.csd = w.decoClient && !w.cfg.Borderless
	if w.pxW > 0 || w.pxH > 0 {
		pw, ph := int(w.pend.w), int(w.pend.h)
		given := pw > 0 && ph > 0
		if given && w.csd && !st.Fullscreen {
			pw, ph = contentSize(pw, ph)
		}
		switch {
		case st.Maximized || st.Fullscreen || st.Tiled:
		case given && (pw != w.cfg.Width || ph != w.cfg.Height):
			w.pxW, w.pxH = 0, 0 // the compositor chose the size
		default:
			// No size, or our own guess echoed back: ours to choose.
			if lw, lh, ok := w.pixelSizeWanted(); ok {
				if lw > 0 {
					w.cfg.Width = lw
				}
				if lh > 0 {
					w.cfg.Height = lh
				}
				w.normW, w.normH = w.cfg.Width, w.cfg.Height
				w.pend.w, w.pend.h = 0, 0
				w.sendLimits()
			}
		}
	}
	nw, nh := w.cw, w.ch
	switch {
	case w.pend.w > 0 && w.pend.h > 0:
		nw, nh = int(w.pend.w), int(w.pend.h)
		if w.csd && !st.Fullscreen {
			nw, nh = contentSize(nw, nh)
		}
	case first:
		nw, nh = w.cfg.Width, w.cfg.Height
	case w.normW > 0 && !st.Maximized && !st.Fullscreen && !st.Tiled:
		// xdg_toplevel.configure: 0 x 0 means the client picks, so go
		// back to the size it had before the compositor changed it.
		nw, nh = w.normW, w.normH
	}
	if !st.Maximized && !st.Fullscreen && !st.Tiled {
		w.normW, w.normH = nw, nh
	}
	w.configured = true
	changedState := st != w.state
	w.state = st
	if wasCSD != w.csd && !first {
		w.sendLimits()
	}
	if changedState && !first {
		w.emit(w.state)
	}
	if nw != w.cw || nh != w.ch || first {
		w.cw, w.ch = nw, nh
		if w.csd && !st.Fullscreen {
			sw, sh := frameSize(nw, nh)
			w.xs.SetWindowGeometry(0, 0, int32(sw), int32(sh))
		}
		w.emit(ResizeEvent{Width: nw, Height: nh})
		return
	}
	w.surf.Commit() // acknowledge a configure that changed nothing the application draws
}

func statesOf(b []byte) []wayland.XdgToplevelState {
	out := make([]wayland.XdgToplevelState, 0, len(b)/4)
	for i := 0; i+4 <= len(b) && i < 256; i += 4 {
		out = append(out, wayland.XdgToplevelState(uint32(b[i])|uint32(b[i+1])<<8|uint32(b[i+2])<<16|uint32(b[i+3])<<24))
	}
	return out
}

// ---- popups ----

// NewPopup creates a popup of parent placed by p. With grab the compositor
// directs input to the popup and dismisses it (PopupDoneEvent) when the user
// clicks elsewhere; the grab needs the serial of a recent input event, which
// the seat remembers.
func (d *Display) NewPopup(parent *Window, p placement.Popup, grab bool) (*Window, error) {
	if parent == nil || parent.closed {
		return nil, ErrClosed
	}
	if !parent.configured {
		return nil, ErrNotConfigured
	}
	w := &Window{kind: KindPopup, parent: parent}
	d.newSurface(w)
	pos := d.wm.CreatePositioner()
	defer pos.Destroy()
	ox, oy := 0, 0
	if parent.kind == KindToplevel {
		l, t, _, _ := parent.Frame()
		ox, oy = l, t
	}
	w.popupOX, w.popupOY = ox, oy
	pos.SetSize(int32(max(p.Size.Width, 1)), int32(max(p.Size.Height, 1)))
	pos.SetAnchorRect(int32(p.AnchorRect.X+ox), int32(p.AnchorRect.Y+oy), int32(max(p.AnchorRect.Width, 1)), int32(max(p.AnchorRect.Height, 1)))
	pos.SetAnchor(wayland.XdgPositionerAnchor(positionerEdge(p.Anchor)))
	pos.SetGravity(wayland.XdgPositionerGravity(positionerEdge(p.Gravity)))
	pos.SetOffset(int32(p.Offset.X), int32(p.Offset.Y))
	pos.SetConstraintAdjustment(wayland.XdgPositionerConstraintAdjustment(p.Adjust))
	w.xs = d.wm.GetXdgSurface(w.surf)
	switch {
	case parent.xs != nil && parent.kind != KindLayer:
		w.popup = w.xs.GetPopup(parent.xs, pos)
	case parent.layer != nil:
		w.popup = w.xs.GetPopup(nil, pos)
		parent.layer.GetPopup(w.popup)
	default:
		return nil, errors.New("wl: popup parent has no xdg surface")
	}
	w.popup.OnConfigure(func(x, y, width, height int32) {
		w.popupX, w.popupY = int(x), int(y)
		w.pend.w, w.pend.h = width, height
		w.emit(PopupConfigureEvent{X: int(x) - ox, Y: int(y) - oy, Width: int(width), Height: int(height)})
	})
	w.popup.OnPopupDone(func() { w.emit(PopupDoneEvent{}) })
	w.xs.OnConfigure(func(serial uint32) {
		w.xs.AckConfigure(serial)
		first := !w.configured
		w.configured = true
		nw, nh := int(w.pend.w), int(w.pend.h)
		if nw > 0 && nh > 0 && (nw != w.cw || nh != w.ch || first) {
			w.cw, w.ch = nw, nh
			w.emit(ResizeEvent{Width: nw, Height: nh})
			return
		}
		w.surf.Commit()
	})
	if grab && d.seat != nil {
		w.popup.Grab(d.seat.proxy, d.seat.serial)
	}
	w.surf.Commit()
	return w, nil
}

// PopupPosition is where the compositor placed the popup, relative to its
// parent's content origin.
func (w *Window) PopupPosition() (x, y int) { return w.popupX - w.popupOX, w.popupY - w.popupOY }

// ---- layer surfaces ----

// LayerConfig describes a wlr-layer-shell surface.
type LayerConfig struct {
	// Namespace identifies the surface's purpose to the compositor
	// ("overlay", "panel").
	Namespace string
	// Layer is 0 background, 1 bottom, 2 top, 3 overlay.
	Layer uint32
	// Anchor is a bit set: 1 top, 2 bottom, 4 left, 8 right.
	Anchor uint32
	// Width and Height are the requested size in logical pixels; zero along
	// an axis that is anchored on both sides means "fill".
	Width, Height int
	// PixelWidth and PixelHeight are as in [Config]; leave zero an axis that
	// is stretched between two anchors.
	PixelWidth, PixelHeight int
	// Margin is the distance from the anchored edges: top, right, bottom,
	// left.
	Margin [4]int
	// ExclusiveZone reserves space (>0), asks not to be moved by others (0)
	// or ignores them (-1).
	ExclusiveZone int
	// Keyboard is 0 none, 1 exclusive, 2 on demand.
	Keyboard uint32
	// ClickThrough gives the surface an empty input region.
	ClickThrough bool
	// Output places the surface on a specific output (default: the
	// compositor's choice).
	Output *Output
}

// NewLayer creates a layer surface. It fails with ErrUnsupported when the
// compositor has no wlr-layer-shell.
func (d *Display) NewLayer(cfg LayerConfig) (*Window, error) {
	if d.layer == nil {
		return nil, fmt.Errorf("%w: wlr-layer-shell", ErrUnsupported)
	}
	w := &Window{kind: KindLayer, pxW: cfg.PixelWidth, pxH: cfg.PixelHeight, layerW: max(cfg.Width, 0), layerH: max(cfg.Height, 0)}
	d.newSurface(w)
	var out *wayland.Output
	if cfg.Output != nil {
		out = cfg.Output.proxy
	}
	w.layer = d.layer.GetLayerSurface(w.surf, out, wayland.ZwlrLayerShellV1Layer(cfg.Layer), clip(cfg.Namespace))
	w.layer.SetSize(uint32(max(cfg.Width, 0)), uint32(max(cfg.Height, 0)))
	w.layer.SetAnchor(wayland.ZwlrLayerSurfaceV1Anchor(cfg.Anchor))
	w.layer.SetMargin(int32(cfg.Margin[0]), int32(cfg.Margin[1]), int32(cfg.Margin[2]), int32(cfg.Margin[3]))
	w.layer.SetExclusiveZone(int32(cfg.ExclusiveZone))
	w.layer.SetKeyboardInteractivity(wayland.ZwlrLayerSurfaceV1KeyboardInteractivity(cfg.Keyboard))
	if cfg.ClickThrough {
		r := d.comp.CreateRegion()
		w.surf.SetInputRegion(r)
		r.Destroy()
	}
	w.layer.OnConfigure(func(serial uint32, width, height uint32) {
		w.layer.AckConfigure(serial)
		nw, nh := int(width), int(height)
		if nw == 0 {
			nw = max(w.layerW, 1)
		}
		if nh == 0 {
			nh = max(w.layerH, 1)
		}
		// The size is ours while the compositor only echoes what was asked.
		if lw, lh, ok := w.pixelSizeWanted(); ok {
			oldW, oldH := w.layerW, w.layerH
			if lw > 0 && nw == oldW {
				nw, w.layerW = lw, lw
			}
			if lh > 0 && nh == oldH {
				nh, w.layerH = lh, lh
			}
			if w.layerW != oldW || w.layerH != oldH {
				w.layer.SetSize(uint32(w.layerW), uint32(w.layerH))
			}
		}
		first := !w.configured
		w.configured = true
		if first || nw != w.cw || nh != w.ch {
			w.cw, w.ch = nw, nh
			w.emit(ResizeEvent{Width: nw, Height: nh})
			return
		}
		w.surf.Commit()
	})
	w.layer.OnClosed(func() { w.emit(CloseEvent{}) })
	w.surf.Commit()
	return w, nil
}

// SetClickThrough makes pointer and touch input pass through the surface
// (an empty input region) or restores normal input.
func (w *Window) SetClickThrough(on bool) {
	if on {
		r := w.d.comp.CreateRegion()
		w.surf.SetInputRegion(r)
		r.Destroy()
	} else {
		w.surf.SetInputRegion(nil)
	}
	w.surf.Commit()
}

// SetLayerGeometry changes layer, anchor, margins (top, right, bottom,
// left) and exclusive zone of a layer surface.
func (w *Window) SetLayerGeometry(layer, anchor uint32, margin [4]int, zone int) {
	if w.layer == nil {
		return
	}
	w.layer.SetLayer(wayland.ZwlrLayerShellV1Layer(layer))
	w.layer.SetAnchor(wayland.ZwlrLayerSurfaceV1Anchor(anchor))
	w.layer.SetMargin(int32(margin[0]), int32(margin[1]), int32(margin[2]), int32(margin[3]))
	w.layer.SetExclusiveZone(int32(zone))
	w.surf.Commit()
}

// ---- state requests ----

// SetTitle changes the window title.
func (w *Window) SetTitle(title string) {
	w.title = title
	if w.top != nil {
		w.top.SetTitle(clipTitle(title))
	}
}

// Maximize asks for the maximized state; the compositor answers with a
// configure, which arrives as a StateEvent.
func (w *Window) Maximize() {
	if w.top != nil {
		w.top.SetMaximized()
	}
}

// Unmaximize asks the compositor to restore the window.
func (w *Window) Unmaximize() {
	if w.top != nil {
		w.top.UnsetMaximized()
	}
}

// Fullscreen asks for fullscreen on out (nil: the compositor's choice).
func (w *Window) Fullscreen(out *Output) {
	if w.top == nil {
		return
	}
	if out != nil {
		w.top.SetFullscreen(out.proxy)
	} else {
		w.top.SetFullscreen(nil)
	}
}

// Unfullscreen leaves fullscreen.
func (w *Window) Unfullscreen() {
	if w.top != nil {
		w.top.UnsetFullscreen()
	}
}

// Minimize asks the compositor to minimise the window. Wayland has no way to
// restore it from the client.
func (w *Window) Minimize() {
	if w.top != nil {
		w.top.SetMinimized()
	}
}

// Move starts an interactive move with the pointer; it needs the serial of
// the press that began it, which the seat remembers.
func (w *Window) Move() error {
	s := w.d.seat
	if w.top == nil || s == nil {
		return ErrUnsupported
	}
	w.top.Move(s.proxy, s.serial)
	return nil
}

// Resize starts an interactive resize from an edge (placement.Edge values
// Top, Bottom, Left, Right and the corners).
func (w *Window) Resize(e placement.Edge) error {
	s := w.d.seat
	if w.top == nil || s == nil {
		return ErrUnsupported
	}
	w.top.Resize(s.proxy, s.serial, edgeToResize(e))
	return nil
}

// ResizeBits is Resize with the xdg-shell edge bit set: 1 top, 2 bottom,
// 4 left, 8 right, combined for corners.
func (w *Window) ResizeBits(edges uint32) error {
	s := w.d.seat
	if w.top == nil || s == nil {
		return ErrUnsupported
	}
	w.top.Resize(s.proxy, s.serial, wayland.XdgToplevelResizeEdge(edges))
	return nil
}

// HasWindowMenu reports whether ShowMenu can ask the compositor.
func (w *Window) HasWindowMenu() bool { return w.top != nil && w.d.seat != nil }

// ShowMenu asks the compositor to show its window menu at x, y (content
// coordinates).
func (w *Window) ShowMenu(x, y int) error {
	s := w.d.seat
	if w.top == nil || s == nil {
		return ErrUnsupported
	}
	l, t, _, _ := w.Frame()
	w.top.ShowWindowMenu(s.proxy, s.serial, int32(x+l), int32(y+t))
	return nil
}

// SetSize changes the content size. A Wayland client sizes its own surface:
// the compositor follows the next buffer, so the application is told through
// a ResizeEvent to draw at the new size. A maximized, fullscreen or tiled
// window keeps the compositor's size.
func (w *Window) SetSize(width, height int) {
	if w.closed || !w.configured || w.kind != KindToplevel || width <= 0 || height <= 0 {
		return
	}
	w.pxW, w.pxH = 0, 0
	if w.state.Maximized || w.state.Fullscreen || w.state.Tiled {
		return
	}
	if width == w.cw && height == w.ch {
		return
	}
	w.cw, w.ch = width, height
	w.normW, w.normH = width, height
	if w.csd {
		sw, sh := frameSize(width, height)
		w.xs.SetWindowGeometry(0, 0, int32(sw), int32(sh))
	}
	w.emit(ResizeEvent{Width: width, Height: height})
}

// Seat returns the display's seat (nil without one).
func (w *Window) Seat() *Seat { return w.d.seat }

// Output returns the output the window is mostly on, nil when unknown.
func (w *Window) Output() *Output {
	for _, p := range w.entered {
		for _, o := range w.d.outputs {
			if o.proxy == p {
				return o
			}
		}
	}
	return nil
}

func edgeToResize(e placement.Edge) wayland.XdgToplevelResizeEdge {
	switch e {
	case placement.Top:
		return wayland.XdgToplevelResizeEdgeTop
	case placement.Bottom:
		return wayland.XdgToplevelResizeEdgeBottom
	case placement.Left:
		return wayland.XdgToplevelResizeEdgeLeft
	case placement.Right:
		return wayland.XdgToplevelResizeEdgeRight
	case placement.TopLeft:
		return wayland.XdgToplevelResizeEdgeTopLeft
	case placement.TopRight:
		return wayland.XdgToplevelResizeEdgeTopRight
	case placement.BottomLeft:
		return wayland.XdgToplevelResizeEdgeBottomLeft
	case placement.BottomRight:
		return wayland.XdgToplevelResizeEdgeBottomRight
	}
	return wayland.XdgToplevelResizeEdgeNone
}

// Activate asks the compositor to give the window focus, through an
// xdg-activation token it requests itself. It returns ErrUnsupported without
// the protocol.
func (w *Window) Activate() error { return w.ActivateWith("") }

// ActivateWith activates the window with a token the application got from its
// launcher (XDG_ACTIVATION_TOKEN); an empty token asks the compositor for a
// new one first, on behalf of the application's window that has the input.
func (w *Window) ActivateWith(token string) error {
	d := w.d
	if d.activ == nil {
		return fmt.Errorf("%w: xdg-activation", ErrUnsupported)
	}
	if token != "" {
		d.activ.Activate(token, w.surf)
		return nil
	}
	tok := d.activ.GetActivationToken()
	if d.seat != nil {
		tok.SetSerial(d.seat.serial, d.seat.proxy)
	}
	// xdg-activation-v1, set_surface: the surface requesting the token, "not the
	// surface that will be activated". A compositor refuses a request made in
	// the name of a window that does not have the input.
	from := w
	if s := d.seat; s != nil {
		if s.kbdFocus != nil {
			from = s.kbdFocus
		} else if s.ptrFocus != nil {
			from = s.ptrFocus
		}
	}
	if w.cfg.AppID != "" {
		tok.SetAppID(w.cfg.AppID)
	}
	tok.SetSurface(from.surf)
	tok.OnDone(func(t string) {
		d.activ.Activate(t, w.surf)
		tok.Destroy()
	})
	tok.Commit()
	return nil
}

// WouldBlock reports whether Present would fail with ErrBusy now; strict
// also counts a frame the compositor has not shown yet.
func (w *Window) WouldBlock(strict bool) bool {
	if strict && w.framePending {
		return true
	}
	for i := range w.ring.bufs {
		if w.ring.pool == nil || !w.ring.bufs[i].busy {
			return false
		}
	}
	return true
}

// Close destroys the window's protocol objects. The window is unusable
// afterwards; Close is idempotent.
func (w *Window) Close() {
	if w.closed {
		return
	}
	w.closed = true
	d := w.d
	if s := d.seat; s != nil {
		s.forget(w)
		s.forgetDrag(w)
		if s.source != nil && s.source.w == w {
			s.source.end(0)
		}
	}
	delete(d.windows, w.surf)
	w.frameCB = nil
	if w.deco != nil {
		w.deco.Destroy()
	}
	w.unexport()
	if w.appmenu != nil {
		w.appmenu.Release()
	}
	if w.top != nil {
		w.top.Destroy()
	}
	if w.popup != nil {
		w.popup.Destroy()
	}
	if w.layer != nil {
		w.layer.Destroy()
	}
	if w.xs != nil {
		w.xs.Destroy()
	}
	if w.vp != nil {
		w.vp.Destroy()
	}
	if w.fs != nil {
		w.fs.Destroy()
	}
	if w.dmaFB != nil {
		w.dmaFB.Destroy()
	}
	w.surf.Destroy()
	w.ring.release()
	w.icon.release()
}

// ---- drawing ----

// Present shows img as the window's content. damage lists the changed
// rectangles in image pixels; none means the whole image. The image should
// have PixelSize dimensions; with a viewporter (all current compositors) a
// different size is scaled to the window, otherwise it is an error.
//
// The pixels are copied, so img.Pix may be reused at once. Present returns
// ErrBusy when the compositor holds every buffer; wait for a FrameEvent.
func (w *Window) Present(img Image, damage ...placement.Rect) error {
	if w.closed {
		return ErrClosed
	}
	if !w.configured {
		return ErrNotConfigured
	}
	if img.Width <= 0 || img.Height <= 0 || img.Stride < img.Width*4 || len(img.Pix) < img.Stride*(img.Height-1)+img.Width*4 {
		return fmt.Errorf("wl: bad image %dx%d stride %d with %d bytes", img.Width, img.Height, img.Stride, len(img.Pix))
	}
	lt, tp, rt, bt := w.Frame()
	framed := lt+tp+rt+bt > 0
	ox, oy, bw, bh := 0, 0, img.Width, img.Height
	if framed {
		fl, ft := pxRound(lt, w.scale), pxRound(tp, w.scale)
		fr, fb := pxRound(rt, w.scale), pxRound(bt, w.scale)
		ox, oy = fl, ft
		bw, bh = img.Width+fl+fr, img.Height+ft+fb
	}
	integer := w.vp == nil || (!w.fracScale && w.scale == math.Trunc(w.scale))
	if integer {
		if sc := int(w.scale); bw%sc != 0 || bh%sc != 0 {
			return fmt.Errorf("wl: image %dx%d is not a multiple of the scale %d", bw, bh, sc)
		}
	}
	if err := w.ring.ensure(bw, bh); err != nil {
		return err
	}
	i, pix, err := w.ring.acquire()
	if err != nil {
		return err
	}
	stride := w.ring.stride
	if framed {
		drawFrame(pix, stride, bw, bh, w.scale, w.state.Activated, w.state.Maximized, w.hoverClose, w.title)
	}
	for y := 0; y < img.Height; y++ {
		copy(pix[(y+oy)*stride+ox*4:], img.Pix[y*img.Stride:y*img.Stride+img.Width*4])
	}

	if integer {
		if sc := int32(w.scale); sc != w.bufScale {
			w.surf.SetBufferScale(sc)
			w.bufScale = sc
		}
	} else {
		w.vp.SetDestination(int32(w.cw+lt+rt), int32(w.ch+tp+bt))
	}
	w.surf.Attach(w.ring.bufs[i].buf, 0, 0)
	w.ring.bufs[i].busy = true
	w.presented = true
	w.pixelSizeDone()
	if len(damage) == 0 || framed {
		w.surf.DamageBuffer(0, 0, int32(bw), int32(bh))
	} else {
		for _, r := range damage {
			r = clampRect(r, img.Width, img.Height)
			if r.Width > 0 && r.Height > 0 {
				w.surf.DamageBuffer(int32(r.X), int32(r.Y), int32(r.Width), int32(r.Height))
			}
		}
	}
	cb := w.surf.Frame()
	w.frameCB = cb
	w.framePending = true
	cb.OnDone(func(t uint32) {
		if w.frameCB == cb {
			w.framePending = false
			w.emit(FrameEvent{Time: t})
		}
	})
	w.surf.Commit()
	return nil
}

// FramePending reports whether a frame callback is outstanding: a new
// Present before it fires is allowed but shows nothing extra.
func (w *Window) FramePending() bool { return w.framePending }

func pxRound(v int, s float64) int { return int(math.Round(float64(v) * s)) }

func clampRect(r placement.Rect, w, h int) placement.Rect {
	x0, y0 := max(r.X, 0), max(r.Y, 0)
	x1, y1 := min(r.X+r.Width, w), min(r.Y+r.Height, h)
	return placement.Rect{X: x0, Y: y0, Width: max(x1-x0, 0), Height: max(y1-y0, 0)}
}

// SetOpaque tells the compositor the content is fully opaque, which lets it
// skip blending.
func (w *Window) SetOpaque(on bool) {
	if !on {
		w.surf.SetOpaqueRegion(nil)
		return
	}
	r := w.d.comp.CreateRegion()
	r.Add(0, 0, 1<<20, 1<<20)
	w.surf.SetOpaqueRegion(r)
	r.Destroy()
}

// ForeignHandle returns the handle under which the window's toplevel is
// exported through xdg-foreign, or "" before the compositor sent it and where
// it has no exporter. It is safe from any goroutine.
func (w *Window) ForeignHandle() string {
	h, _ := w.handle.Load().(string)
	return h
}

// CanMinimize reports whether the compositor offers minimizing; one that does
// not say is taken to.
func (w *Window) CanMinimize() bool { return w.top != nil && !w.noMinimize }

// Hide unmaps a toplevel: a null buffer (xdg-shell, "Unmapping").
func (w *Window) Hide() {
	if w.closed || w.hidden || w.top == nil {
		return
	}
	w.hidden = true
	if s := w.d.seat; s != nil {
		s.pointerHidden(w)
	}
	if w.cw > 0 {
		w.cfg.Width, w.cfg.Height = w.cw, w.ch
	}
	w.frameCB, w.framePending = nil, false
	w.unexport() // unmapping invalidates the exported handle
	w.surf.Attach(nil, 0, 0)
	w.surf.Commit()
	w.configured = false
}

// Show maps a hidden toplevel again. Unmapping reset its state, so it is set
// again; the initial commit asks for a configure, which reports the size.
func (w *Window) Show() {
	if w.closed || !w.hidden {
		return
	}
	w.hidden = false
	w.top.SetTitle(clipTitle(w.title))
	w.top.SetAppID(clip(w.cfg.AppID))
	w.sendLimits()
	w.sendIcon() // unmapping reset it
	w.surf.Commit()
	w.export()
}

// Hidden reports whether the window is unmapped by [Window.Hide].
func (w *Window) Hidden() bool { return w.hidden }

// export makes a handle so a dialog another process shows (a portal's) can be
// made transient for this window (xdg-foreign).
func (w *Window) export() {
	d := w.d
	store := func(h string) { w.handle.Store(clip(h)) }
	switch {
	case d.exporterV1 != nil && (d.ForeignV1 || d.exporter == nil):
		w.exportedV1 = d.exporterV1.Export(w.surf)
		w.exportedV1.OnHandle(store)
	case d.exporter != nil:
		w.exported = d.exporter.ExportToplevel(w.surf)
		w.exported.OnHandle(store)
	}
}

func (w *Window) unexport() {
	if w.exported != nil {
		w.exported.Destroy()
		w.exported = nil
	}
	if w.exportedV1 != nil {
		w.exportedV1.Destroy()
		w.exportedV1 = nil
	}
	w.handle.Store("")
}

// positionerEdge is the edge as xdg_positioner numbers it, where the middle is
// "none".
func positionerEdge(e placement.Edge) placement.Edge {
	if e == placement.Center {
		return placement.None
	}
	return e
}
