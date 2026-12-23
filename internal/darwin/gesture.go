//go:build darwin && !ios && (amd64 || arm64)

package darwin

import (
	"math"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
	"recursiveai.org/go/oneplatform/internal/macgesture"
)

// Gestures reports what the content view is sent by a touchpad.
func (w *win) Gestures() backend.Gestures {
	return backend.GesturePinch | backend.GestureSwipe | backend.GestureSmartMagnify
}

func (w *win) pinchStream(ev ns.ID, s macgesture.Stream, delta float64) {
	x, y := w.point(ev)
	for _, step := range w.pinch.Take(s, uint(ns.Send(ev, "phase")), delta) {
		w.b.emit(event.Pinch{Target: w.target(), Phase: step.Phase, Scale: step.Scale, Rotation: step.Rotation, X: x, Y: y})
	}
}

// swipe reports the direction the fingers went. AppKit's deltas are 1 for a
// swipe to the left or upwards.
func (w *win) swipe(ev ns.ID) {
	x, y := w.point(ev)
	dx, dy := ns.Float(ev, "deltaX"), ns.Float(ev, "deltaY")
	if math.IsNaN(dx + dy) {
		return
	}
	sign := func(v float64) float32 {
		switch {
		case v > 0:
			return -1
		case v < 0:
			return 1
		}
		return 0
	}
	w.b.emit(event.Swipe{Target: w.target(), Phase: event.GestureUpdate, DX: sign(dx), DY: sign(dy), X: x, Y: y})
}

func gestureMethods() []ns.Method {
	ev := func(sel string, fn func(*win, ns.ID)) ns.Method {
		return ns.Method{Sel: sel, Types: "v@:@", Do: on(func(w *win, c *ns.Call) { fn(w, c.Int(0)) })}
	}
	return []ns.Method{
		ev("magnifyWithEvent:", func(w *win, e ns.ID) {
			w.pinchStream(e, macgesture.Magnify, ns.Float(e, "magnification"))
		}),
		ev("rotateWithEvent:", func(w *win, e ns.ID) {
			// -rotation is a float: the low half of the register.
			degrees := math.Float32frombits(uint32(math.Float64bits(ns.Float(e, "rotation"))))
			w.pinchStream(e, macgesture.Rotate, float64(degrees))
		}),
		ev("swipeWithEvent:", (*win).swipe),
		ev("smartMagnifyWithEvent:", func(w *win, e ns.ID) {
			x, y := w.point(e)
			w.b.emit(event.SmartMagnify{Target: w.target(), Phase: event.GestureUpdate, X: x, Y: y})
		}),
	}
}
