package actions

import (
	"testing"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/gamepad"
	"recursiveai.org/go/oneplatform/keys"
)

func TestFromEvent(t *testing.T) {
	cases := []struct {
		name string
		in   event.Event
		want Event
		ok   bool
	}{
		{"key", event.Key{Key: keys.KeySpace, Down: true}, KeyEvent(keys.KeySpace, true), true},
		{"button", event.PointerButton{Button: event.Right, Down: true}, MouseButtonEvent(MouseRight, true), true},
		{"scroll flips", event.Scroll{DX: 1, DY: 2}, WheelEvent(1, -2), true},
		{"touch move is down", event.Touch{Phase: event.TouchMove, ID: 3, X: 4, Y: 5}, TouchEvent(3, 4, 5, true), true},
		{"touch cancel is up", event.Touch{Phase: event.TouchCancel, ID: 3}, TouchEvent(3, 0, 0, false), true},
		{"pad button", event.GamepadButton{Pad: 1, Button: int(gamepad.East), Down: true}, PadButtonEvent(1, gamepad.East, true), true},
		{"pad axis", event.GamepadAxis{Pad: 1, Axis: int(gamepad.RightX), Value: 0.5}, PadAxisEvent(1, gamepad.RightX, 0.5), true},
		{"pad out of range", event.GamepadButton{Button: 99}, Event{}, false},
		{"axis out of range", event.GamepadAxis{Axis: -1}, Event{}, false},
		{"resize", event.Resize{}, Event{}, false},
	}
	for _, c := range cases {
		got, ok := FromEvent(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("%s: got %+v %v, want %+v %v", c.name, got, ok, c.want, c.ok)
		}
	}
}
