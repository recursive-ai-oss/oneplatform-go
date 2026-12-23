// Package backend is the seam between the portable window API in package
// oneplatform and one platform's window system. A backend registers a Factory
// for its Kind from an init function; package oneplatform chooses among the
// registered backends.
//
// Threading: a Backend and its Windows are used from one goroutine, the one
// that pumps events. Only Wake may be called from another goroutine.
package backend

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"strconv"
	"sync"
	"time"

	"recursiveai.org/go/oneplatform/appearance"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/menu"
	"recursiveai.org/go/oneplatform/placement"
)

// Kind names a backend.
type Kind uint8

// The backends.
const (
	// Auto asks for the best backend of the running system.
	Auto Kind = iota
	// Headless has no windows on any screen; windows are values only.
	Headless
	// Wayland is a Wayland compositor.
	Wayland
	// X11 is an X server.
	X11
	// Win32 is Windows.
	Win32
	// Browser is a web page, from js/wasm.
	Browser
	// Cocoa is macOS.
	Cocoa
	// Android is an Android activity.
	Android
	// IOS is an iOS application.
	IOS
)

// String returns the backend's lower-case name.
func (k Kind) String() string {
	names := [...]string{"auto", "headless", "wayland", "x11", "win32", "browser", "cocoa", "android", "ios"}
	if int(k) < len(names) {
		return names[k]
	}
	return fmt.Sprintf("kind(%d)", uint8(k))
}

// Config is what a backend gets when it starts.
type Config struct {
	// DisplayName is the display or socket to connect to; empty uses the
	// environment (DISPLAY, WAYLAND_DISPLAY).
	DisplayName string
	// Getenv reads the environment; it is os.Getenv unless the program
	// overrode variables with oneplatform.WithEnv.
	Getenv func(string) string
	// Accessory makes the program an accessory application: no Dock icon or
	// menu bar of its own. Only macOS has the notion.
	Accessory bool
	// Sink receives every event, on the goroutine that pumps.
	Sink func(event.Event)
	// StickDeadZone and TriggerDeadZone are the gamepad dead zones, 0 to 1,
	// from the app's options. Backends that read gamepads from the window
	// system apply them; a backend with no dead zone of its own default (the
	// browser uses none) takes them as given.
	StickDeadZone, TriggerDeadZone float32
	// HeadlessMenus gives headless windows the menus of the desktop and
	// phone systems.
	HeadlessMenus bool
}

// Factory starts a backend.
type Factory func(Config) (Backend, error)

var (
	mu        sync.Mutex
	factories = map[Kind]Factory{}
)

// Register installs a backend factory; platform packages call it from init.
func Register(k Kind, f Factory) {
	mu.Lock()
	defer mu.Unlock()
	factories[k] = f
}

// Lookup returns the factory registered for k.
func Lookup(k Kind) (Factory, bool) {
	mu.Lock()
	defer mu.Unlock()
	f, ok := factories[k]
	return f, ok
}

// Backend is one window system connection.
type Backend interface {
	// Kind reports which backend this is.
	Kind() Kind
	// Pump waits up to timeout for window-system activity, delivers the events
	// to the sink, and returns. A negative timeout polls without waiting;
	// zero waits until something happens or Wake is called. It returns early
	// when ctx is done (with ctx.Err()) or Wake is called.
	Pump(ctx context.Context, timeout time.Duration) error
	// Wake makes a Pump in progress return, or the next Pump return at once.
	// It is safe from any goroutine.
	Wake()
	// NewWindow creates and shows a window.
	NewWindow(spec WindowSpec) (Window, error)
	// WorkAreas returns each screen's usable area in desktop pixels.
	WorkAreas() []placement.Rect
	// Clipboard returns the clipboard, or nil when the backend has none.
	Clipboard() Clipboard
	// Close releases the connection; its windows are closed.
	Close() error
}

// Role is what a window is for.
type Role uint8

// The window roles.
const (
	// Toplevel is an ordinary window.
	Toplevel Role = iota
	// Dialog is a window belonging to a parent.
	Dialog
	// Overlay is a layer or dock window outside the normal stacking.
	Overlay
	// Popup is a transient window placed against a parent.
	Popup
)

