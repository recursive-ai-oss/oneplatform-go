// Package gamepad reads controllers and presents each in one standard layout.
// [NewManager] finds a system's pads and follows their state: Linux's
// /dev/input, XInput on Windows and the GameController framework on macOS.
//
// The rest is pure data and builds everywhere: mapping strings in the
// SDL_GameControllerDB text format become [Mapping]s, a [Database] finds the
// one for a device, and XInput and evdev reports decode into a [State], with
// the change events a program reacts to.
package gamepad

import (
	"fmt"
	"math"
)

// Button is a button of the standard layout.
type Button uint8

// The standard layout's buttons. South, East, West and North are the face
// buttons by position (A, B, X, Y on an Xbox pad).
const (
	South Button = iota
	East
	West
	North
	LeftShoulder
	RightShoulder
	Back
	Start
	Guide
	LeftStick
	RightStick
	DPadUp
	DPadDown
	DPadLeft
	DPadRight
	Misc1
	Touchpad
	Paddle1
	Paddle2
	Paddle3
	Paddle4
	// NumButtons is the number of standard buttons.
	NumButtons
)

var buttonNames = [NumButtons]string{"South", "East", "West", "North", "LeftShoulder", "RightShoulder", "Back", "Start",
	"Guide", "LeftStick", "RightStick", "DPadUp", "DPadDown", "DPadLeft", "DPadRight", "Misc1", "Touchpad",
	"Paddle1", "Paddle2", "Paddle3", "Paddle4"}

// String returns the button's name: "South", "DPadUp".
func (b Button) String() string {
	if b < NumButtons {
		return buttonNames[b]
	}
	return fmt.Sprintf("Button(%d)", uint8(b))
}

// ParseButton reads a button by its String name.
func ParseButton(s string) (Button, error) {
	for i, n := range buttonNames {
		if n == s {
			return Button(i), nil
		}
	}
	return 0, fmt.Errorf("gamepad: unknown button %q", s)
}

// Axis is an axis of the standard layout. The sticks run from -1 to 1 with
// down and right positive; the triggers run from 0 (released) to 1.
type Axis uint8

// The standard layout's axes.
const (
	LeftX Axis = iota
	LeftY
	RightX
	RightY
	LeftTrigger
	RightTrigger
	// NumAxes is the number of standard axes.
	NumAxes
)

var axisNames = [NumAxes]string{"LeftX", "LeftY", "RightX", "RightY", "LeftTrigger", "RightTrigger"}

// String returns the axis's name: "LeftX", "RightTrigger".
func (a Axis) String() string {
	if a < NumAxes {
		return axisNames[a]
	}
	return fmt.Sprintf("Axis(%d)", uint8(a))
}

// ParseAxis reads an axis by its String name.
func ParseAxis(s string) (Axis, error) {
	for i, n := range axisNames {
		if n == s {
			return Axis(i), nil
		}
	}
	return 0, fmt.Errorf("gamepad: unknown axis %q", s)
}

// IsTrigger reports whether the axis is a trigger (0 to 1) rather than a
// stick axis (-1 to 1).
func (a Axis) IsTrigger() bool { return a == LeftTrigger || a == RightTrigger }

// State is a pad's buttons and axes on the standard layout. The zero value
// is a pad at rest. States are plain values: copy and compare freely.
type State struct {
	buttons uint32
	axes    [NumAxes]float64
}

// Down reports whether the button is held.
func (s State) Down(b Button) bool { return b < NumButtons && s.buttons&(1<<b) != 0 }

// Axis returns the axis value: -1 to 1 for a stick, 0 to 1 for a trigger.
func (s State) Axis(a Axis) float64 {
	if a < NumAxes {
		return s.axes[a]
	}
	return 0
}

// SetButton returns the state with button b held or released.
func (s State) SetButton(b Button, down bool) State {
	if b >= NumButtons {
		return s
	}
	if down {
		s.buttons |= 1 << b
	} else {
		s.buttons &^= 1 << b
	}
	return s
}

