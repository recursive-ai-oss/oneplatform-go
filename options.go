package oneplatform

import (
	"image"
	"os"
	"recursiveai.org/go/oneplatform/gamepad"

	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/placement"
)

// BackendKind names a window system.
type BackendKind uint8

// The backends a program can ask for.
const (
	// BackendAuto picks the best backend of the running system: Wayland when
	// WAYLAND_DISPLAY is usable, X11 otherwise, on Linux.
	BackendAuto BackendKind = iota
	// BackendHeadless has no screen; windows are values and input comes from
	// the [Injector].
	BackendHeadless
	// BackendWayland is a Wayland compositor.
	BackendWayland
	// BackendX11 is an X server.
	BackendX11
	// BackendWin32 is Windows.
	BackendWin32
	// BackendBrowser is a web page.
	BackendBrowser
	// BackendCocoa is macOS.
	BackendCocoa
	// BackendAndroid is an Android activity.
	BackendAndroid
	// BackendIOS is an iOS application.
	BackendIOS
)

// String returns the backend's lower-case name, such as "wayland".
func (k BackendKind) String() string { return backend.Kind(k).String() }

// The constants are converted to the backends' by number.
var _ = [1]struct{}{}[int(BackendIOS)-int(backend.IOS)]

// Option configures [New] and [Run].
type Option func(*appConfig)

type appConfig struct {
	backend       BackendKind
	displayName   string
	touchEmulates bool
	deadZones     gamepad.DeadZones
	gamepads      bool
	env           func(string) string
	accessory     bool
	queueLimit    int
	schemes       []string
	documents     bool
	headlessMenus bool
}

func defaultConfig() appConfig {
	return appConfig{env: os.Getenv, touchEmulates: true, deadZones: gamepad.DeadZones{Stick: 0.1, Trigger: 0.05}, queueLimit: 8192}
}

// WithBackend selects a backend instead of the automatic choice. Asking for a
// window system that cannot be reached is an error, never a fallback.
func WithBackend(k BackendKind) Option { return func(c *appConfig) { c.backend = k } }

// WithHeadlessMenus chooses whether windows of the headless backend act as if
// the system had context menus and a text edit menu (default false). A menu
// stays open until
// [Injector.ChooseContextMenuItem] or [Window.DismissContextMenu] (or their
// text edit forms) ends it, so a test can drive a program's menus without a
// display. Other backends ignore it.
func WithHeadlessMenus(on bool) Option { return func(c *appConfig) { c.headlessMenus = on } }

// WithDisplayName names the display to connect to: an X display such as ":1"
// or a Wayland socket name. The default is the environment's.
func WithDisplayName(name string) Option { return func(c *appConfig) { c.displayName = name } }

// WithEnv sets where the app reads the environment variables that say which
// window system to use (DISPLAY, WAYLAND_DISPLAY, XDG_RUNTIME_DIR and the
// like); the default, and nil, is [os.Getenv]. getenv returns "" for a variable
// that is not set, and is called on the app's goroutine.
func WithEnv(getenv func(string) string) Option {
	return func(c *appConfig) {
		if getenv != nil {
			c.env = getenv
		}
	}
}

// WithTouchEmulation chooses whether the first touch contact also drives the
// pointer and the left button (the default, true). Touch events are delivered
// either way.
func WithTouchEmulation(on bool) Option { return func(c *appConfig) { c.touchEmulates = on } }

// WithGamepadDevices turns on reading gamepads from the operating system
// (Linux, Windows and macOS); off by default. Their changes arrive as
// event.GamepadConnected, event.GamepadButton and the rest, and [App.Gamepads]
// has their state. Other systems ignore it; a web page's pads are read without
// it.
func WithGamepadDevices(on bool) Option { return func(c *appConfig) { c.gamepads = on } }

// WithDeadZones sets the gamepad stick and trigger dead zones; the defaults
// are 0.1 and 0.05.
func WithDeadZones(dz gamepad.DeadZones) Option {
	return func(c *appConfig) { c.deadZones = dz }
}

// WithAccessoryApp marks the program as a menu bar or tray program with no
// dock icon where the system has one (macOS); other systems ignore it.
func WithAccessoryApp(on bool) Option { return func(c *appConfig) { c.accessory = on } }