// Decorations says who draws the window frame.
type Decorations uint8

// The decoration preferences.
const (
	// DecorAuto uses the window system's frame where it offers one.
	DecorAuto Decorations = iota
	// DecorClient draws no server frame; the program draws its own.
	DecorClient
	// DecorNone asks for no frame at all.
	DecorNone
)

// DecorationKind is the frame a window actually has.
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

// OverlaySpec places an overlay window.
type OverlaySpec struct {
	// Layer is 0 for a layer below fullscreen windows (top), 1 above them.
	Layer int
	// Anchors is a bit set: 1 top, 2 bottom, 4 left, 8 right.
	Anchors int
	// MarginTop, MarginRight, MarginBottom and MarginLeft are in logical pixels.
	MarginTop, MarginRight, MarginBottom, MarginLeft int
	// ExclusiveZone reserves screen space for the overlay; -1 leaves other
	// windows alone and 0 lets others move it.
	ExclusiveZone int
	// Keyboard is 0 for none, 1 on demand, 2 exclusive.
	Keyboard int
	// ClickThrough lets pointer input fall to the window below.
	ClickThrough bool
	// Fallback asks for an ordinary window where overlays are unavailable.
	Fallback bool
	// Namespace names the overlay's purpose.
	Namespace string
}

// PopupSpec places a popup against its parent with the xdg_positioner model.
type PopupSpec struct {
	Anchor placement.Rect
	// Edge fields use the placement package's meaning.
	AnchorEdge, Gravity placement.Edge
	Offset              placement.Point
	Adjust              placement.Adjust
	// Grab makes the popup take the pointer and keyboard until dismissed.
	Grab bool
}

// WindowSpec is everything NewWindow needs.
// Display is one monitor.
type Display struct {
	// Name is the connector's name, or "Display <n>" where the system gives
	// none.
	Name string
	// Bounds is the display's rectangle on the desktop and Work the part of it
	// that panels and docks leave free.
	Bounds, WorkArea placement.Rect
	// Scale is physical pixels per logical pixel.
	Scale   float32
	Primary bool
}

// NameDisplays numbers each display the system left without a name: "Display
// <n>", counting from 1 in the list's order.
func NameDisplays(ds []Display) {
	for i := range ds {
		if ds[i].Name == "" {
			ds[i].Name = "Display " + strconv.Itoa(i+1)
		}
	}
}

// DisplayLister is a backend that knows the monitors.
type DisplayLister interface{ Displays() []Display }

// MenuLooper is a backend whose system menus hold the event loop; it calls fn,
// on the loop's thread, while one does.
type MenuLooper interface{ SetMenuLoopHandler(fn func()) }

// Hider is a window that can be taken off the screen without closing it.
type Hider interface{ SetVisible(visible bool) error }

// Gestures is a set of touchpad gesture kinds.
type Gestures uint8

// The gesture kinds.
const (
	GesturePinch Gestures = 1 << iota
	GestureSwipe
	GestureHold
	GestureSmartMagnify
)

// GestureSource is a window that says which gestures it receives.
type GestureSource interface{ Gestures() Gestures }

// AppMenuSetter is a window that can tell the desktop where its menu bar is
// served.
type AppMenuSetter interface {
	CanSetAppMenu() bool
	SetAppMenu(service, path string)
}

// Minimizable is a window whose system may not offer minimizing.
type Minimizable interface{ CanMinimize() bool }

// CursorLocker is implemented by windows whose system may be unable to lock
// the pointer.
type CursorLocker interface{ CanLockCursor() bool }

type WindowSpec struct {
	// Transparent blends the window's pixels, premultiplied, with what is behind it.
	Transparent bool
	// ID is the number the program knows the window by; events carry it.
	ID    event.WindowID
	Role  Role
	Title string
	// AppID is the application identifier: WM_CLASS on X11, app_id on Wayland.
	AppID string
	// Width and Height are the requested content size: logical pixels, or
	// physical ones when Pixels is true.
	Width, Height int
	Pixels        bool
	// The content size limits in logical pixels, 0 for none.
	MinW, MinH      int
	MaxW, MaxH      int
	Resizable       bool
	Decorations     Decorations
	Fullscreen      bool
	SoftwareSurface bool
	Overlay         *OverlaySpec
	Popup           *PopupSpec
	Parent          Window
	Placement       *placement.Window
	WantServerFrame bool
	// Icons are the window's icon from its first moment on screen.
	Icons []Icon
}

