package gamepad

// XInput's wButtons bit masks (XINPUT_GAMEPAD_*), from the XInput
// documentation. The undocumented guide button (0x0400) is not reported.
const (
	xDPadUp        = 0x0001
	xDPadDown      = 0x0002
	xDPadLeft      = 0x0004
	xDPadRight     = 0x0008
	xStart         = 0x0010
	xBack          = 0x0020
	xLeftThumb     = 0x0040
	xRightThumb    = 0x0080
	xLeftShoulder  = 0x0100
	xRightShoulder = 0x0200
	xA             = 0x1000
	xB             = 0x2000
	xX             = 0x4000
	xY             = 0x8000
)

var xinputButtons = [...]struct {
	mask uint16
	b    Button
}{
	{xDPadUp, DPadUp}, {xDPadDown, DPadDown}, {xDPadLeft, DPadLeft}, {xDPadRight, DPadRight},
	{xStart, Start}, {xBack, Back}, {xLeftThumb, LeftStick}, {xRightThumb, RightStick},
	{xLeftShoulder, LeftShoulder}, {xRightShoulder, RightShoulder},
	{xA, South}, {xB, East}, {xX, West}, {xY, North},
}

// Recommended XInput dead zones as fractions of full travel: the documented
// XINPUT_GAMEPAD_LEFT_THUMB_DEADZONE (7849 of 32767), the right stick's
// (8689 of 32767) and XINPUT_GAMEPAD_TRIGGER_THRESHOLD (30 of 255).
const (
	XInputLeftStickDeadZone  = 7849.0 / 32767
	XInputRightStickDeadZone = 8689.0 / 32767
	XInputTriggerDeadZone    = 30.0 / 255
)

// XInputReport is an XINPUT_GAMEPAD structure: the fields of one XInput
// reading, as the operating system returns them.
type XInputReport struct {
	// Buttons is wButtons, the XINPUT_GAMEPAD_* bit mask.
	Buttons uint16
	// LeftTrigger and RightTrigger run from 0 to 255.
	LeftTrigger, RightTrigger uint8
	// ThumbLX, ThumbLY, ThumbRX and ThumbRY run from -32768 to 32767; up and
	// right are positive.
	ThumbLX, ThumbLY, ThumbRX, ThumbRY int16
}

// DecodeXInput converts an XInput reading to the standard layout. XInput's
// y axes point up and the standard layout's point down, so they are negated.
// Sticks and triggers pass through the dead zones; the zero DeadZones filters
// nothing.
func DecodeXInput(r XInputReport, dz DeadZones) State {
	var s State
	for _, e := range xinputButtons {
		if r.Buttons&e.mask != 0 {
			s = s.SetButton(e.b, true)
		}
	}
	s = s.SetAxis(LeftX, thumb(r.ThumbLX)).SetAxis(LeftY, -thumb(r.ThumbLY))
	s = s.SetAxis(RightX, thumb(r.ThumbRX)).SetAxis(RightY, -thumb(r.ThumbRY))
	s = s.SetAxis(LeftTrigger, float64(r.LeftTrigger)/255).SetAxis(RightTrigger, float64(r.RightTrigger)/255)
	return dz.Filter(s)
}

// thumb scales a stick value to -1..1 by the positive range, so 32767 is
// exactly 1 and -32768 clamps to -1.
func thumb(v int16) float64 { return float64(v) / 32767 }
