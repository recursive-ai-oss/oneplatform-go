//go:build js && wasm

package jsbackend

import (
	"syscall/js"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/dragdrop"
)

var _ backend.DropTarget = (*window)(nil)

// pageDrag is a drag over the canvas (HTML, drag and drop). A page sees only
// the types of the data until the drop, so data fills then. Listeners and the
// app's goroutine share one thread, so nothing here needs a lock.
type pageDrag struct {
	offer *dragdrop.Offer
	data  map[string]string
}

// Answer keeps nothing: the listeners ask the offer.
func (*pageDrag) Answer(event.DragAction) {}

// Finish has nobody to tell: the browser settled the drop when its event
// returned.
func (d *pageDrag) Finish(event.DragAction) { d.data = nil }

func (d *pageDrag) Read(mime string) ([]byte, error) {
	s, ok := d.data[mime]
	if !ok {
		return nil, event.ErrDragData
	}
	return []byte(s), nil
}

// SetAcceptDrops takes drags over the canvas. The browser acts on a listener
// before the app sees its event, so an answer holds from the next move of the
// drag; browsers repeat dragover while the pointer rests.
func (w *window) SetAcceptDrops(on bool) error {
	if on && !w.dropListening {
		w.dropListening = true
		w.onActive(w.canvas, "dragenter", w.dragEnter)
		w.onActive(w.canvas, "dragover", w.dragOver)
		w.onActive(w.canvas, "dragleave", func(js.Value) { w.dragLeave() })
		w.onActive(w.canvas, "drop", w.drop)
	}
	w.acceptDrops = on
	if !on {
		w.dragged = nil
	}
	return nil
}

func (w *window) dragEnter(e js.Value) {
	dt := e.Get("dataTransfer")
	if !w.acceptDrops || !dt.Truthy() {
		return
	}
	// Cancelling makes the canvas the drag's target, so dragover comes here.
	e.Call("preventDefault")
	types := dt.Get("types")
	var formats []string
	for i := range min(types.Length(), dragdrop.MaxFormats) {
		// "Files" stands for files, whose paths a page is never told.
		if t := types.Index(i).String(); t != "Files" {
			formats = append(formats, clipText(t, 255))
		}
	}
	d := &pageDrag{}
	d.offer = dragdrop.New(d, formats, allowedActions(dt.Get("effectAllowed").String()))
	w.dragged = d
	x, y := w.pos(e)
	w.b.push(event.DragEnter{Target: w.tgt(), X: x, Y: y, Offer: d.offer})
}

func (w *window) dragOver(e js.Value) {
	d := w.dragged
	if d == nil {
		return
	}
	// Not cancelling refuses the drag.
	if a := d.offer.Accepted(); a != event.DragNone {
		e.Call("preventDefault")
		e.Get("dataTransfer").Set("dropEffect", a.String())
	}
	x, y := w.pos(e)
	w.b.push(event.DragOver{Target: w.tgt(), X: x, Y: y, Offer: d.offer})
}

func (w *window) dragLeave() {
	if d := w.dragged; d != nil {
		w.dragged = nil
		d.offer.End()
		w.b.push(event.DragLeave{Target: w.tgt(), Offer: d.offer})
	}
}

func (w *window) drop(e js.Value) {
	d := w.dragged
	if d == nil {
		return
	}
	// Otherwise the browser opens a dropped address in place of the program.
	e.Call("preventDefault")
	if d.offer.Accepted() == event.DragNone {
		w.dragLeave()
		return
	}
	w.dragged = nil
	dt := e.Get("dataTransfer")
	dt.Set("dropEffect", d.offer.Accepted().String())
	d.data = map[string]string{}
	room := MaxClipboardBytes
	for _, f := range d.offer.Formats() {
		s := dt.Call("getData", f).String()
		if len(s) > room {
			continue // too large to take whole
		}
		room -= len(s)
		if f == dragdrop.URIList {
			s = withoutFiles(s)
		}
		d.data[f] = s
	}
	d.offer.Drop()
	x, y := w.pos(e)
	w.b.push(event.Drop{Target: w.tgt(), X: x, Y: y, Offer: d.offer})
}
