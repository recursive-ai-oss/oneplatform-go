package oneplatform

import (
	"errors"
	"os"
	"path/filepath"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/placement"
)

// Role is what a window is for.
type Role uint8

// The window roles.
const (
	// RoleToplevel is an ordinary window.
	RoleToplevel = Role(backend.Toplevel)
	// RoleDialog is a window of a parent.
	RoleDialog = Role(backend.Dialog)
	// RoleOverlay is a panel, dock or HUD.
	RoleOverlay = Role(backend.Overlay)
	// RolePopup is a transient window placed against a parent.
	RolePopup = Role(backend.Popup)
)

// String returns "toplevel", "dialog", "overlay" or "popup".
func (r Role) String() string {
	return [...]string{"toplevel", "dialog", "overlay", "popup"}[min(r, RolePopup)]
}

// DecorationKind is the frame a window has.
type DecorationKind = backend.DecorationKind

// The frames a window can have.
const (
	// FrameNone has no frame.
	FrameNone = backend.FrameNone
	// FrameServer is drawn by the window system.
	FrameServer = backend.FrameServer
	// FrameClient is drawn by the program.
	FrameClient = backend.FrameClient
)

// Handle is a window's native identity for a GPU library: the raw display and
// window values of the platform (an X11 connection descriptor and window ID;
// on Wayland the protocol object ids, the wl_display (always 1) and the
// wl_surface of the window in this process's connection, because pure Go has
// no libwayland pointers to give). A GPU library on Linux presents through
// [Window.PresentDMABuf] instead of creating its own surface from the handle.
type Handle = backend.Handle

// Icon is one window icon image, RGBA, 4 bytes per pixel.
type Icon = backend.Icon

// Cursor is a pointer shape.
type Cursor = backend.Cursor

// Frame is one frame of BGRA pixels for [Window.Present].
type Frame = backend.Frame

// DMABufFrame is a GPU-rendered frame exported as dma-buf planes, for
// [Window.PresentDMABuf]. Key names the underlying buffer so repeated frames
// of one swapchain image reuse a single import; Ready is a sync_file that
// signals when rendering is done; Release runs once the window system has
// finished reading the buffer. Descriptors stay owned by the caller.
type DMABufFrame = backend.DMABufFrame

// DMABufFormat is a DRM pixel format and the layout modifiers a window
// imports for it; see [Window.DMABufFormats].
type DMABufFormat = backend.DMABufFormat

// DMAPlane is one plane of a [DMABufFrame].
type DMAPlane = backend.DMAPlane

// TextInput describes the field being edited, for input methods and
// on-screen keyboards.
type TextInput = backend.TextInput

// Window is one window. Its methods are used from the app's goroutine.
type Window struct {
	app    *App
	impl   backend.Window
	id     int
	role   Role
	parent *Window
	closed bool

	onResize func(event.Resize)
}

func defaultAppID() string {
	if len(os.Args) > 0 {
		return filepath.Base(os.Args[0])
	}
	return "oneplatform"
}

// ID returns the number events carry as their window.
func (w *Window) ID() int { return w.id }

// App returns the window's app.
func (w *Window) App() *App { return w.app }

// Parent returns the parent of a dialog or popup, or nil.
func (w *Window) Parent() *Window { return w.parent }

// Role returns what the window is for.
func (w *Window) Role() Role {
	if w.role == RoleOverlay && w.impl.Snapshot().FellBack {
		return RoleToplevel
	}
	return w.role
}

// IsClosed reports whether the window is closed.
func (w *Window) IsClosed() bool { return w.closed || w.impl.Snapshot().Closed }

// Close closes the window. It is safe to call twice.
func (w *Window) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	err := w.impl.Close()
	w.app.forget(w.id)
	return err
}

func (w *Window) snap() backend.State { return w.impl.Snapshot() }

// Title returns the title.
func (w *Window) Title() string { return w.snap().Title }

// Size returns the content size in logical pixels.
func (w *Window) Size() (width, height int) { s := w.snap(); return s.Width, s.Height }

// Position returns the window's top-left on the desktop in pixels; Wayland
// compositors do not tell programs, so it is 0, 0 there.
func (w *Window) Position() (x, y int) { s := w.snap(); return s.X, s.Y }

