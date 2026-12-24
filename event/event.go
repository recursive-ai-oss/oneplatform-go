// Package event defines the events a window system delivers to a program:
// keys, text and input-method composition, pointer, wheel and touch input,
// focus, resizing, scale changes, moves, state changes and close requests.
//
// Coordinates are in a window's content area, in logical pixels (the window's
// physical pixels divided by its scale), with the origin at the top left.
// Every window event carries the window's ID, the same number as
// oneplatform.Window.ID. Events are plain values; a program switches on the
// concrete type.
package event

import (
	"time"

	"recursiveai.org/go/oneplatform/gamepad"
	"recursiveai.org/go/oneplatform/keys"
)

// Event is one thing that happened. The concrete types of this package
// implement it.
type Event interface {
	// Kind returns the event's name in kebab case, such as "pointer-move".
	Kind() string
	// WindowID returns the window the event is for, or 0 for an event of the
	// whole application.
	WindowID() WindowID
}

// WindowID names a window of an app: the number oneplatform.Window.ID returns,
// from 1 up and never reused. 0 is no window.
type WindowID int

// Target is embedded in every event type to carry its window.
type Target struct {
	// Window is the ID of the window the event is for; 0 for the application.
	Window WindowID
}

// WindowID returns the window the event is for.
func (t Target) WindowID() WindowID { return t.Window }

// PointerKind says what produced a pointer or touch event.
type PointerKind uint8

// The kinds of pointing device.
const (
	// PointerMouse is a mouse or touchpad.
	PointerMouse PointerKind = iota
	// PointerTouch is a finger on a touch screen.
	PointerTouch
	// PointerPen is a stylus.
	PointerPen
)

// String returns "mouse", "touch" or "pen".
func (k PointerKind) String() string {
	switch k {
	case PointerTouch:
		return "touch"
	case PointerPen:
		return "pen"
	}
	return "mouse"
}

// Button is a mouse button.
type Button uint8

// The mouse buttons.
const (
	// ButtonLeft is the primary button.
	ButtonLeft Button = iota
	// ButtonRight is the secondary button.
	ButtonRight
	// ButtonMiddle is the wheel button.
	ButtonMiddle
	// ButtonBack is the first side button.
	ButtonBack
	// ButtonForward is the second side button.
	ButtonForward
)

// String returns the button's lower-case name.
func (b Button) String() string {
	return [...]string{"left", "right", "middle", "back", "forward"}[min(b, ButtonForward)]
}

// Key is a key press or release. Modifiers are those held after the key took
// effect. Repeat is true for the auto-repeat of a held key.
type Key struct {
	Target
	Key       keys.Key
	Modifiers keys.Modifiers
	Down      bool
	Repeat    bool
	// Processed reports that an input method took the press: what it types, if
	// anything, arrives as [Composition] and [Text] events, so a program must
	// neither insert the key's own character nor act on the key. Only Windows
	// sets it, on presses (VK_PROCESSKEY); elsewhere such presses either do not
	// arrive or are followed by their Text.
	Processed bool
}

// Kind returns "key".
func (Key) Kind() string { return "key" }

// Text is committed text: what typing produced after the keyboard layout and
// any input method acted. It is what a text field should insert.
type Text struct {
	Target
	Text string
}

// Kind returns "text".
func (Text) Kind() string { return "text" }

// Composition is the input method's pre-edit string. An empty Text ends the
// composition. CursorStart and CursorEnd are UTF-16 offsets into Text, or -1
// when the input method shows no cursor. When they differ, the text between
// them is the clause the input method is converting.
type Composition struct {
	Target
	Text                   string
	CursorStart, CursorEnd int
}

// Kind returns "composition".
func (Composition) Kind() string { return "composition" }

// PointerMove is the pointer moving. DX and DY are the change since the
// previous move event of the same pointer.
type PointerMove struct {
	Target
	X, Y, DX, DY float32
	Pointer      PointerKind
	// Modifiers are the keyboard modifiers held when the event happened.
	Modifiers keys.Modifiers
	// At is when the event was received, on a monotonic clock that starts with
	// the program: compare two events to time a long press or a fling.
	At time.Duration
}

// Kind returns "pointer-move".
func (PointerMove) Kind() string { return "pointer-move" }