// WindowOption configures [App.NewWindow].
type WindowOption func(*windowConfig)

type windowConfig struct {
	spec   backend.WindowSpec
	over   *Overlay
	parent *Window
}

func defaultWindowConfig() windowConfig {
	return windowConfig{spec: backend.WindowSpec{Width: 1280, Height: 720, Resizable: true}}
}

// WithIcons sets the window's icon, in the sizes given, before it is first
// shown, which [Window.SetIcon] cannot do. Window systems that take no icon
// from the program ignore it.
func WithIcons(images ...image.Image) WindowOption {
	return func(c *windowConfig) { c.spec.Icons = backendIcons(images) }
}

// WithTitle sets the initial title; the default is empty.
func WithTitle(s string) WindowOption { return func(c *windowConfig) { c.spec.Title = s } }

// WithAppID sets the application identifier the window system groups windows by
// (WM_CLASS on X11, app_id on Wayland); the default is the program's name.
func WithAppID(id string) WindowOption { return func(c *windowConfig) { c.spec.AppID = id } }

// WithSize sets the initial content size in logical pixels, so the window looks
// the same size on every screen; the default is 1280 by 720. [WithPixelSize]
// asks in physical pixels instead, and the later of the two wins.
func WithSize(width, height int) WindowOption {
	return func(c *windowConfig) { c.spec.Width, c.spec.Height, c.spec.Pixels = width, height, false }
}

// WithPixelSize sets the initial content size in physical pixels, for content
// that must map onto the screen's pixels one to one, such as a video. The
// window's size in logical pixels, which [Window.Size] and the events report,
// then depends on the screen's scale. It does not change the unit of
// [WithMinSize] and [WithMaxSize], and a restored [WithPlacement], being
// logical, takes precedence.
func WithPixelSize(width, height int) WindowOption {
	return func(c *windowConfig) { c.spec.Width, c.spec.Height, c.spec.Pixels = width, height, true }
}

// WithMinSize sets the smallest content size the user can resize to, in logical
// pixels; 0 is no limit.
func WithMinSize(width, height int) WindowOption {
	return func(c *windowConfig) { c.spec.MinW, c.spec.MinH = width, height }
}

// WithMaxSize sets the largest content size the user can resize to, in logical
// pixels; 0 is no limit.
func WithMaxSize(width, height int) WindowOption {
	return func(c *windowConfig) { c.spec.MaxW, c.spec.MaxH = width, height }
}

// WithResizable chooses whether the user can resize the window (the default,
// true).
func WithResizable(on bool) WindowOption { return func(c *windowConfig) { c.spec.Resizable = on } }

// WithDecorations says who draws the window frame: [DecorationsAuto] (the
// default), [DecorationsClient] or [DecorationsNone].
func WithDecorations(d DecorationPreference) WindowOption {
	return func(c *windowConfig) { c.spec.Decorations = backend.Decorations(d) }
}

// DecorationPreference asks for a kind of window frame.
type DecorationPreference uint8

// The frame preferences.
const (
	// DecorationsAuto uses the window system's frame where it offers one.
	DecorationsAuto = DecorationPreference(backend.DecorAuto)
	// DecorationsClient draws no server frame; the program draws its own.
	DecorationsClient = DecorationPreference(backend.DecorClient)
	// DecorationsNone asks for no frame at all.
	DecorationsNone = DecorationPreference(backend.DecorNone)
)

// WithFullscreen opens the window fullscreen.
func WithFullscreen(on bool) WindowOption { return func(c *windowConfig) { c.spec.Fullscreen = on } }

// WithSoftwareSurface forces CPU presentation even where a GPU surface would be
// possible; [Window.Present] always works either way.
func WithSoftwareSurface(on bool) WindowOption {
	return func(c *windowConfig) { c.spec.SoftwareSurface = on }
}

// WithDialogParent makes the window a dialog of parent: it stays above it and closes
// with it.
func WithDialogParent(parent *Window) WindowOption {
	return func(c *windowConfig) {
		c.spec.Role = backend.Dialog
		c.spec.Parent = parent.impl
		c.parent = parent
	}
}

// WithPlacement restores a saved position, size and state
// ([Window.Placement]); a position is used only where the window system lets
// programs place windows.
func WithPlacement(p placement.Window) WindowOption {
	return func(c *windowConfig) { c.spec.Placement = &p }
}

