package gamepad

// gameControllerReading is one reading of a GCExtendedGamepad
// (https://developer.apple.com/documentation/gamecontroller/gcextendedgamepad),
// whose elements are already those of the standard layout.
type gameControllerReading struct {
	// buttons has bit b set while Button b is held.
	buttons uint32
	// The sticks run from -1 to 1 with up and right positive, the triggers
	// from 0 to 1.
	leftX, leftY, rightX, rightY float32
	leftTrigger, rightTrigger    float32
}

// decodeGameController converts a reading to the standard layout, whose y axes
// point down where the framework's point up.
func decodeGameController(r gameControllerReading, dz DeadZones) State {
	var s State
	for b := range NumButtons {
		if r.buttons&(1<<b) != 0 {
			s = s.SetButton(b, true)
		}
	}
	s = s.SetAxis(LeftX, float64(r.leftX)).SetAxis(LeftY, -float64(r.leftY))
	s = s.SetAxis(RightX, float64(r.rightX)).SetAxis(RightY, -float64(r.rightY))
	s = s.SetAxis(LeftTrigger, float64(r.leftTrigger)).SetAxis(RightTrigger, float64(r.rightTrigger))
	return dz.Filter(s)
}