// PositionInParent returns a popup's place in its parent's content area.
func (w *Window) PositionInParent() (x, y int) { s := w.snap(); return s.PosInParentX, s.PosInParentY }

// Scale returns physical pixels per logical pixel.
func (w *Window) Scale() float32 { return w.snap().Scale }

// DensityDPI returns the dots per inch the window's screen reports; 96 times
// the scale where it reports none.
func (w *Window) DensityDPI() float32 { return w.snap().DensityDPI }

// PixelSize returns the content size in physical pixels, the size of the
// frame [Window.Present] wants.
func (w *Window) PixelSize() (width, height int) {
	s := w.snap()
	sc := s.Scale
	if sc <= 0 {
		sc = 1
	}
	return int(float32(s.Width)*sc + 0.5), int(float32(s.Height)*sc + 0.5)
}

// IsFocused reports whether the window has keyboard focus.
func (w *Window) IsFocused() bool { return w.snap().Focused }

// IsMaximized, IsMinimized and IsFullscreen report the window's state.
func (w *Window) IsMaximized() bool { return w.snap().Maximized }

// IsMinimized reports whether the window is minimized.
func (w *Window) IsMinimized() bool { return w.snap().Minimized }

// IsFullscreen reports whether the window is fullscreen.
func (w *Window) IsFullscreen() bool { return w.snap().Fullscreen }

// KeepAbove reports whether the window is kept above others.
func (w *Window) KeepAbove() bool { return w.snap().KeepAbove }

// CanKeepAbove reports whether [Window.SetKeepAbove] can work here.
func (w *Window) CanKeepAbove() bool { return w.snap().CanKeepAbove }

// CanPlace reports whether programs may position windows here.
func (w *Window) CanPlace() bool { return w.snap().CanPlace }

// CanPresentPixels reports whether [Window.Present] works.
func (w *Window) CanPresentPixels() bool { return w.snap().CanPresentPixels }

// ClickThrough reports whether pointer input falls through the window.
func (w *Window) ClickThrough() bool { return w.snap().ClickThrough }

// CursorHidden and CursorLocked report the pointer's state over the window.
func (w *Window) CursorHidden() bool { return w.snap().CursorHidden }

// CursorLocked reports whether the pointer is locked.
func (w *Window) CursorLocked() bool { return w.snap().CursorLocked }

// TextInputActive reports whether text input was started.
func (w *Window) TextInputActive() bool { return w.snap().TextInputActive }

// Decoration returns the frame the window has.
func (w *Window) Decoration() DecorationKind { return w.snap().Decoration }

// ContentInsets returns the frame around the content in logical pixels:
// left, top, right, bottom.
func (w *Window) ContentInsets() (l, t, r, b int) {
	s := w.snap()
	return s.InsetLeft, s.InsetTop, s.InsetRight, s.InsetBottom
}

// NativeHandle returns the native handle: see [Handle] for what its values
// mean on each platform (Wayland: protocol object ids; GPU frames go through
// [Window.PresentDMABuf]).
func (w *Window) NativeHandle() Handle { return w.impl.Native() }

// Placement returns the window's position, size and state, for saving and a
// later [WithPlacement].
func (w *Window) Placement() placement.Window {
	s := w.snap()
	st := placement.Normal
	switch {
	case s.Fullscreen:
		st = placement.Fullscreen
	case s.Maximized:
		st = placement.Maximized
	}
	return placement.Window{X: s.X, Y: s.Y, Width: s.Width, Height: s.Height, State: st, HasPosition: s.CanPlace}
}

// SetTitle sets the title.
func (w *Window) SetTitle(title string) { w.impl.SetTitle(title) }

// SetIcon sets the icon from RGBA images (several sizes are better) and an
// icon-theme name; it reports whether the window system took one.
func (w *Window) SetIcon(images []Icon, name string) bool { return w.impl.SetIcon(images, name) }

// RequestSize asks for a content size in logical pixels. The window system
// may answer with another; watch [event.Resize].
func (w *Window) RequestSize(width, height int) { w.impl.RequestSize(width, height) }