// Icon is one window icon image, RGBA, 4 bytes per pixel, row-major.
type Icon struct {
	Width, Height int
	RGBA          []byte
}

// Cursor is a pointer shape.
type Cursor uint8

// The cursor shapes.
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

var cursorNames = [...]string{"default", "text", "pointer", "crosshair", "move", "wait", "not-allowed", "ew-resize", "ns-resize", "nesw-resize", "nwse-resize", "context-menu", "help", "progress", "cell", "vertical-text", "alias", "copy", "no-drop", "grab", "grabbing", "all-scroll", "col-resize", "row-resize", "n-resize", "e-resize", "s-resize", "w-resize", "ne-resize", "nw-resize", "se-resize", "sw-resize", "zoom-in", "zoom-out"}

// String returns the shape's CSS cursor keyword, such as "col-resize".
func (c Cursor) String() string {
	if c.Valid() {
		return cursorNames[c]
	}
	return "Cursor(" + strconv.Itoa(int(c)) + ")"
}

// Valid reports whether c is one of the shapes.
func (c Cursor) Valid() bool { return int(c) < len(cursorNames) }

// ParseCursor returns the shape with the CSS cursor keyword name.
func ParseCursor(name string) (Cursor, bool) {
	for i, n := range cursorNames {
		if n == name {
			return Cursor(i), true
		}
	}
	return CursorDefault, false
}

// TextInput describes the field the program is editing.
type TextInput struct {
	Active bool
	// Keyboard, ReturnKey and Autocorrect are hints for on-screen keyboards.
	// Keyboard is 0 text, 1 email, 2 number, 3 phone, 4 url, 5 password.
	// ReturnKey is 0 default, 1 done, 2 go, 3 next, 4 search, 5 send,
	// 6 newline. Unknown values act as 0.
	Keyboard, ReturnKey int
	Autocorrect         bool
	// Area is the caret or field rectangle in content logical pixels; input
	// methods place their candidate window beside it.
	Area placement.Rect
}

// Frame is one frame of pixels to present.
type Frame struct {
	// Pix is BGRA with premultiplied alpha as little-endian 32-bit
	// words, Stride bytes per row.
	Pix           []byte
	Width, Height int
	Stride        int
	// Damage lists the changed rectangles in pixels; nil means all of it.
	Damage []placement.Rect
}

// Handle is a window's native identity, the surface seam a GPU library takes.
// Display and Window are the platform's raw values: an X11 Display connection
// descriptor and window ID, or a wl_display and wl_surface pointer.
type Handle struct {
	Kind    Kind
	Display uintptr
	Window  uint64
}

// State is a snapshot of a window's properties.
type State struct {
	Transparent, Hidden              bool
	Title                            string
	X, Y                             int
	Width, Height                    int // content size in logical pixels
	Scale                            float32
	DensityDPI                       float32
	Focused                          bool
	Maximized, Minimized, Fullscreen bool
	KeepAbove                        bool
	// FellBack is true for an overlay that became an ordinary toplevel
	// because the window system has no overlay surface and the window asked
	// for the fallback.
	FellBack                   bool
	CanKeepAbove               bool
	CanPlace                   bool
	CanPresentPixels           bool
	ClickThrough               bool
	CursorHidden, CursorLocked bool
	TextInputActive            bool
	Decoration                 DecorationKind
	// Insets is the frame around the content in logical pixels.
	InsetLeft, InsetTop, InsetRight, InsetBottom int
	Closed                                       bool
	// PositionInParent is the popup's place in its parent.
	PosInParentX, PosInParentY int
}

