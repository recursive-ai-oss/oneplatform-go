package oneplatform

import (
	"maps"
	"slices"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/dragdrop"
)

type injectedDrag struct {
	data map[string][]byte
	// finished is the action the program ended the drop with, if it has.
	finished *event.DragAction
}

func (*injectedDrag) Answer(event.DragAction)     {}
func (d *injectedDrag) Finish(a event.DragAction) { d.finished = &a }
func (d *injectedDrag) Read(mime string) ([]byte, error) {
	return slices.Clone(d.data[mime]), nil
}

// DragEnter starts a drag over a window, offering data. It reports false, and
// posts nothing, when the window does not take drops or the data cannot be
// dragged. The events that follow are the ones a drag from another program
// posts.
func (j *Injector) DragEnter(win *Window, data DragData, allowed event.DragAction, x, y float32) bool {
	if win == nil || !win.acceptDrops {
		return false
	}
	d, err := data.formats()
	if err != nil {
		return false
	}
	formats := slices.Sorted(maps.Keys(d))
	win.endDrag()
	src := &injectedDrag{data: d}
	if j.drags == nil {
		j.drags = map[*Window]*injectedDrag{}
	}
	j.drags[win] = src
	win.drag = dragdrop.New(src, formats, allowed)
	j.post(event.DragEnter{Target: tgt(win), X: x, Y: y, Offer: win.drag})
	return true
}

// DragOver moves the drag started by DragEnter.
func (j *Injector) DragOver(win *Window, x, y float32) bool {
	if win == nil || win.drag == nil {
		return false
	}
	j.post(event.DragOver{Target: tgt(win), X: x, Y: y, Offer: win.drag})
	return true
}

// DragLeave takes the drag out of the window.
func (j *Injector) DragLeave(win *Window) bool {
	if win == nil || win.drag == nil {
		return false
	}
	o := win.drag
	win.endDrag()
	j.post(event.DragLeave{Target: tgt(win), Offer: o})
	return true
}

// Drop lets go of the drag over the window, whether or not it was accepted, so
// a test can drop without answering first.
func (j *Injector) Drop(win *Window, x, y float32) bool {
	if win == nil || win.drag == nil {
		return false
	}
	o := win.drag
	win.drag = nil
	o.Drop()
	j.post(event.Drop{Target: tgt(win), X: x, Y: y, Offer: o})
	return true
}

func (w *Window) endDrag() {
	if w.drag != nil {
		w.drag.End()
		w.drag = nil
	}
}

// DropResult returns the action the program passed to
// [event.DragOffer.Finish] for the last drag injected over the window, which
// is what its source would be told. It reports false until then.
func (j *Injector) DropResult(win *Window) (event.DragAction, bool) {
	if d := j.drags[win]; d != nil && d.finished != nil {
		return *d.finished, true
	}
	return event.DragNone, false
}

// StartedDrag returns the data, by MIME type, and the allowed actions of the
// drag the window started with [Window.StartDrag] and that has not ended.
func (j *Injector) StartedDrag(win *Window) (data map[string][]byte, allowed event.DragAction, ok bool) {
	if win == nil || win.started == nil {
		return nil, 0, false
	}
	return maps.Clone(win.started.data), win.started.allowed, true
}

// CompleteDrag ends the window's drag as if a target took it with that action,
// or the user cancelled, for DragNone. It reports false when no drag is
// running, and on a real window system, which ends its own drags.
func (j *Injector) CompleteDrag(win *Window, a event.DragAction) bool {
	if win == nil || win.started == nil || win.app.be.Kind() != backend.Headless {
		return false
	}
	j.post(event.DragDone{Target: tgt(win), Action: a & win.started.allowed})
	return true
}
