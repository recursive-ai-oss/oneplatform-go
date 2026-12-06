package oneplatform

import (
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/placement"
)

// BackendKind names a window system.
type BackendKind = backend.Kind

// The backends a program can ask for.
const (
	// BackendAuto picks the best backend of the running system: Wayland when
	// WAYLAND_DISPLAY is usable, X11 otherwise, on Linux.
	BackendAuto = backend.Auto
	// BackendHeadless has no screen; windows are values and input comes from
	// the [Injector].
	BackendHeadless = backend.Headless
	// BackendWayland is a Wayland compositor.
	BackendWayland = backend.Wayland
	// BackendX11 is an X server.
	BackendX11 = backend.X11
	// BackendWin32 is Windows.
	BackendWin32 = backend.Win32
	// BackendBrowser is a web page.
	BackendBrowser = backend.Browser
	// BackendCocoa is macOS.
	BackendCocoa = backend.Cocoa
)

// Option configures [New] and [Run].
type Option func(*appConfig)

type appConfig struct {
	backend           BackendKind
	displayName       string
	serverDecorations bool
	touchEmulates     bool
	stickDeadZone     float32
	triggerDeadZone   float32
	gamepads          bool
	devices           func(wake func()) (DeviceSource, error)
	accessory         bool
	queueLimit        int
}

func defaultConfig() appConfig {
	return appConfig{serverDecorations: true, touchEmulates: true, stickDeadZone: 0.1, triggerDeadZone: 0.05, queueLimit: 8192}
}

// WithBackend selects a backend instead of the automatic choice. Asking for a
// window system that cannot be reached is an error, never a fallback.
func WithBackend(k BackendKind) Option { return func(c *appConfig) { c.backend = k } }

// WithDisplayName names the display to connect to: an X display such as ":1"
// or a Wayland socket name. The default is the environment's.
func WithDisplayName(name string) Option { return func(c *appConfig) { c.displayName = name } }

// WithServerDecorations chooses whether windows get frames from the window
// system (the default, true) or are left to draw their own.
func WithServerDecorations(on bool) Option { return func(c *appConfig) { c.serverDecorations = on } }

// WithTouchEmulation chooses whether the first touch contact also drives the
// pointer and the left button (the default, true). Touch events are delivered
// either way.
func WithTouchEmulation(on bool) Option { return func(c *appConfig) { c.touchEmulates = on } }

// DeviceSource feeds events from outside the window system, such as gamepads
// read from device files, into an [App]. Events delivers them already
// converted to window events; the App drains it in [App.Pump]. Close stops
// the source and is called by [App.Close].
type DeviceSource interface {
	Events() <-chan event.Event
	Close() error
}

// WithDeviceSource adds a source of device events. open runs inside [New] and
// gets a wake function the source calls from any goroutine after it queues an
// event, so a [App.Pump] in progress returns and drains it. The source is
// reachable through [App.DeviceSource]. When [WithGamepadDevices] is on, the
// gamepad package supplies a source this way.
func WithDeviceSource(open func(wake func()) (DeviceSource, error)) Option {
	return func(c *appConfig) { c.devices = open }
}

// WithGamepadDevices turns on reading gamepads from the operating system; off
// by default.
func WithGamepadDevices(on bool) Option { return func(c *appConfig) { c.gamepads = on } }

// WithDeadZones sets the gamepad stick and trigger dead zones, 0 to 1; the
// defaults are 0.1 and 0.05.
func WithDeadZones(stick, trigger float32) Option {
	return func(c *appConfig) { c.stickDeadZone, c.triggerDeadZone = stick, trigger }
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
	return windowConfig{spec: backend.WindowSpec{Width: 1280, Height: 720, Resizable: true, Logical: false}}
}

// Title sets the initial title; the default is empty.
func Title(s string) WindowOption { return func(c *windowConfig) { c.spec.Title = s } }

// AppID sets the application identifier the window system groups windows by
// (WM_CLASS on X11, app_id on Wayland); the default is the program's name.
func AppID(id string) WindowOption { return func(c *windowConfig) { c.spec.AppID = id } }

// Size sets the initial content size, 1280 by 720 by default. Pixels are
// physical unless [LogicalSize] is given.
func Size(width, height int) WindowOption {
	return func(c *windowConfig) { c.spec.Width, c.spec.Height = width, height }
}

// LogicalSize makes the size of [Size] logical pixels, so the window is the
// same apparent size on every screen.
func LogicalSize() WindowOption { return func(c *windowConfig) { c.spec.Logical = true } }

// MinSize sets the smallest content size the user can resize to.
func MinSize(width, height int) WindowOption {
	return func(c *windowConfig) { c.spec.MinW, c.spec.MinH = width, height }
}

// MaxSize sets the largest content size the user can resize to.
func MaxSize(width, height int) WindowOption {
	return func(c *windowConfig) { c.spec.MaxW, c.spec.MaxH = width, height }
}

// Fixed makes the window not resizable by the user.
func Fixed() WindowOption { return func(c *windowConfig) { c.spec.Resizable = false } }

// Decorations says who draws the window frame: [DecorationsAuto] (the
// default), [DecorationsClient] or [DecorationsNone].
func Decorations(d DecorationPreference) WindowOption {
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

// Fullscreen opens the window fullscreen.
func Fullscreen() WindowOption { return func(c *windowConfig) { c.spec.Fullscreen = true } }

// SoftwareSurface forces CPU presentation even where a GPU surface would be
// possible; [Window.Present] always works either way.
func SoftwareSurface() WindowOption { return func(c *windowConfig) { c.spec.SoftwareSurface = true } }

// DialogOf makes the window a dialog of parent: it stays above it and closes
// with it.
func DialogOf(parent *Window) WindowOption {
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

// AsOverlay makes the window an overlay: a panel, dock or HUD placed against
// screen edges outside normal window stacking.
func AsOverlay(o Overlay) WindowOption { return func(c *windowConfig) { c.over = &o } }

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
	// KeyboardNone never takes keyboard focus.
	KeyboardNone OverlayKeyboard = iota
	// KeyboardOnDemand takes focus when clicked.
	KeyboardOnDemand
	// KeyboardExclusive takes focus and keeps it.
	KeyboardExclusive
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
	// Grab makes the popup take input until dismissed; a click outside it
	// delivers [event.PopupDismissed].
	Grab bool
	// SoftwareSurface forces CPU presentation.
	SoftwareSurface bool
}
