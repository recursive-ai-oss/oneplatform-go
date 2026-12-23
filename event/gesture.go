package event

// GesturePhase is where a touchpad gesture is in its life.
type GesturePhase uint8

// The phases of a gesture. A cancelled gesture should be undone.
const (
	GestureBegin GesturePhase = iota
	GestureUpdate
	GestureEnd
	GestureCancel
)

// Pinch is a two-finger pinch on a touchpad. Scale is the distance between
// the fingers relative to the distance when the gesture began, so it is 1 at
// GestureBegin. X and Y are the pointer's position.
type Pinch struct {
	Target
	Phase GesturePhase
	Scale float32
	X, Y  float32
	// Rotation is in degrees clockwise since the gesture began; DX and DY are
	// the movement of its centre since the last event.
	Rotation, DX, DY float32
	Fingers          int
}

// Kind returns "pinch".
func (Pinch) Kind() string { return "pinch" }

// SmartMagnify is the two-finger double tap of a Mac touchpad, which asks to
// zoom in on the content under the pointer or back out. macOS reports it, and
// oneplatform.Injector can post it.
type SmartMagnify struct {
	Target
	// The double tap is one event: macOS sends it with Phase GestureUpdate and
	// no finger count.
	Phase   GesturePhase
	Fingers int
	X, Y    float32
}

// Kind returns "smart-magnify".
func (SmartMagnify) Kind() string { return "smart-magnify" }

// Swipe is one phase of a touchpad swipe with several fingers.
type Swipe struct {
	Target
	Phase   GesturePhase
	Fingers int
	// DX and DY are the movement since the last event.
	DX, DY float32
	X, Y   float32
}

// Kind returns "swipe".
func (Swipe) Kind() string { return "swipe" }

// Hold is one phase of fingers resting on a touchpad without moving.
type Hold struct {
	Target
	Phase   GesturePhase
	Fingers int
	X, Y    float32
}

// Kind returns "hold".
func (Hold) Kind() string { return "hold" }