// Window is one window of a backend.
type Window interface {
	// Close destroys the window. It is safe to call twice.
	Close() error
	// Snapshot returns the window's current properties.
	Snapshot() State
	// Native returns the native handle.
	Native() Handle

	// SetTitle sets the title.
	SetTitle(title string)
	// SetIcon sets the window icon; false when the window system has none.
	SetIcon(icons []Icon, name string) bool
	// Resize asks for a content size in logical pixels.
	Resize(w, h int)
	// SetSizeLimits sets the minimum and maximum content size in logical
	// pixels; zero is none.
	SetSizeLimits(minW, minH, maxW, maxH int)
	// MoveTo asks for a desktop position in pixels; ErrUnsupported where
	// programs cannot place windows.
	MoveTo(x, y int) error
	// Maximize, Minimize, Restore and SetFullscreen change the window state.
	Maximize()
	Minimize()
	Restore()
	SetFullscreen(on bool)
	// SetKeepAbove keeps the window above others; *KeepAboveUnavailableError
	// when the window system gives no route.
	SetKeepAbove(on bool) error
	// Activate asks for focus; *ActivationUnavailableError when it cannot.
	Activate(token string) error
	// SetCursor sets the pointer shape; SetCursorHidden hides it;
	// SetCursorLocked confines it and reports relative motion.
	SetCursor(c Cursor)
	SetCursorHidden(hidden bool)
	SetCursorLocked(locked bool)
	// SetClickThrough lets pointer input fall through an overlay.
	SetClickThrough(on bool) error
	// SetTextInput starts, moves or stops text input and the input method.
	SetTextInput(ti TextInput) error
	// ApplyPlacement restores a saved position, size and state.
	ApplyPlacement(p placement.Window)
	// StartMove and StartResize begin an interactive drag from the press that
	// is currently down; edge is a bit set (1 top, 2 bottom, 4 left, 8 right).
	StartMove()
	StartResize(edge int)
	// ShowWindowMenu shows the window system's window menu at x, y.
	ShowWindowMenu(x, y int)
	// Present draws a frame of pixels.
	Present(f Frame) error
	// PresentWouldBlock reports whether a Present now would wait for the
	// window system (the previous frame is still in use); strict also counts
	// a frame not yet displayed.
	PresentWouldBlock(strict bool) bool
}

// Clipboard is the system clipboard and the primary selection.
type Clipboard interface {
	// Supports reports whether the selection exists (0 clipboard, 1 primary).
	Supports(sel int) bool
	// SetText takes ownership of the selection with text; false when it cannot.
	SetText(sel int, text string) bool
	// GetText returns the selection's text, empty when none.
	GetText(sel int) (string, error)
	// Offered lists the MIME types the selection's owner offers.
	Offered(sel int) ([]string, error)
}

// Errors a backend returns.
var (
	// ErrUnsupported means the window system cannot do the operation.
	ErrUnsupported = sentinel("oneplatform: not supported by this window system")
	// ErrClosed means the window or application is closed.
	ErrClosed = sentinel("oneplatform: closed")
	// ErrNoDisplay means no window system could be reached.
	ErrNoDisplay = sentinel("oneplatform: no display available")
	// ErrDragInProgress means a drag the program started has not ended.
	ErrDragInProgress = sentinel("oneplatform: a drag is already running")
)

// ErrBackendUnavailable means the backend asked for is not built for this
// operating system.
var ErrBackendUnavailable error = backendUnavailable{}

type backendUnavailable struct{}

func (backendUnavailable) Error() string {
	return "oneplatform: backend not available on this system"
}

func (backendUnavailable) Is(target error) bool {
	return target == errors.ErrUnsupported || target == ErrPlatform
}

// sentinel is an error value that also matches ErrPlatform, and
// errors.ErrUnsupported when it is ErrUnsupported.
type sentinel string

func (s sentinel) Error() string { return string(s) }

// Is reports that every sentinel is a platform error.
func (s sentinel) Is(target error) bool {
	return target == ErrPlatform || s == ErrUnsupported && target == errors.ErrUnsupported
}

// ErrPlatform is matched (errors.Is) by every error that reports a window
// system condition: the typed errors below and the application errors of
// package oneplatform.
var ErrPlatform = errors.New("oneplatform: platform error")

// KeepAboveUnavailableError says the window system offers no route for
// keep-above; Requirement names what would provide one.
type KeepAboveUnavailableError struct{ Message, Requirement string }

