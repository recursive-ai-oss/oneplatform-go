//go:build linux

package wl

import "recursiveai.org/go/oneplatform/internal/wayland"

// GestureKind is a touchpad gesture of pointer-gestures-unstable-v1.
type GestureKind uint8

// The gesture kinds.
const (
	GesturePinch GestureKind = iota
	GestureSwipe
	GestureHold
)

// GestureEvent is one step of a touchpad gesture: Phase is 0 begin, 1 update,
// 2 end, 3 cancel. DX and DY are the motion since the last event, Scale is
// relative to the start and Rotation is the degrees turned since the start.
type GestureEvent struct {
	Kind                    GestureKind
	Phase                   uint8
	Fingers                 int
	DX, DY, Scale, Rotation float64
	X, Y                    float64
}

func (GestureEvent) event() {}

const (
	phaseBegin = iota
	phaseUpdate
	phaseEnd
	phaseCancel
)

// gesture is the one in progress; a pointer has at most one of each kind.
type gesture struct {
	w        *Window
	fingers  int
	scale    float64
	rotation float64
}

// Gestures reports whether the compositor tells swipes and pinches, and holds.
func (d *Display) Gestures() (swipePinch, hold bool) {
	if d.gestures == nil {
		return false, false
	}
	return true, d.gestureVersion >= 3
}

func (s *Seat) bindGestures(p *wayland.Pointer) {
	g := s.d.gestures
	if g == nil {
		return
	}
	var live [3]gesture
	send := func(k GestureKind, phase uint8, dx, dy float64) {
		cur := &live[k]
		if cur.w == nil {
			return
		}
		x, y := s.ptrX, s.ptrY
		cur.w.emit(GestureEvent{Kind: k, Phase: phase, Fingers: cur.fingers, DX: dx, DY: dy,
			Scale: cur.scale, Rotation: cur.rotation, X: x, Y: y})
		if phase == phaseEnd || phase == phaseCancel {
			cur.w = nil
		}
	}
	begin := func(k GestureKind, surf *wayland.Surface, fingers uint32) {
		live[k] = gesture{w: s.d.windows[surf], fingers: int(min(fingers, 32)), scale: 1}
		send(k, phaseBegin, 0, 0)
	}
	end := func(k GestureKind, cancelled int32) {
		if cancelled != 0 {
			send(k, phaseCancel, 0, 0)
		} else {
			send(k, phaseEnd, 0, 0)
		}
	}
	swipe := g.GetSwipeGesture(p)
	swipe.OnBegin(func(_, _ uint32, surf *wayland.Surface, n uint32) { begin(GestureSwipe, surf, n) })
	swipe.OnUpdate(func(_ uint32, dx, dy wayland.Fixed) { send(GestureSwipe, phaseUpdate, dx.Float64(), dy.Float64()) })
	swipe.OnEnd(func(_, _ uint32, c int32) { end(GestureSwipe, c) })
	pinch := g.GetPinchGesture(p)
	pinch.OnBegin(func(_, _ uint32, surf *wayland.Surface, n uint32) { begin(GesturePinch, surf, n) })
	pinch.OnUpdate(func(_ uint32, dx, dy, scale, rot wayland.Fixed) {
		live[GesturePinch].scale = scale.Float64()
		live[GesturePinch].rotation += rot.Float64()
		send(GesturePinch, phaseUpdate, dx.Float64(), dy.Float64())
	})
	pinch.OnEnd(func(_, _ uint32, c int32) { end(GesturePinch, c) })
	if s.d.gestureVersion >= 3 {
		hold := g.GetHoldGesture(p)
		hold.OnBegin(func(_, _ uint32, surf *wayland.Surface, n uint32) { begin(GestureHold, surf, n) })
		hold.OnEnd(func(_, _ uint32, c int32) { end(GestureHold, c) })
	}
}
