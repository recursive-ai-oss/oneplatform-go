package actions

import (
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/gamepad"
)

// FromEvent converts a window or device event of package event into the
// [Event] that [Map.Observe] takes. It reports false for events that carry no
// input state (resizes, focus, text and so on), which the caller handles
// itself.
//
// A scroll flips sign: [event.Scroll] reports positive DY when the content
// should move up (the wheel turned towards the user), while an [EventWheel]
// is positive away from the user. Touch moves and downs both report the
// finger down at its new position; a cancelled contact counts as lifted.
func FromEvent(ev event.Event) (Event, bool) {
	switch e := ev.(type) {
	case event.Key:
		return KeyEvent(e.Key, e.Down), true
	case event.PointerButton:
		if e.Button > event.Forward {
			return Event{}, false
		}
		return MouseButtonEvent(MouseButton(e.Button), e.Down), true
	case event.Scroll:
		return WheelEvent(float64(e.DX), -float64(e.DY)), true
	case event.Touch:
		down := e.Phase == event.TouchDown || e.Phase == event.TouchMove
		return TouchEvent(e.ID, float64(e.X), float64(e.Y), down), true
	case event.GamepadConnected:
		return PadConnectedEvent(e.Pad), true
	case event.GamepadDisconnected:
		return PadDisconnectedEvent(e.Pad), true
	case event.GamepadButton:
		if e.Button < 0 || e.Button >= int(gamepad.NumButtons) {
			return Event{}, false
		}
		return PadButtonEvent(e.Pad, gamepad.Button(e.Button), e.Down), true
	case event.GamepadAxis:
		if e.Axis < 0 || e.Axis >= int(gamepad.NumAxes) {
			return Event{}, false
		}
		return PadAxisEvent(e.Pad, gamepad.Axis(e.Axis), float64(e.Value)), true
	}
	return Event{}, false
}