func (e *KeepAboveUnavailableError) Error() string { return e.Message }

// Unwrap returns ErrPlatform and errors.ErrUnsupported.
func (e *KeepAboveUnavailableError) Unwrap() []error {
	return []error{ErrPlatform, errors.ErrUnsupported}
}

// OverlayUnavailableError says overlay windows are not offered and no
// fallback was asked for.
type OverlayUnavailableError struct{ Message string }

func (e *OverlayUnavailableError) Error() string { return e.Message }

// Unwrap returns ErrPlatform and errors.ErrUnsupported.
func (e *OverlayUnavailableError) Unwrap() []error {
	return []error{ErrPlatform, errors.ErrUnsupported}
}

// ActivationUnavailableError says the window system refused to focus a window.
type ActivationUnavailableError struct{ Message, Requirement string }

func (e *ActivationUnavailableError) Error() string { return e.Message }

// Unwrap returns ErrPlatform and errors.ErrUnsupported.
func (e *ActivationUnavailableError) Unwrap() []error {
	return []error{ErrPlatform, errors.ErrUnsupported}
}

// MobileCapabilityError says a mobile host lacks something the program needs:
// Capability names it and Expected what the host must provide.
type MobileCapabilityError struct{ Capability, Expected string }

func (e *MobileCapabilityError) Error() string {
	return "mobile capability unavailable: " + e.Capability + " (expected " + e.Expected + ")"
}

// Unwrap returns ErrPlatform and errors.ErrUnsupported.
func (e *MobileCapabilityError) Unwrap() []error { return []error{ErrPlatform, errors.ErrUnsupported} }

// TextInputUnavailableError says on-screen text input is not available; it is
// a MobileCapabilityError.
type TextInputUnavailableError struct{ Capability, Expected string }

func (e *TextInputUnavailableError) Error() string {
	return "text input unavailable: " + e.Capability + " (expected " + e.Expected + ")"
}

// Unwrap returns the equivalent MobileCapabilityError.
func (e *TextInputUnavailableError) Unwrap() error {
	return &MobileCapabilityError{Capability: e.Capability, Expected: e.Expected}
}

// DMAPlane is one plane of a dma-buf frame.
type DMAPlane struct {
	// FD is the dma-buf descriptor; the caller keeps ownership.
	FD *os.File
	// Offset and Stride are in bytes.
	Offset, Stride uint32
}

// DMABufFrame is a GPU-rendered frame exported as dma-buf planes.
type DMABufFrame struct {
	// Key identifies the underlying buffer: frames with the same Key, size,
	// format and modifier share one server-side import.
	Key           uint64
	Width, Height int
	// Fourcc is the DRM pixel format; only the 32-bit ARGB8888 and
	// XRGB8888 families are presented.
	Fourcc   uint32
	Modifier uint64
	Planes   []DMAPlane
	// Ready, when not nil, is a sync_file descriptor that signals when the
	// GPU has finished rendering; Present waits for it. Ownership stays with
	// the caller.
	Ready *os.File
	// Release is called once the window system no longer reads the buffer.
	Release func()
}

// ContextMenuer is implemented by backends whose system draws popup menus.
type ContextMenuer interface {
	ContextMenuSupported() bool
	// ShowContextMenu opens a validated menu at a window point without
	// waiting for it, and later sends one event.ContextMenuClosed.
	ShowContextMenu(items []menu.Item, x, y float32) error
	// EndContextMenu closes the menu as if id was chosen; empty dismisses.
	EndContextMenu(id string)
}

// EditMenuer is implemented by backends with a floating text edit menu.
type EditMenuer interface {
	EditMenuSupported() bool
	ShowEditMenu(anchor image.Rectangle) error
	HideEditMenu()
}

// WindowMenuer is implemented by backends whose ShowWindowMenu can open one.
type WindowMenuer interface{ WindowMenuSupported() bool }

// MenuBarSetter is implemented by backends whose windows can carry a native
// menu bar.
type MenuBarSetter interface {
	// SetMenuBar replaces the window's menu bar; no menus removes it. fire is
	// called with the item ID when the user chooses an item or presses its
	// shortcut, on the window system's own thread. It returns ErrUnsupported
	// for a window whose frame the program draws.
	SetMenuBar(menus []menu.Menu, fire func(id string)) error
}

