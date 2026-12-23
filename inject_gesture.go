package oneplatform

import "recursiveai.org/go/oneplatform/event"

// Pinch posts one phase of a touchpad pinch at the pointer's position; scale
// is relative to the start of the gesture.
func (j *Injector) Pinch(win *Window, phase event.GesturePhase, scale float32) {
	j.post(event.Pinch{Target: tgt(win), Phase: phase, Scale: scale, X: j.app.input.px, Y: j.app.input.py})
}

// SmartMagnify posts a two-finger double tap at the pointer's position.
func (j *Injector) SmartMagnify(win *Window) {
	j.post(event.SmartMagnify{Target: tgt(win), X: j.app.input.px, Y: j.app.input.py})
}
