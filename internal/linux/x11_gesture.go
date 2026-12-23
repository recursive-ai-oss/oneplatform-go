//go:build linux

package linux

import (
	"os"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/x11"
)

// Gestures implements [backend.GestureSource]: XInput 2.4 reports pinches and
// swipes (it has no hold) for top-level windows.
// ONEPLATFORM_X11_GESTURES=off turns them off.
func (w *x11Win) Gestures() backend.Gestures {
	xi := w.b.xi
	if xi == nil || xi.Major == 2 && xi.Minor < 4 || w.spec.Role == backend.Popup || os.Getenv("ONEPLATFORM_X11_GESTURES") == "off" {
		return 0
	}
	return backend.GesturePinch | backend.GestureSwipe
}

func (b *x11Backend) onXIGesture(e *x11.XIGestureEvent) {
	w := b.winFor(e.Event)
	if w == nil {
		return
	}
	b.now = e.Time
	phase := event.GestureUpdate
	switch e.Type {
	case x11.XIGesturePinchBegin, x11.XIGestureSwipeBegin:
		phase, w.rotation = event.GestureBegin, 0
	case x11.XIGesturePinchEnd, x11.XIGestureSwipeEnd:
		phase = event.GestureEnd
		if e.Cancelled {
			phase = event.GestureCancel
		}
	}
	t := event.Target{Window: w.id}
	x, y := float32(e.EventX)/w.scale, float32(e.EventY)/w.scale
	dx, dy := float32(e.DX)/w.scale, float32(e.DY)/w.scale
	if e.Type >= x11.XIGestureSwipeBegin {
		b.sink(event.Swipe{Target: t, Phase: phase, Fingers: int(e.Fingers), DX: dx, DY: dy, X: x, Y: y})
		return
	}
	w.rotation += e.DeltaAngle
	b.sink(event.Pinch{Target: t, Phase: phase, Fingers: int(e.Fingers), Scale: float32(e.Scale),
		Rotation: float32(w.rotation), DX: dx, DY: dy, X: x, Y: y})
}
