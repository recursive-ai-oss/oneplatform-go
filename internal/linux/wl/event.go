//go:build linux

package wl

import (
	"recursiveai.org/go/oneplatform/internal/wayland"
	"recursiveai.org/go/oneplatform/keys"
)

// Output is one monitor as the compositor describes it.
type Output struct {
	proxy  *wayland.Output
	global uint32

	// X, Y, Width and Height are the output's rectangle in the compositor's
	// logical space where known (xdg-output is not used, so Width and Height
	// are the current mode in pixels).
	X, Y          int
	Width, Height int
	// Scale is the integer scale factor wl_output announces (1 until it does).
	Scale int
	// Name is the connector name when the compositor sends one.
	Name string
	// Make and Model describe the monitor.
	Make, Model string
	// RefreshMilliHz is the current mode's refresh rate in mHz.
	RefreshMilliHz int
}

func (d *Display) addOutput(g wayland.Global) error {
	p, err := wayland.Bind[wayland.Output](d.reg, g, 4)
	if err != nil {
		return err
	}
	o := &Output{proxy: p, global: g.Name, Scale: 1}
	p.OnGeometry(func(x, y, _, _ int32, _ wayland.OutputSubpixel, make, model string, _ wayland.OutputTransform) {
		o.X, o.Y, o.Make, o.Model = int(x), int(y), clip(make), clip(model)
	})
	p.OnMode(func(flags wayland.OutputMode, w, h, refresh int32) {
		if flags&wayland.OutputModeCurrent != 0 {
			o.Width, o.Height, o.RefreshMilliHz = int(w), int(h), int(refresh)
		}
	})
	p.OnScale(func(f int32) {
		if f > 0 && f <= 16 {
			o.Scale = int(f)
		}
	})
	p.OnName(func(n string) { o.Name = clip(n) })
	p.OnDone(func() {
		for _, w := range d.windows {
			w.outputsChanged()
		}
		d.notifyOutputs()
	})
	d.outputs = append(d.outputs, o)
	return nil
}

// clip bounds strings the compositor sends so a hostile one cannot hold
// large allocations.
func clip(s string) string {
	if len(s) > 256 {
		return s[:256]
	}
	return s
}

// Event is something that happened to a window. The concrete types follow.
type Event interface{ event() }

// ResizeEvent reports a new content size in logical pixels after the
// compositor configured the window (xdg_surface.configure was acknowledged).
type ResizeEvent struct{ Width, Height int }

// StateEvent reports a change of the window's compositor-controlled state.
type StateEvent struct {
	Maximized, Fullscreen, Activated, Resizing, Tiled bool
}

// CloseEvent asks the application to close the window: the title bar's
// close button, the compositor's close action, or a layer surface the
// compositor closed.
type CloseEvent struct{}

// FocusEvent reports keyboard focus entering or leaving the window.
type FocusEvent struct{ In bool }

// ScaleEvent reports the window's preferred scale (1 = 96 dpi, 1.5, 2, ...).
type ScaleEvent struct{ Scale float64 }

// FrameEvent reports that the compositor finished showing the previous frame
// and is ready for the next (the wl_surface.frame callback).
type FrameEvent struct{ Time uint32 }

// PointerEvent is a pointer enter, leave, move or relative motion. X and Y
// are logical window coordinates of the content area; DX and DY are the
// relative motion while the pointer is locked (zero otherwise).
type PointerEvent struct {
	Kind   PointerKind
	X, Y   float64
	DX, DY float64
}

// PointerKind distinguishes PointerEvent.
type PointerKind uint8

// The pointer event kinds.
const (
	PointerEnter PointerKind = iota + 1
	PointerLeave
	PointerMove
	PointerRelative
)

// ButtonEvent is a pointer button press or release. Button is the Linux
// input event code (BTN_LEFT = 0x110).
type ButtonEvent struct {
	Button uint32
	Down   bool
	X, Y   float64
}

// ScrollEvent is a scroll in wheel notches (a touchpad reports fractions);
// positive DY means the wheel moved away from the user.
type ScrollEvent struct{ DX, DY float64 }

// KeyEvent is a key press, release or auto-repeat. Code is the Linux input
// event code; Key is the layout-independent key; Text is what the key types
// under the current layout and modifiers (empty for non-printing keys).
type KeyEvent struct {
	Code   uint32
	Key    keys.Key
	Down   bool
	Repeat bool
	Mods   keys.Modifiers
	Text   string
}

// TextEvent is text committed by an input method.
type TextEvent struct{ Text string }

// CompositionEvent is the input method's in-progress text. An empty Text
// ends the composition. CursorStart and CursorEnd are byte offsets.
type CompositionEvent struct {
	Text                   string
	CursorStart, CursorEnd int
}

// TouchEvent is one touch point.
type TouchEvent struct {
	Kind TouchKind
	ID   int
	X, Y float64
}

// TouchKind distinguishes TouchEvent.
type TouchKind uint8

// The touch event kinds.
const (
	TouchDown TouchKind = iota + 1
	TouchMove
	TouchUp
	TouchCancel
)

// PopupDoneEvent reports that the compositor dismissed a popup (a click
// outside a grabbed popup, or its parent went away).
type PopupDoneEvent struct{}

// PopupConfigureEvent reports the position the compositor placed a popup at,
// relative to its parent's content origin, and its size.
type PopupConfigureEvent struct{ X, Y, Width, Height int }

func (ResizeEvent) event()         {}
func (StateEvent) event()          {}
func (CloseEvent) event()          {}
func (FocusEvent) event()          {}
func (ScaleEvent) event()          {}
func (FrameEvent) event()          {}
func (PointerEvent) event()        {}
func (ButtonEvent) event()         {}
func (ScrollEvent) event()         {}
func (KeyEvent) event()            {}
func (TextEvent) event()           {}
func (CompositionEvent) event()    {}
func (TouchEvent) event()          {}
func (PopupDoneEvent) event()      {}
func (PopupConfigureEvent) event() {}