// SetAxis returns the state with axis a set to v, clamped to the axis's
// range. NaN counts as 0 and negative zero as zero.
func (s State) SetAxis(a Axis, v float64) State {
	if a >= NumAxes {
		return s
	}
	lo := -1.0
	if a.IsTrigger() {
		lo = 0
	}
	if v != v {
		v = 0
	}
	s.axes[a] = max(lo, min(1, v)) + 0 // + 0 turns -0 into 0
	return s
}

// EventKind says what changed.
type EventKind uint8

// The kinds of Event.
const (
	// Connected means a pad appeared.
	Connected EventKind = iota + 1
	// Disconnected means a pad went away.
	Disconnected
	// ButtonDown means a button went from released to held.
	ButtonDown
	// ButtonUp means a button went from held to released.
	ButtonUp
	// AxisMoved means an axis changed value.
	AxisMoved
)

// String names the kind: "button_down".
func (k EventKind) String() string {
	switch k {
	case Connected:
		return "connected"
	case Disconnected:
		return "disconnected"
	case ButtonDown:
		return "button_down"
	case ButtonUp:
		return "button_up"
	case AxisMoved:
		return "axis_moved"
	}
	return fmt.Sprintf("EventKind(%d)", uint8(k))
}

// Event is one change of a pad. Pad is set by Pads; Diff leaves it zero.
type Event struct {
	// Kind says what changed.
	Kind EventKind
	// Pad is the pad's ID in the Pads that made the event.
	Pad PadID
	// Button is set for ButtonDown and ButtonUp.
	Button Button
	// Axis and Value are set for AxisMoved.
	Axis  Axis
	Value float64
}

// Diff returns the events that turn old into next: buttons in ascending
// order, then axes in ascending order.
func Diff(old, next State) []Event {
	var ev []Event
	for b := Button(0); b < NumButtons; b++ {
		if o, n := old.Down(b), next.Down(b); o != n {
			k := ButtonUp
			if n {
				k = ButtonDown
			}
			ev = append(ev, Event{Kind: k, Button: b})
		}
	}
	for a := Axis(0); a < NumAxes; a++ {
		if old.axes[a] != next.axes[a] {
			ev = append(ev, Event{Kind: AxisMoved, Axis: a, Value: next.axes[a]})
		}
	}
	return ev
}

// DeadZones sets how much of the travel counts as rest. Both are fractions of
// full travel from 0 up to (not including) 1; the zero value filters nothing.
type DeadZones struct {
	// Stick is the radius of the circular dead zone of each stick, measured on
	// the stick's magnitude: inside it the stick reads zero, outside the
	// remaining travel is rescaled to the full range along the stick's direction.
	Stick float64
	// Trigger is the threshold a trigger must exceed to register; above it
	// the remaining travel is rescaled to 0 to 1.
	Trigger float64
}

// Filter applies the dead zones to a state's sticks and triggers. Buttons are
// untouched.
func (d DeadZones) Filter(s State) State {
	if z := clampZone(d.Stick); z > 0 {
		s = filterStick(s, LeftX, LeftY, z)
		s = filterStick(s, RightX, RightY, z)
	}
	if z := clampZone(d.Trigger); z > 0 {
		for _, a := range [...]Axis{LeftTrigger, RightTrigger} {
			v := s.axes[a]
			if v > z {
				s.axes[a] = (v - z) / (1 - z)
			} else {
				s.axes[a] = 0
			}
		}
	}
	return s
}

func clampZone(z float64) float64 {
	if z != z || z < 0 {
		return 0
	}
	return min(z, 0.999999)
}

func filterStick(s State, ax, ay Axis, z float64) State {
	x, y := s.axes[ax], s.axes[ay]
	mag := math.Hypot(x, y)
	if mag <= z {
		s.axes[ax], s.axes[ay] = 0, 0
		return s
	}
	m := min(mag, 1)
	k := (m - z) / (1 - z) / mag
	s.axes[ax], s.axes[ay] = x*k, y*k
	return s
}