// SetResizeHandler sets a function called with each [event.Resize] of the
// window as soon as the app receives it, on the app's goroutine and inside the
// call that brought it (usually [App.Pump]); the event is queued as well. nil,
// the default, removes it.
//
// Use it to keep a window drawn while the user drags its edge. macOS resizes a
// window inside its own event loop, so Pump does not return until the drag
// ends; the handler runs for every step, and presenting from it shows the new
// content at once. The handler may call methods of the window and present, but
// must not call Pump.
func (w *Window) SetResizeHandler(fn func(event.Resize)) { w.onResize = fn }

// SetSizeLimits sets the smallest and largest content size; 0 means none.
func (w *Window) SetSizeLimits(minW, minH, maxW, maxH int) {
	w.impl.SetSizeLimits(minW, minH, maxW, maxH)
}

// MoveTo asks for a desktop position, or returns [ErrUnsupported] where
// programs cannot place windows (Wayland).
func (w *Window) MoveTo(x, y int) error { return w.impl.MoveTo(x, y) }

// Maximize maximizes the window.
func (w *Window) Maximize() { w.impl.Maximize() }

// Minimize minimizes the window.
func (w *Window) Minimize() { w.impl.Minimize() }

// Restore leaves maximized, minimized or fullscreen.
func (w *Window) Restore() { w.impl.Restore() }

// SetFullscreen enters or leaves fullscreen.
func (w *Window) SetFullscreen(on bool) { w.impl.SetFullscreen(on) }

// SetKeepAbove keeps the window above others. It returns a
// [*KeepAboveUnavailableError] where the window system has no way.
func (w *Window) SetKeepAbove(on bool) error { return w.impl.SetKeepAbove(on) }

// Activate asks the window system to focus the window; token is an
// activation token from the launching program, or empty. It may return
// [*ActivationUnavailableError] where focus stealing is refused.
func (w *Window) Activate(token string) error { return w.impl.Activate(token) }

// ApplyPlacement restores a saved placement, clamped to the screens.
func (w *Window) ApplyPlacement(p placement.Window) {
	w.impl.ApplyPlacement(p.ClampTo(w.app.WorkAreas()))
}

// SetCursor sets the pointer shape over the window.
func (w *Window) SetCursor(c Cursor) { w.impl.SetCursor(c) }

// SetCursorHidden hides or shows the pointer over the window.
func (w *Window) SetCursorHidden(hidden bool) { w.impl.SetCursorHidden(hidden) }

// SetCursorLocked locks the pointer in place and delivers
// [event.RelativeMotion] until unlocked.
func (w *Window) SetCursorLocked(locked bool) { w.impl.SetCursorLocked(locked) }

// SetClickThrough lets pointer input fall through the window.
func (w *Window) SetClickThrough(on bool) error { return w.impl.SetClickThrough(on) }

// SetTextInput starts, moves or stops text input. While active, the input
// method delivers [event.Composition] and [event.Text] and places its
// candidate window beside area (content logical pixels).
func (w *Window) SetTextInput(active bool, area placement.Rect) error {
	return w.impl.SetTextInput(TextInput{Active: active, Area: area})
}

// StartMove begins an interactive move from the press in progress.
func (w *Window) StartMove() { w.impl.StartMove() }

// ResizeEdge is a set of window edges.
type ResizeEdge uint8

// The edges for [Window.StartResize]; combine two for a corner.
const (
	// EdgeTop is the top edge.
	EdgeTop ResizeEdge = 1 << iota
	// EdgeBottom is the bottom edge.
	EdgeBottom
	// EdgeLeft is the left edge.
	EdgeLeft
	// EdgeRight is the right edge.
	EdgeRight
)

// StartResize begins an interactive resize by edge from the press in
// progress.
func (w *Window) StartResize(edge ResizeEdge) { w.impl.StartResize(int(edge)) }

// ShowWindowMenu shows the window system's menu for the window at x, y.
func (w *Window) ShowWindowMenu(x, y int) { w.impl.ShowWindowMenu(x, y) }