// PointerButton is a mouse button press or release at X, Y.
type PointerButton struct {
	Target
	Button  Button
	Down    bool
	X, Y    float32
	Pointer PointerKind // PointerTouch or PointerPen when a touch contact emulates the button
	// Modifiers are the keyboard modifiers held when the event happened.
	Modifiers keys.Modifiers
	// At is when the event was received, on a monotonic clock that starts with
	// the program: compare two events to time a long press or a fling.
	At time.Duration
}

// Kind returns "pointer-button".
func (PointerButton) Kind() string { return "pointer-button" }

// PointerInside reports the pointer entering (Inside true) or leaving the
// window's content area.
type PointerInside struct {
	Target
	Inside bool
	X, Y   float32
}

// Kind returns "pointer-inside".
func (PointerInside) Kind() string { return "pointer-inside" }

// Scroll is the wheel or a touchpad scroll, in notches for a wheel. DY is
// positive when the wheel turns away from the user (scroll up) and negative
// when it turns towards them (scroll down); DX is positive towards the right.
type Scroll struct {
	Target
	DX, DY float32
	// Modifiers are the keyboard modifiers held when the event happened.
	Modifiers keys.Modifiers
}

// Kind returns "scroll".
func (Scroll) Kind() string { return "scroll" }

// RelativeMotion is raw pointer motion while the pointer is locked
// (oneplatform.Window.SetCursorLocked).
type RelativeMotion struct {
	Target
	DX, DY float32
}

// Kind returns "relative-motion".
func (RelativeMotion) Kind() string { return "relative-motion" }

// TouchPhase is the stage of a touch contact.
type TouchPhase uint8

// The phases of a touch contact.
const (
	// TouchDown is a new contact.
	TouchDown TouchPhase = iota
	// TouchMove is a contact moving.
	TouchMove
	// TouchUp is a contact lifting.
	TouchUp
	// TouchCancel is a contact the system took over.
	TouchCancel
)

// String returns "down", "move", "up" or "cancel".
func (p TouchPhase) String() string {
	return [...]string{"down", "move", "up", "cancel"}[min(p, TouchCancel)]
}

// Touch is one phase of one touch contact. Pressure is 0 to 1, or 0 where the
// device reports none. Primary is true for the first contact, which a window
// may also report as a mouse.
type Touch struct {
	Target
	Phase    TouchPhase
	ID       int
	X, Y     float32
	Pressure float32
	Pointer  PointerKind
	// Modifiers are the keyboard modifiers held when the event happened.
	Modifiers keys.Modifiers
	Primary   bool
	// At is when the event was received, on a monotonic clock that starts with
	// the program: compare two events to time a long press or a fling.
	At time.Duration
}

// Kind returns "touch".
func (Touch) Kind() string { return "touch" }

// Resize is the window's content area changing size, in logical pixels.
type Resize struct {
	Target
	Width, Height int
}

// Kind returns "resize".
func (Resize) Kind() string { return "resize" }

// Move is the window's position on the desktop changing, in physical pixels of
// the desktop. Wayland compositors never report one.
type Move struct {
	Target
	X, Y int
}

// Kind returns "move".
func (Move) Kind() string { return "move" }

// ScaleChanged is the window's scale (physical pixels per logical pixel)
// changing, for instance after it moved to another screen.
type ScaleChanged struct {
	Target
	Scale float32
}

// Kind returns "scale-changed".
func (ScaleChanged) Kind() string { return "scale-changed" }

// Focus is the window gaining or losing keyboard focus.
type Focus struct {
	Target
	Focused bool
}

// Kind returns "focus".
func (Focus) Kind() string { return "focus" }

// StateChanged is the window being maximized, minimized, made fullscreen or
// restored.
type StateChanged struct {
	Target
	Maximized, Minimized, Fullscreen bool
}

// Kind returns "state-changed".
func (StateChanged) Kind() string { return "state-changed" }

// CloseRequested is the user or the window system asking the window to close.
// The window stays open until the program calls Close.
type CloseRequested struct{ Target }

// Kind returns "close-requested".
func (CloseRequested) Kind() string { return "close-requested" }

