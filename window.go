package oneplatform

import (
	"errors"
	"image"
	"image/draw"
	"os"
	"path/filepath"
	"strconv"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/dragdrop"
	"recursiveai.org/go/oneplatform/menu"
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
type DecorationKind uint8

// The frames a window can have.
const (
	// FrameNone has no frame.
	FrameNone DecorationKind = iota
	// FrameServer is drawn by the window system.
	FrameServer
	// FrameClient is drawn by the program.
	FrameClient
)

// The constants are converted to the backends' by number.
var _ = [1]struct{}{}[int(FrameClient)-int(backend.FrameClient)]

// Handle is a window's native identity for a GPU library.
type Handle struct {
	// Kind says which window system the values belong to.
	Kind BackendKind
	// Display is the X11 connection's descriptor or the wl_display id (always
	// 1); 0 elsewhere.
	Display uintptr
	// Window is the X11 window ID, the Wayland wl_surface id in this
	// process's connection, the Windows HWND or the macOS window; 0 where
	// there is none. Pure Go has no libwayland pointers to give, so on Linux
	// a GPU library presents through [Window.PresentDMABuf] instead of
	// creating a surface of its own.
	Window uint64
}

// maxIconSide bounds an icon picture's width and height.
const maxIconSide = 4096

// backendIcons copies the pictures into the backends' form, RGBA bytes that
// are not premultiplied. Nil, empty and oversized pictures are left out.
func backendIcons(images []image.Image) []backend.Icon {
	if images == nil {
		return nil
	}
	out := []backend.Icon{}
	for _, img := range images {
		if img == nil {
			continue
		}
		b := img.Bounds()
		if b.Dx() <= 0 || b.Dy() <= 0 || b.Dx() > maxIconSide || b.Dy() > maxIconSide {
			continue
		}
		c := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(c, c.Rect, img, b.Min, draw.Src)
		out = append(out, backend.Icon{Width: b.Dx(), Height: b.Dy(), RGBA: c.Pix})
	}
	return out
}

// Cursor is a pointer shape.
type Cursor uint8

// The pointer shapes: the keywords of the CSS cursor property.
const (
	// CursorDefault is the arrow.
	CursorDefault Cursor = iota
	// CursorText is the I-beam.
	CursorText
	// CursorPointer is the pointing hand.
	CursorPointer
	// CursorCrosshair is the crosshair.
	CursorCrosshair
	// CursorMove is the four-way arrow.
	CursorMove
	// CursorWait is the busy indicator.
	CursorWait
	// CursorNotAllowed is the forbidden sign.
	CursorNotAllowed
	// CursorResizeEW is the horizontal resize arrow.
	CursorResizeEW
	// CursorResizeNS is the vertical resize arrow.
	CursorResizeNS
	// CursorResizeNESW is the diagonal resize arrow, bottom left to top right.
	CursorResizeNESW
	// CursorResizeNWSE is the diagonal resize arrow, top left to bottom right.
	CursorResizeNWSE
	// CursorContextMenu is the arrow with a menu (context-menu).
	CursorContextMenu
	// CursorHelp is the arrow with a question mark (help).
	CursorHelp
	// CursorProgress is the arrow with a busy indicator (progress).
	CursorProgress
	// CursorCell is the table cell cross (cell).
	CursorCell
	// CursorVerticalText is the sideways I-beam (vertical-text).
	CursorVerticalText
	// CursorAlias marks that a shortcut would be made (alias).
	CursorAlias
	// CursorCopy marks that a copy would be made (copy).
	CursorCopy
	// CursorNoDrop marks that dropping is not allowed here (no-drop).
	CursorNoDrop
	// CursorGrab is the open hand (grab).
	CursorGrab
	// CursorGrabbing is the closed hand (grabbing).
	CursorGrabbing
	// CursorAllScroll scrolls in every direction (all-scroll).
	CursorAllScroll
	// CursorColResize moves a column divider (col-resize).
	CursorColResize
	// CursorRowResize moves a row divider (row-resize).
	CursorRowResize
	// CursorResizeN resizes the top edge (n-resize).
	CursorResizeN
	// CursorResizeE resizes the right edge (e-resize).
	CursorResizeE
	// CursorResizeS resizes the bottom edge (s-resize).
	CursorResizeS
	// CursorResizeW resizes the left edge (w-resize).
	CursorResizeW
	// CursorResizeNE resizes the top right corner (ne-resize).
	CursorResizeNE
	// CursorResizeNW resizes the top left corner (nw-resize).
	CursorResizeNW
	// CursorResizeSE resizes the bottom right corner (se-resize).
	CursorResizeSE
	// CursorResizeSW resizes the bottom left corner (sw-resize).
	CursorResizeSW
	// CursorZoomIn is the magnifier with a plus (zoom-in).
	CursorZoomIn
	// CursorZoomOut is the magnifier with a minus (zoom-out).
	CursorZoomOut
)

// String returns the CSS cursor keyword, such as "col-resize", or
// "Cursor(n)" for a value that is not a shape.
func (c Cursor) String() string { return backend.Cursor(c).String() }

// Valid reports whether c is one of the shapes.
func (c Cursor) Valid() bool { return backend.Cursor(c).Valid() }

// The constants are converted to the backends' by number.
var _ = [1]struct{}{}[int(CursorZoomOut)-int(backend.CursorZoomOut)]

// Frame is one frame of pixels for [Window.Present].
type Frame struct {
	// Pix holds BGRA pixels with premultiplied alpha, rows top to bottom.
	Pix []byte
	// Width and Height are in physical pixels: [Window.PixelSize].
	Width, Height int
	// Stride is the bytes from one row to the next, at least 4*Width.
	Stride int
	// Damage lists the changed rectangles, in physical pixels; none means all
	// of the frame.
	Damage []placement.Rect
}

// DMABufFrame is a GPU-rendered frame exported as dma-buf planes, for
// [Window.PresentDMABuf]. The descriptors stay owned by the caller.
type DMABufFrame struct {
	// Key names the underlying buffer: frames with the same Key, size, format
	// and modifier share one import, as the images of a swapchain do.
	Key uint64
	// Width and Height are in physical pixels.
	Width, Height int
	// Fourcc is the DRM pixel format; the 32-bit ARGB8888 and XRGB8888
	// families are presented.
	Fourcc uint32
	// Modifier is the DRM format modifier; 0 is LINEAR.
	Modifier uint64
	// Planes are the buffer's planes.
	Planes []DMAPlane
	// Ready, when not nil, is a sync_file that signals when rendering is
	// done; presenting waits for it.
	Ready *os.File
	// Release is called once the window system no longer reads the buffer.
	Release func()
}

// DMAPlane is one plane of a [DMABufFrame].
type DMAPlane struct {
	// FD is the dma-buf descriptor.
	FD *os.File
	// Offset and Stride are in bytes.
	Offset, Stride uint32
}

// DMABufFormat is a DRM pixel format with the layout modifiers a window
// imports for it; see [Window.DMABufFormats].
type DMABufFormat struct {
	// Fourcc is the DRM format code (drm_fourcc.h), such as 'XR24'.
	Fourcc uint32
	// Modifiers are DRM format modifiers, most preferred first; 0 is LINEAR.
	Modifiers []uint64
}

// InputKind is what a text field holds, which picks the on-screen keyboard.
type InputKind uint8

// The kinds of text field.
const (
	InputText InputKind = iota
	InputEmail
	InputNumber
	InputPhone
	InputURL
	InputPassword
)

// ReturnKey is the label of an on-screen keyboard's return key.
type ReturnKey uint8

// The return key labels.
const (
	ReturnKeyDefault ReturnKey = iota
	ReturnKeyDone
	ReturnKeyGo
	ReturnKeyNext
	ReturnKeySearch
	ReturnKeySend
	ReturnKeyNewline
)

// TextInput describes the field being edited, for input methods and
// on-screen keyboards.
type TextInput struct {
	// Active starts or keeps text input; false stops it.
	Active bool
	// Kind and ReturnKey are hints for on-screen keyboards; desktop systems
	// ignore them, as they do Autocorrect.
	Kind      InputKind
	ReturnKey ReturnKey
	// Autocorrect turns suggestions on.
	Autocorrect bool
	// Area is where the text is, in logical pixels of the content: the
	// candidate window goes beside it.
	Area placement.Rect
}

// Window is one window. Its methods are used from the app's goroutine.
type Window struct {
	appID                 string
	badge                 int
	progressState         ProgressState
	progress              float64
	menuService, menuPath string
	bar                   *globalBar
	fields                []AutofillField
	focusedField          int
	completed             int
	cancelled             int
	cursor                Cursor
	app                   *App
	impl                  backend.Window
	id                    event.WindowID
	role                  Role
	parent                *Window
	closed                bool

	onResize    func(event.Resize)
	placed      placedBridge // the accessibility bridge that follows the window
	activation  func(bool)   // told when the window gains or loses focus
	menu        []menu.Item  // the open context menu
	edit        *EditMenu
	acceptDrops bool
	drag        *dragdrop.Offer // the injected drag over the window
	started     *startedDrag    // the drag this window started
}

func defaultAppID() string {
	if len(os.Args) > 0 {
		return filepath.Base(os.Args[0])
	}
	return "oneplatform"
}

// ID returns the number events carry as their window.
func (w *Window) ID() event.WindowID { return w.id }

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

// Closed reports whether the window is closed.
func (w *Window) Closed() bool { return w.closed || w.impl.Snapshot().Closed }

// Close closes the window. It is safe to call twice.
func (w *Window) Close() error {
	if w.acceptDrops {
		_ = w.SetAcceptDrops(false)
	}
	w.CancelDrag()
	if w.closed {
		return nil
	}
	w.closeMenus()
	w.dropGlobalMenu()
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
func (w *Window) Scale() float64 { return float64(w.snap().Scale) }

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

// Focused reports whether the window has keyboard focus.
func (w *Window) Focused() bool { return w.snap().Focused }

// Maximized, Minimized and Fullscreen report the window's state.
func (w *Window) Maximized() bool { return w.snap().Maximized }

// Minimized reports whether the window is minimized.
func (w *Window) Minimized() bool { return w.snap().Minimized }

// Fullscreen reports whether the window is fullscreen.
func (w *Window) Fullscreen() bool { return w.snap().Fullscreen }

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
func (w *Window) Decoration() DecorationKind { return DecorationKind(w.snap().Decoration) }

// ContentInsets returns the frame around the content.
func (w *Window) ContentInsets() Insets {
	s := w.snap()
	return Insets{Left: s.InsetLeft, Top: s.InsetTop, Right: s.InsetRight, Bottom: s.InsetBottom}
}

// NativeHandle returns the native handle: see [Handle] for what its values
// mean on each platform (Wayland: protocol object ids; GPU frames go through
// [Window.PresentDMABuf]).
func (w *Window) NativeHandle() Handle {
	h := w.impl.Native()
	return Handle{Kind: BackendKind(h.Kind), Display: h.Display, Window: h.Window}
}

// PortalParent identifies the window in the form file dialogs take as their
// parent: "x11:" and the window id, "wayland:" and the xdg-foreign handle, on
// Windows "win32:" and the window handle, on macOS "cocoa:" and the window's
// layer. It is "" where the platform has none of these, and on Wayland
// until the compositor has sent the handle. It is safe from any goroutine.
func (w *Window) PortalParent() string {
	if f, ok := w.impl.(interface{ ForeignHandle() string }); ok {
		if h := f.ForeignHandle(); h != "" {
			return "wayland:" + h
		}
		return ""
	}
	switch h := w.impl.Native(); {
	case h.Window == 0:
	case h.Kind == backend.X11:
		return "x11:" + strconv.FormatUint(h.Window, 16)
	case h.Kind == backend.Win32:
		return "win32:" + strconv.FormatUint(h.Window, 16)
	case h.Kind == backend.Cocoa:
		return "cocoa:" + strconv.FormatUint(h.Window, 16)
	}
	return ""
}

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
// icon-theme name. The error matches [ErrUnsupported] where the window system
// takes neither: macOS, a browser, or a Wayland compositor without
// xdg-toplevel-icon.
func (w *Window) SetIcon(images []image.Image, name string) error {
	if w.Closed() {
		return ErrClosed
	}
	if !w.impl.SetIcon(backendIcons(images), name) {
		return ErrUnsupported
	}
	return nil
}

// Resize asks for a content size in logical pixels. The window system
// may answer with another; watch [event.Resize].
func (w *Window) Resize(width, height int) { w.impl.Resize(width, height) }

// SetResizeHandler sets a function called with each [event.Resize] of the
// window as soon as the app receives it, on the app's goroutine and inside the
// call that brought it (usually [App.Wait]); the event is queued as well. nil,
// the default, removes it.
//
// Use it to keep a window drawn while the user drags its edge. macOS resizes a
// window inside its own event loop, so Wait does not return until the drag
// ends; the handler runs for every step, and presenting from it shows the new
// content at once. The handler may call methods of the window and present, but
// must not call Wait or Poll.
func (w *Window) SetResizeHandler(fn func(event.Resize)) { w.onResize = fn }

// SetSizeLimits sets the smallest and largest content size in logical pixels,
// like [Window.Resize]; 0 means none. It replaces [WithMinSize] and
// [WithMaxSize].
func (w *Window) SetSizeLimits(minW, minH, maxW, maxH int) {
	w.impl.SetSizeLimits(minW, minH, maxW, maxH)
}

// MoveTo asks for a desktop position, or returns [ErrUnsupported] where
// programs cannot place windows (Wayland).
func (w *Window) MoveTo(x, y int) error { return w.impl.MoveTo(x, y) }

// Maximize maximizes the window. It does nothing in a browser.
func (w *Window) Maximize() { w.impl.Maximize() }

// Minimize minimizes the window.
func (w *Window) Minimize() { w.impl.Minimize() }

// Restore leaves maximized, minimized or fullscreen.
func (w *Window) Restore() { w.impl.Restore() }

// SetFullscreen enters or leaves fullscreen.
func (w *Window) SetFullscreen(on bool) { w.impl.SetFullscreen(on) }

// SetKeepAbove keeps the window above others. It returns a
// [*KeepAboveUnavailableError] where the window system has no way.
func (w *Window) SetKeepAbove(on bool) error { return wrapErr(w.impl.SetKeepAbove(on)) }

// Activate asks the window system to focus the window; token is an
// activation token from the launching program, or empty. It may return
// [*ActivationUnavailableError] where focus stealing is refused.
func (w *Window) Activate(token string) error { return wrapErr(w.impl.Activate(token)) }

// ApplyPlacement restores a saved placement, clamped to the screens.
func (w *Window) ApplyPlacement(p placement.Window) {
	w.impl.ApplyPlacement(p.ClampTo(w.app.WorkAreas()))
}

// SetCursor sets the pointer shape over the window. It applies while the
// pointer is over the window's content, again each time it enters. Setting the
// current shape again does nothing, so it is cheap to call on every pointer
// move. A value that is not one of the shapes is ignored.
func (w *Window) SetCursor(c Cursor) {
	if !c.Valid() || c == w.cursor {
		return
	}
	w.cursor = c
	w.impl.SetCursor(backend.Cursor(c))
}

// Cursor returns the shape last set.
func (w *Window) Cursor() Cursor { return w.cursor }

// CanShowCursorShapes reports whether the shape is visible. A headless window
// only records it.
func (w *Window) CanShowCursorShapes() bool { return w.app.be.Kind() != backend.Headless }

// ParseCursor returns the shape with the CSS cursor keyword name, such as
// "pointer" or "col-resize".
func ParseCursor(name string) (Cursor, bool) {
	c, ok := backend.ParseCursor(name)
	return Cursor(c), ok
}

// SetCursorHidden hides or shows the pointer over the window.
func (w *Window) SetCursorHidden(hidden bool) { w.impl.SetCursorHidden(hidden) }

// SetCursorLocked asks to lock the pointer in place and deliver
// [event.RelativeMotion] until unlocked. Like every request the window system
// may ignore, it returns nothing: [Window.CanLockCursor] says whether the
// system can do it at all, and [Window.CursorLocked] whether it has.
func (w *Window) SetCursorLocked(locked bool) { w.impl.SetCursorLocked(locked) }

// CanLockCursor reports whether the system can lock the pointer: a Wayland
// compositor without pointer constraints cannot.
func (w *Window) CanLockCursor() bool {
	if l, ok := w.impl.(backend.CursorLocker); ok {
		return l.CanLockCursor()
	}
	return true
}

// SetClickThrough lets pointer input fall through the window.
func (w *Window) SetClickThrough(on bool) error { return w.impl.SetClickThrough(on) }

// SetTextInput starts, moves or stops text input. While it is active the input
// method delivers [event.Composition] and [event.Text] and places its candidate
// window beside [TextInput.Area].
func (w *Window) SetTextInput(t TextInput) error {
	return wrapErr(w.impl.SetTextInput(backend.TextInput{Active: t.Active, Keyboard: int(t.Kind), ReturnKey: int(t.ReturnKey),
		Autocorrect: t.Autocorrect, Area: t.Area}))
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
	if f.Stride < f.Width*4 || len(f.Pix) < f.Stride*(f.Height-1)+f.Width*4 {
		return errors.New("oneplatform: frame pixels are shorter than its size")
	}
	return w.impl.Present(backend.Frame(f))
}

// FillSolid presents a frame of one colour, 0xAARRGGBB, over the whole
// window.
func (w *Window) FillSolid(argb uint32) error {
	pw, ph := w.PixelSize()
	px := make([]byte, pw*ph*4)
	for i := 0; i < len(px); i += 4 {
		px[i], px[i+1], px[i+2], px[i+3] = byte(argb), byte(argb>>8), byte(argb>>16), byte(argb>>24)
	}
	return w.Present(Frame{Pix: px, Width: pw, Height: ph})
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
	list, err := l.DMABufFormats()
	if list == nil {
		return nil, err
	}
	out := make([]DMABufFormat, len(list))
	for i, v := range list {
		out[i] = DMABufFormat(v)
	}
	return out, err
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
	return p.PresentDMABuf(backendDMABuf(f))
}

// Transparent reports whether the window blends with what is behind it.
func (w *Window) Transparent() bool { return w.snap().Transparent }

// Visible reports whether the window is on screen: not hidden and not closed.
// A minimized window counts as visible.
func (w *Window) Visible() bool { s := w.snap(); return !s.Hidden && !w.Closed() }

// CanHide reports whether [Window.Hide] works.
func (w *Window) CanHide() bool {
	_, ok := w.impl.(backend.Hider)
	return ok && w.role != Role(backend.Popup)
}

// Hide takes the window off the screen without closing it; [Window.Show]
// brings it back. Where the window cannot be hidden the error matches
// [ErrUnsupported].
func (w *Window) Hide() error { return w.setVisible(false) }

// Show puts a hidden window back. A Wayland window comes back empty and sends
// [event.Resize]: draw it again, as for a new window.
func (w *Window) Show() error { return w.setVisible(true) }

func (w *Window) setVisible(on bool) error {
	if w.Closed() {
		return ErrClosed
	}
	if !w.CanHide() {
		return ErrUnsupported
	}
	return wrapErr(w.impl.(backend.Hider).SetVisible(on))
}

// CanMinimize reports whether the system offers minimizing; where it does not,
// [Window.Minimize] does nothing.
func (w *Window) CanMinimize() bool {
	if m, ok := w.impl.(backend.Minimizable); ok {
		return m.CanMinimize()
	}
	return true
}

// Display is one monitor.
type Display struct {
	// Name is the output's name, or "Display <n>" where the system gives none.
	Name string
	// Bounds is the whole screen and WorkArea what panels and docks leave of
	// it, both in desktop pixels.
	Bounds, WorkArea placement.Rect
	// Scale is physical pixels per logical pixel.
	Scale float32
	// Primary marks the primary display.
	Primary bool
}

// Displays returns the monitors, the primary first. It is nil where the system
// does not say.
func (a *App) Displays() []Display {
	if d, ok := a.be.(backend.DisplayLister); ok {
		list := d.Displays()
		if list == nil {
			return nil
		}
		out := make([]Display, len(list))
		for i, v := range list {
			out[i] = Display(v)
		}
		return out
	}
	return nil
}

// GestureKinds is a set of touchpad gestures.
type GestureKinds uint8

// The touchpad gestures: they arrive as [event.Pinch], [event.Swipe],
// [event.Hold] and [event.SmartMagnify].
const (
	GesturePinch GestureKinds = 1 << iota
	GestureSwipe
	GestureHold
	GestureSmartMagnify
)

// The constants are converted to the backends' by number.
var _ = [1]struct{}{}[int(GestureSmartMagnify)-int(backend.GestureSmartMagnify)]

// TouchpadGestures returns the gestures the window can receive.
func (w *Window) TouchpadGestures() GestureKinds {
	if g, ok := w.impl.(backend.GestureSource); ok {
		return GestureKinds(g.Gestures())
	}
	return 0
}

// CanSetAppMenu reports whether the window can tell the desktop where its menu
// bar is served: see [Window.SetMenuBar].
func (w *Window) CanSetAppMenu() bool {
	m, ok := w.impl.(backend.AppMenuSetter)
	return ok && !w.Closed() && m.CanSetAppMenu()
}

// SetAppMenu names the D-Bus service and object path of the
// com.canonical.dbusmenu object that is the window's menu bar; two empty
// strings take it back. [Window.SetMenuBar] does this; call it only to serve a
// menu of the program's own.
func (w *Window) SetAppMenu(service, path string) error {
	if !w.CanSetAppMenu() {
		return ErrUnsupported
	}
	if (service == "") != (path == "") {
		service, path = "", ""
	}
	w.menuService, w.menuPath = service, path
	w.impl.(backend.AppMenuSetter).SetAppMenu(service, path)
	return nil
}

// AppMenu returns the address set by [Window.SetAppMenu].
func (w *Window) AppMenu() (service, path string) { return w.menuService, w.menuPath }

func backendDMABuf(f DMABufFrame) backend.DMABufFrame {
	planes := make([]backend.DMAPlane, len(f.Planes))
	for i, p := range f.Planes {
		planes[i] = backend.DMAPlane(p)
	}
	return backend.DMABufFrame{Key: f.Key, Width: f.Width, Height: f.Height, Fourcc: f.Fourcc, Modifier: f.Modifier,
		Planes: planes, Ready: f.Ready, Release: f.Release}
}
