package gamepad

import (
	"math"
	"testing"
)

func TestDecodeGameController(t *testing.T) {
	for b := range NumButtons {
		if s := decodeGameController(gameControllerReading{buttons: 1 << b}, DeadZones{}); s != (State{}).SetButton(b, true) {
			t.Errorf("%s: %+v", b, s)
		}
	}
	r := gameControllerReading{leftX: 0.5, leftY: 1, rightX: -1, rightY: -0.25, leftTrigger: 0.75, rightTrigger: 2}
	s := decodeGameController(r, DeadZones{})
	for a, want := range [NumAxes]float64{0.5, -1, -1, 0.25, 0.75, 1} {
		if got := s.Axis(Axis(a)); got != want {
			t.Errorf("%s = %v, want %v", Axis(a), got, want)
		}
	}
	nan := float32(math.NaN())
	s = decodeGameController(gameControllerReading{leftX: 0.1, leftTrigger: 0.1, rightY: nan}, DeadZones{Stick: 0.2, Trigger: 0.2})
	if s != (State{}) {
		t.Errorf("inside the dead zones: %+v", s)
	}
}