// Present draws a frame of BGRA pixels with premultiplied alpha as
// little-endian words, of [Window.PixelSize]. Damage lists the changed
// rectangles; none means all of it.
func (w *Window) Present(f Frame) error {
	if w.closed {
		return ErrClosed
	}
	if f.Width <= 0 || f.Height <= 0 {
		return errors.New("oneplatform: frame has no size")
	}
	if f.Stride == 0 {
		f.Stride = f.Width * 4
	}
	if f.Stride < f.Width*4 || len(f.Pixels) < f.Stride*(f.Height-1)+f.Width*4 {
		return errors.New("oneplatform: frame pixels are shorter than its size")
	}
	return w.impl.Present(f)
}

// FillSolid presents a frame of one colour, 0xAARRGGBB, over the whole
// window.
func (w *Window) FillSolid(argb uint32) error {
	pw, ph := w.PixelSize()
	px := make([]byte, pw*ph*4)
	for i := 0; i < len(px); i += 4 {
		px[i], px[i+1], px[i+2], px[i+3] = byte(argb), byte(argb>>8), byte(argb>>16), byte(argb>>24)
	}
	return w.Present(Frame{Pixels: px, Width: pw, Height: ph})
}

// PresentWouldBlock reports whether a [Window.Present] now would wait for the
// window system; strict also counts a frame not yet on screen.
func (w *Window) PresentWouldBlock(strict bool) bool { return w.impl.PresentWouldBlock(strict) }

// CanPresentDMABuf reports whether [Window.PresentDMABuf] can show frames on
// this window: on X11 that needs DRI3 1.2 and Present from the server.
func (w *Window) CanPresentDMABuf() bool {
	p, ok := w.impl.(backend.DMABufPresenter)
	return ok && !w.closed && p.CanPresentDMABuf()
}

// DMABufFormats lists the pixel formats and modifiers the window system
// imports for this window, so a GPU renderer can allocate buffers that
// [Window.PresentDMABuf] shows. Modifiers are most preferred first and 0 is
// LINEAR; formats follow the window system's preference order.
//
// On Wayland the list comes from the window's zwp_linux_dmabuf_v1 feedback:
// the tranches that target the compositor's main device (all tranches when
// none does), or the format and modifier events of version 3. On X11 it comes
// from DRI3 GetSupportedModifiers (DRI3 1.2) for XRGB8888 (depth 24) and
// ARGB8888 (depth 32), window modifiers before screen modifiers.
//
// The list is read when called, so a later call sees feedback the compositor
// has re-sent since (for example after the window moves to another GPU);
// callers that follow such changes query again, for instance on a scale or
// output change. The result is a copy. Where the session cannot import
// dma-bufs, including headless windows, it returns [ErrDMABufUnsupported] and
// the caller presents pixels with [Window.Present].
func (w *Window) DMABufFormats() ([]DMABufFormat, error) {
	if w.closed {
		return nil, ErrClosed
	}
	l, ok := w.impl.(backend.DMABufFormatLister)
	if !ok {
		return nil, ErrDMABufUnsupported
	}
	return l.DMABufFormats()
}

// PresentDMABuf shows a GPU frame without copying it through the CPU. It
// returns [ErrUnsupported] where [Window.CanPresentDMABuf] is false; callers
// then read the frame back and use [Window.Present]. Not safe for concurrent
// use with other methods.
func (w *Window) PresentDMABuf(f DMABufFrame) error {
	if w.closed {
		return ErrClosed
	}
	p, ok := w.impl.(backend.DMABufPresenter)
	if !ok {
		return ErrUnsupported
	}
	return p.PresentDMABuf(f)
}

// The values of [TextInput.Keyboard]: the kind of on-screen keyboard.
const (
	KeyboardText = iota
	KeyboardEmail
	KeyboardNumber
	KeyboardPhone
	KeyboardURL
	KeyboardPassword
)

// The values of [TextInput.ReturnKey]: the label of the return key.
const (
	ReturnDefault = iota
	ReturnDone
	ReturnGo
	ReturnNext
	ReturnSearch
	ReturnSend
	ReturnNewline
)

// SetTextInputOptions is [Window.SetTextInput] with the on-screen keyboard
// hints: Keyboard takes the Keyboard* constants, ReturnKey the Return*
// constants, and Autocorrect turns suggestions on. Desktop backends ignore
// the hints.
func (w *Window) SetTextInputOptions(t TextInput) error { return w.impl.SetTextInput(t) }