// MenuBarReader is implemented by backends that can read back a window's menu
// bar and choose from it.
type MenuBarReader interface {
	// MenuBar returns the menus as set; nil when the window has no bar.
	MenuBar() []menu.Menu
	// ChooseMenuBarItem runs the enabled item at path, a menu's title then a
	// label per level, as a click would, and reports whether there is one.
	ChooseMenuBarItem(path []string) bool
}

// DMABufPresenter is implemented by backends that can show dma-buf frames.
type DMABufPresenter interface {
	// CanPresentDMABuf reports whether PresentDMABuf can work on this window.
	CanPresentDMABuf() bool
	// PresentDMABuf shows the frame without copying it through the CPU.
	PresentDMABuf(f DMABufFrame) error
}

// DMABufFormat is a DRM pixel format with the layout modifiers a window
// system imports for it.
type DMABufFormat struct {
	// Fourcc is the DRM format code (drm_fourcc.h), for example 'XR24' for
	// XRGB8888.
	Fourcc uint32
	// Modifiers are DRM format modifiers, most preferred first. 0 is LINEAR.
	Modifiers []uint64
}

// ErrDMABufUnsupported means the session cannot import dma-bufs at all: no
// zwp_linux_dmabuf_v1 on Wayland, no DRI3 1.2 on X11, or a backend without
// GPU presentation. It matches ErrUnsupported, errors.ErrUnsupported and ErrPlatform too.
var ErrDMABufUnsupported error = dmabufUnsupported{}

type dmabufUnsupported struct{}

func (dmabufUnsupported) Error() string { return "oneplatform: dma-buf import not supported" }

func (dmabufUnsupported) Is(target error) bool {
	return target == ErrUnsupported || target == errors.ErrUnsupported || target == ErrPlatform
}

// DMABufFormatLister is implemented by backends that can say which dma-buf
// formats a window imports.
type DMABufFormatLister interface {
	// DMABufFormats returns the importable formats, or ErrDMABufUnsupported.
	DMABufFormats() ([]DMABufFormat, error)
}

// ProgressState is how progress shows on the taskbar or Dock.
type ProgressState uint8

// Progress states.
const (
	ProgressNone ProgressState = iota
	ProgressIndeterminate
	ProgressNormal
	ProgressError
	ProgressPaused
)

// AppearanceWatcher is implemented by backends that read how the user set up
// the system themselves.
type AppearanceWatcher interface {
	// WatchAppearance returns the settings as they are and where they come
	// from, and calls changed, on a thread of the backend, when they differ.
	// changed must not block.
	WatchAppearance(changed func(appearance.Settings)) (now appearance.Settings, source string)
}

// TaskbarSetter is implemented by backends whose windows can show a badge and
// progress on the application's icon. Arguments are already in range.
type TaskbarSetter interface {
	SetBadgeCount(n int) error
	SetProgress(state ProgressState, value float64) error
}

// DropTarget is a [Window] that can receive drags from other programs.
type DropTarget interface {
	// SetAcceptDrops turns receiving on or off; off is the initial state.
	SetAcceptDrops(on bool) error
}

// DragAvailability is a [DragStarter] and [DropTarget] on a system that may
// lack drag and drop all the same.
type DragAvailability interface {
	CanStartDrag() bool
	CanAcceptDrops() bool
}

// DragPicturer is a [DragStarter] that shows a picture under the pointer.
type DragPicturer interface {
	// SetDragPicture sets the picture of the next StartDrag, nil for none. The
	// image is at the origin in physical pixels; hot is the point of it under
	// the pointer.
	SetDragPicture(img *image.RGBA, hot image.Point)
}

// DragStarter is a [Window] that can start a drag other programs can take. The
// drag ends with one event.DragDone through the sink.
type DragStarter interface {
	// StartDrag offers data, keyed by MIME type, while a button is held.
	StartDrag(data map[string][]byte, allowed event.DragAction) error
	// CancelDrag ends the drag this window started, if it is still running.
	CancelDrag()
}
