package actions

import (
	"math"
	"recursiveai.org/go/oneplatform/event"

	"recursiveai.org/go/oneplatform/gamepad"
	"recursiveai.org/go/oneplatform/keys"
)

// EventKind says what an [Event] reports.
type EventKind uint8

// The kinds of input event the map takes.
const (
	// EventKey is a key going down or up.
	EventKey EventKind = iota + 1
	// EventMouseButton is a mouse button going down or up.
	EventMouseButton
	// EventWheel is a wheel turn.
	EventWheel
	// EventTouch is a finger going down or up, or moving.
	EventTouch
	// EventPadConnected is a gamepad appearing.
	EventPadConnected
	// EventPadDisconnected is a gamepad going away.
	EventPadDisconnected
	// EventPadButton is a gamepad button going down or up.
	EventPadButton
	// EventPadAxis is a gamepad axis moving.
	EventPadAxis
)

// Event is one input event for [Map.Observe]. Build one with the constructors
// below; the host converts its window and device events into these.
type Event struct {
	// Kind selects the fields that matter.
	Kind EventKind
	// Down is the new state of a key, button or finger.
	Down bool
	// Key is the key of an EventKey.
	Key keys.Key
	// Mouse is the button of an EventMouseButton.
	Mouse event.Button
	// DX and DY are the notches of an EventWheel, positive away from the user
	// (up and right).
	DX, DY float64
	// Touch identifies the finger of an EventTouch; X and Y are its position
	// in the window, in logical pixels.
	Touch int
	X, Y  float64
	// Pad identifies the gamepad of the pad events.
	Pad gamepad.PadID
	// Button is the button of an EventPadButton, Axis and Value the axis and
	// position of an EventPadAxis.
	Button gamepad.Button
	Axis   gamepad.Axis
	Value  float64
}

// KeyEvent reports a key going down or up.
func KeyEvent(k keys.Key, down bool) Event { return Event{Kind: EventKey, Key: k, Down: down} }

// MouseButtonEvent reports a mouse button going down or up.
func MouseButtonEvent(b event.Button, down bool) Event {
	return Event{Kind: EventMouseButton, Mouse: b, Down: down}
}

// WheelEvent reports a wheel turn in notches, positive up and right.
func WheelEvent(dx, dy float64) Event { return Event{Kind: EventWheel, DX: dx, DY: dy} }

// TouchEvent reports a finger at (x, y) in the window, in logical pixels, going
// down (down is true) or up.
func TouchEvent(id int, x, y float64, down bool) Event {
	return Event{Kind: EventTouch, Touch: id, X: x, Y: y, Down: down}
}

// PadConnectedEvent reports gamepad pad appearing.
func PadConnectedEvent(pad gamepad.PadID) Event { return Event{Kind: EventPadConnected, Pad: pad} }

// PadDisconnectedEvent reports gamepad pad going away.
func PadDisconnectedEvent(pad gamepad.PadID) Event {
	return Event{Kind: EventPadDisconnected, Pad: pad}
}

// PadButtonEvent reports a gamepad button going down or up.
func PadButtonEvent(pad gamepad.PadID, b gamepad.Button, down bool) Event {
	return Event{Kind: EventPadButton, Pad: pad, Button: b, Down: down}
}

// PadAxisEvent reports a gamepad axis moving to v (sticks -1 to 1, down and
// right positive; triggers 0 to 1).
func PadAxisEvent(pad gamepad.PadID, a gamepad.Axis, v float64) Event {
	return Event{Kind: EventPadAxis, Pad: pad, Axis: a, Value: v}
}

type touchPoint struct{ x, y float64 }

// padDev is one connected gamepad's state plus the buttons pressed since the
// last frame.
type padDev struct {
	state gamepad.State
	latch uint32
}

// devices is the input state the map tracks from observed events.
type devices struct {
	captured bool

	keyDown, keyLatch [256]bool
	mouseDown         [numMouseButtons]bool
	mouseLatch        [numMouseButtons]bool
	pads              map[gamepad.PadID]*padDev
	touches           map[int]touchPoint
	wheelPending      [2]float64 // summed since the last Update: y, x
	wheel             [2]float64 // the frame being computed
}

func (d *devices) init() {
	d.pads = map[gamepad.PadID]*padDev{}
	d.touches = map[int]touchPoint{}
}

// maxDevices bounds the pads and fingers tracked, so a stream of unique ids
// cannot grow the map without limit.
const maxDevices = 64

// Observe takes one input event in: it tracks key, button, pad and touch
// state, latches presses shorter than a frame, sums wheel notches and feeds a
// pending rebinding capture. It reports true when a pending capture swallowed
// the event, so nothing else should handle it.
func (m *Map) Observe(e Event) bool {
	swallowed := false
	if m.rebind != nil {
		swallowed = m.captureRebind(e)
		if swallowed {
			m.track(e, false)
			return true
		}
	}
	m.track(e, true)
	return swallowed
}

// track updates device state from an event; latch says whether a press counts
// toward "pressed since the last frame".
func (m *Map) track(e Event, latch bool) {
	d := &m.dev
	switch e.Kind {
	case EventKey:
		k := int(e.Key)
		if k <= 0 || k >= len(d.keyDown) {
			return
		}
		if e.Down && !d.keyDown[k] && latch && !d.captured {
			d.keyLatch[k] = true
		}
		d.keyDown[k] = e.Down
	case EventMouseButton:
		if e.Mouse >= numMouseButtons {
			return
		}
		if e.Down && !d.mouseDown[e.Mouse] && latch {
			d.mouseLatch[e.Mouse] = true
		}
		d.mouseDown[e.Mouse] = e.Down
	case EventWheel:
		if latch {
			d.wheelPending[0] += finite(e.DY)
			d.wheelPending[1] += finite(e.DX)
		}
	case EventTouch:
		if e.Down {
			if _, ok := d.touches[e.Touch]; !ok && len(d.touches) >= maxDevices {
				return
			}
			d.touches[e.Touch] = touchPoint{finite(e.X), finite(e.Y)}
		} else {
			delete(d.touches, e.Touch)
		}
	case EventPadConnected:
		if _, ok := d.pads[e.Pad]; !ok && len(d.pads) < maxDevices {
			d.pads[e.Pad] = &padDev{}
		}
	case EventPadDisconnected:
		delete(d.pads, e.Pad)
	case EventPadButton:
		p := d.pads[e.Pad]
		if p == nil || e.Button >= gamepad.NumButtons {
			return
		}
		if e.Down && !p.state.Down(e.Button) && latch {
			p.latch |= 1 << e.Button
		}
		p.state = p.state.SetButton(e.Button, e.Down)
	case EventPadAxis:
		if p := d.pads[e.Pad]; p != nil && e.Axis < gamepad.NumAxes {
			p.state = p.state.SetAxis(e.Axis, finite(e.Value))
		}
	}
}

func finite(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}