// WithOverlay makes the window an overlay: a panel, dock or HUD placed against
// screen edges outside normal window stacking.
func WithOverlay(o Overlay) WindowOption { return func(c *windowConfig) { c.over = &o } }

// Overlay describes an overlay window.
type Overlay struct {
	// Layer is [LayerTop] (the default) or [LayerOverlay].
	Layer OverlayLayer
	// Anchors are the screen edges the overlay sticks to.
	Anchors OverlayAnchors
	// Margins from the anchored edges, logical pixels.
	MarginTop, MarginRight, MarginBottom, MarginLeft int
	// ExclusiveZone reserves that many logical pixels along the anchored edge
	// so other windows keep clear; 0 reserves none and -1 asks to be left
	// alone entirely.
	ExclusiveZone int
	// Keyboard says how the overlay takes keyboard focus.
	Keyboard OverlayKeyboard
	// ClickThrough lets pointer input fall to the windows beneath.
	ClickThrough bool
	// FallbackToToplevel opens an ordinary window where the system has no
	// overlays, instead of failing with [ErrOverlayUnavailable].
	FallbackToToplevel bool
	// Namespace names the overlay's purpose to the compositor.
	Namespace string
}

// OverlayLayer is the stacking layer of an overlay.
type OverlayLayer uint8

// The overlay layers.
const (
	// LayerTop is above normal windows, below fullscreen ones.
	LayerTop OverlayLayer = iota
	// LayerOverlay is above everything, fullscreen windows included.
	LayerOverlay
)

// OverlayAnchors is a set of screen edges.
type OverlayAnchors uint8

// The edges an overlay can anchor to; combine with |.
const (
	// AnchorTop is the top edge.
	AnchorTop OverlayAnchors = 1 << iota
	// AnchorBottom is the bottom edge.
	AnchorBottom
	// AnchorLeft is the left edge.
	AnchorLeft
	// AnchorRight is the right edge.
	AnchorRight
)

// OverlayKeyboard is how an overlay takes the keyboard.
type OverlayKeyboard uint8

// The keyboard modes of an overlay.
const (
	// OverlayKeyboardNone never takes keyboard focus.
	OverlayKeyboardNone OverlayKeyboard = iota
	// OverlayKeyboardOnDemand takes focus when clicked.
	OverlayKeyboardOnDemand
	// OverlayKeyboardExclusive takes focus and keeps it.
	OverlayKeyboardExclusive
)

// Popup describes a popup placed against a parent window with the
// xdg_positioner model: the popup's Gravity edge sits on the Anchor point of
// AnchorRect (parent content coordinates, logical pixels), moved by Offset,
// then adjusted to stay on screen.
type Popup struct {
	// Width and Height are the popup's content size, logical pixels.
	Width, Height int
	// AnchorRect is the rectangle the popup attaches to.
	AnchorRect placement.Rect
	// Anchor is the point of AnchorRect used; the zero value means the
	// default, the bottom left corner, so the popup opens below it.
	Anchor placement.Edge
	// Gravity is the direction the popup extends from the anchor point; the
	// zero value means the default, bottom right.
	Gravity placement.Edge
	// Offset moves the popup after anchoring.
	Offset placement.Point
	// Adjust says what may change when the popup would leave the screen.
	Adjust placement.Adjust
	// Grab makes the popup take input until dismissed. A click outside the
	// program's windows delivers [event.PopupDismissed]; a click in one of them
	// is the program's, which closes the popup itself if it should.
	Grab bool
	// SoftwareSurface forces CPU presentation.
	SoftwareSurface bool
}

// WithTransparent makes a window whose pixels blend with what is behind it.
// Pixels are premultiplied: colour channels already scaled by alpha. On X11 it
// needs a compositing manager and [App.NewWindow] fails without one. Pair it
// with no decorations for a window that draws its own outline.
//
// On Windows a transparent window cannot have the system's frame: with
// [DecorationsAuto] the program draws it ([Window.Decoration] says so). Pixels
// that are fully clear let the pointer through, and only [Window.Present] draws
// the window: a GPU swapchain made from its handle does not blend.
func WithTransparent(on bool) WindowOption {
	return func(c *windowConfig) { c.spec.Transparent = on }
}
