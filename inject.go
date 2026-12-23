package oneplatform

import (
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/keys"
)

// Injector posts synthetic input to an app as if the window system had
// delivered it: for tests, scripted demos and accessibility tools. Injected
// events take the same route as real ones, so [Input] and touch emulation see
// them. An Injector belongs to its [App] and is used from its goroutine.
type Injector struct {
	app  *App
	keys keys.State
	// drags is the last injected drag over each window, for DropResult.
	drags map[*Window]*injectedDrag
}

func (j *Injector) post(e event.Event) { j.app.deliver(e) }

// Reset clears the app's queued events, posted functions, held input and quit
// request, so that one process can run its program again (a test, or a host
// that restarts the app). Windows stay open.
func (j *Injector) Reset() {
	a := j.app
	clear(a.queue)
	a.queue, a.head, a.dropped = a.queue[:0], 0, 0
	a.input.reset()
	a.quit = false
	a.hasPrimary = false
	j.keys = keys.State{}
	a.postMu.Lock()
	a.posted = nil
	a.postMu.Unlock()
}

// Key presses or releases a key; the event carries the modifiers held after
// it and Repeat is set when the key was already down.
func (j *Injector) Key(win *Window, k keys.Key, down bool) {
	ke := j.keys.Key(k, down)
	j.post(event.Key{Target: tgt(win), Key: k, Modifiers: ke.Modifiers, Down: down, Repeat: ke.Repeat})
}

// KeyPress presses and releases a key.
func (j *Injector) KeyPress(win *Window, k keys.Key) { j.Key(win, k, true); j.Key(win, k, false) }

// Text posts committed text.
func (j *Injector) Text(win *Window, s string) { j.post(event.Text{Target: tgt(win), Text: s}) }

// Composition posts a pre-edit string; cursorStart and cursorEnd are UTF-16
// offsets, or -1 for no cursor.
func (j *Injector) Composition(win *Window, preedit string, cursorStart, cursorEnd int) {
	j.post(event.Composition{Target: tgt(win), Text: preedit, CursorStart: cursorStart, CursorEnd: cursorEnd})
}

// PointerMove moves the pointer to x, y in the window's content area.
func (j *Injector) PointerMove(win *Window, x, y float32) {
	j.post(event.PointerMove{Target: tgt(win), X: x, Y: y, DX: x - j.app.input.px, DY: y - j.app.input.py})
}

// PointerButton presses or releases a mouse button at the pointer.
func (j *Injector) PointerButton(win *Window, b event.Button, down bool) {
	j.post(event.PointerButton{Target: tgt(win), Button: b, Down: down, X: j.app.input.px, Y: j.app.input.py})
}

// RelativeMotion posts raw pointer motion.
func (j *Injector) RelativeMotion(win *Window, dx, dy float32) {
	j.post(event.RelativeMotion{Target: tgt(win), DX: dx, DY: dy})
}

// Wheel posts a scroll.
func (j *Injector) Wheel(win *Window, dx, dy float32) {
	j.post(event.Scroll{Target: tgt(win), DX: dx, DY: dy})
}

// TouchDown, TouchMove and TouchUp post one phase of contact id.
func (j *Injector) TouchDown(win *Window, id int, x, y float32) {
	j.touch(win, event.TouchDown, id, x, y, 1, event.PointerTouch)
}

// TouchMove posts a contact moving.
func (j *Injector) TouchMove(win *Window, id int, x, y float32) {
	j.touch(win, event.TouchMove, id, x, y, 1, event.PointerTouch)
}

// TouchUp posts a contact lifting.
func (j *Injector) TouchUp(win *Window, id int, x, y float32) {
	j.touch(win, event.TouchUp, id, x, y, 0, event.PointerTouch)
}

// TouchCancel posts a contact the system took over.
func (j *Injector) TouchCancel(win *Window, id int) {
	x, y, _ := j.app.input.Touch(id)
	j.touch(win, event.TouchCancel, id, x, y, 0, event.PointerTouch)
}

// TouchWith posts a contact phase with pressure and a pointer kind.
func (j *Injector) TouchWith(win *Window, ph event.TouchPhase, id int, x, y, pressure float32, kind event.PointerKind) {
	j.touch(win, ph, id, x, y, pressure, kind)
}

func (j *Injector) touch(win *Window, ph event.TouchPhase, id int, x, y, pressure float32, kind event.PointerKind) {
	primary := id == j.app.primaryTouch || (ph == event.TouchDown && j.app.input.TouchCount() == 0)
	j.post(event.Touch{Target: tgt(win), Phase: ph, ID: id, X: x, Y: y, Pressure: pressure, Pointer: kind, Primary: primary})
}

// CloseRequest posts a close request for the window.
func (j *Injector) CloseRequest(win *Window) { j.post(event.CloseRequested{Target: tgt(win)}) }

// Event posts any event.
func (j *Injector) Event(e event.Event) { j.post(e) }

func tgt(w *Window) event.Target {
	if w == nil {
		return event.Target{}
	}
	return event.Target{Window: w.id}
}