// PopupDismissed is a popup being dismissed by the window system, for example
// by a click outside it. The window is already closed.
type PopupDismissed struct{ Target }

// Kind returns "popup-dismissed".
func (PopupDismissed) Kind() string { return "popup-dismissed" }

// InsetsChanged is the window's safe area or on-screen keyboard changing.
// Values are logical pixels.
type InsetsChanged struct {
	Target
	Left, Top, Right, Bottom int
}

// Kind returns "insets-changed".
func (InsetsChanged) Kind() string { return "insets-changed" }

// KeyboardChanged is the on-screen keyboard showing (Height > 0) or hiding.
type KeyboardChanged struct {
	Target
	Height int
}

// Kind returns "keyboard-changed".
func (KeyboardChanged) Kind() string { return "keyboard-changed" }

// QuitRequested is the system asking the whole application to quit.
type QuitRequested struct{ Target }

// Kind returns "quit-requested".
func (QuitRequested) Kind() string { return "quit-requested" }

// SurfaceLost is the window's drawing surface going away (a mobile or browser
// host); SurfaceCreated is its return.
type SurfaceLost struct{ Target }

// Kind returns "surface-lost".
func (SurfaceLost) Kind() string { return "surface-lost" }

// SurfaceCreated is the window's drawing surface coming back.
type SurfaceCreated struct{ Target }

// Kind returns "surface-created".
func (SurfaceCreated) Kind() string { return "surface-created" }

// BackRequested is the system back gesture or button.
type BackRequested struct{ Target }

// Kind returns "back-requested".
func (BackRequested) Kind() string { return "back-requested" }

// Lifecycle is the application moving between running and paused (mobile).
type Lifecycle struct {
	Target
	State LifecycleState
}

// LifecycleState is the stage of an application's life on a mobile system.
type LifecycleState uint8

// The lifecycle states.
const (
	// Resumed is the running, visible state.
	Resumed LifecycleState = iota
	// Paused is the background state.
	Paused
	// LowMemory is the system asking programs to release memory.
	LowMemory
	// SessionEnding is the user logging out or the machine shutting down: save
	// state now, there is only what time the system allows.
	SessionEnding
)

// Kind returns "lifecycle".
func (Lifecycle) Kind() string { return "lifecycle" }

// GamepadConnected is a gamepad appearing; Name is its reported name.
type GamepadConnected struct {
	Target
	Pad  gamepad.PadID
	Name string
}

// Kind returns "gamepad-connected".
func (GamepadConnected) Kind() string { return "gamepad-connected" }

// GamepadDisconnected is a gamepad going away.
type GamepadDisconnected struct {
	Target
	Pad gamepad.PadID
}

// Kind returns "gamepad-disconnected".
func (GamepadDisconnected) Kind() string { return "gamepad-disconnected" }

// GamepadButton is a button of the standard layout changing on the gamepad Pad.
type GamepadButton struct {
	Target
	Pad    gamepad.PadID
	Button gamepad.Button
	Down   bool
}

// Kind returns "gamepad-button-down" or "gamepad-button-up".
func (e GamepadButton) Kind() string {
	if e.Down {
		return "gamepad-button-down"
	}
	return "gamepad-button-up"
}

// GamepadAxis is an axis of the standard layout moving on the gamepad Pad.
// Value is -1 to 1 (0 to 1 for triggers) after dead zones.
type GamepadAxis struct {
	Target
	Pad   gamepad.PadID
	Axis  gamepad.Axis
	Value float32
}

// Kind returns "gamepad-axis".
func (GamepadAxis) Kind() string { return "gamepad-axis" }

// MenuChosen is a pick from the window's menu bar, by click, mnemonic or
// shortcut.
type MenuChosen struct {
	Target
	// ID is the chosen item's.
	ID string
}

// Kind returns "menu-chosen".
func (MenuChosen) Kind() string { return "menu-chosen" }

// MenuHostChanged reports, on Linux, that a program showing global menus has
// started, stopped or been replaced, once the program has asked about or set a
// menu bar. Menu bars have been withdrawn: set them again.
type MenuHostChanged struct {
	Target
	// Available is true when there is such a program now.
	Available bool
}

// Kind returns "menu-host-changed".
func (MenuHostChanged) Kind() string { return "menu-host-changed" }
