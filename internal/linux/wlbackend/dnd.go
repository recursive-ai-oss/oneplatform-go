//go:build linux

package wlbackend

import (
	"image"
	"maps"
	"slices"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/dragdrop"
	"recursiveai.org/go/oneplatform/internal/linux/wl"
	"recursiveai.org/go/oneplatform/internal/wayland"
)

// wlDrag carries a [dragdrop.Offer] to its wl_data_offer.
type wlDrag struct {
	g        *wl.Drag
	offer    *dragdrop.Offer
	answered event.DragAction
}

// CanStartDrag implements [backend.DragAvailability].
func (w *wlWindow) CanStartDrag() bool { return w.win.CanStartDrag() }

// CanAcceptDrops implements [backend.DragAvailability].
func (w *wlWindow) CanAcceptDrops() bool { return w.win.CanAcceptDrops() }

// SetAcceptDrops implements [backend.DropTarget].
func (w *wlWindow) SetAcceptDrops(on bool) error {
	if !w.win.SetAcceptDrops(on) {
		return backend.ErrUnsupported
	}
	return nil
}

func dragActions(a wayland.DataDeviceManagerDndAction) (out event.DragAction) {
	if a&wayland.DataDeviceManagerDndActionCopy != 0 {
		out |= event.DragCopy
	}
	if a&wayland.DataDeviceManagerDndActionMove != 0 {
		out |= event.DragMove
	}
	return out
}

// Answer implements [dragdrop.Source].
func (d *wlDrag) Answer(a event.DragAction) {
	d.answered = a
	var action wayland.DataDeviceManagerDndAction
	switch a {
	case event.DragCopy:
		action = wayland.DataDeviceManagerDndActionCopy
	case event.DragMove:
		action = wayland.DataDeviceManagerDndActionMove
	}
	// Accepting names a type; the one a program is most likely to read.
	formats := d.g.Formats()
	mime := ""
	if len(formats) > 0 {
		mime = formats[0]
	}
	for _, f := range append([]string{dragdrop.URIList}, dragdrop.TextFormats...) {
		if slices.Contains(formats, f) {
			mime = f
			break
		}
	}
	d.g.Answer(action, mime)
}

// Read implements [dragdrop.Source].
func (d *wlDrag) Read(mime string) ([]byte, error) { return d.g.Read(mime, dragdrop.MaxData) }

// Finish implements [dragdrop.Source]. wl_data_offer.finish cannot name an action: the source is told the one
// negotiated. Where that is a move and the program did something else, the drop
// is not finished, so the source does not delete.
func (d *wlDrag) Finish(a event.DragAction) {
	d.g.Finish(finished(d.answered, a))
}

func finished(answered, did event.DragAction) bool {
	return did != event.DragNone && (answered != event.DragMove || did == event.DragMove)
}

func (w *wlWindow) onDrag(e wl.DragEvent) {
	t := w.target()
	x, y := float32(e.X), float32(e.Y)
	if e.Kind == wl.DragEnter {
		if old := w.drag; old != nil { // a drop the program never finished
			old.offer.Finish(event.DragNone)
		}
		d := &wlDrag{g: e.Drag}
		d.offer = dragdrop.New(d, e.Drag.Formats(), dragActions(e.Drag.Actions()))
		w.drag = d
		w.send(event.DragEnter{Target: t, X: x, Y: y, Offer: d.offer})
		return
	}
	d := w.drag
	if d == nil || d.g != e.Drag {
		return
	}
	switch e.Kind {
	case wl.DragMotion:
		d.offer.SetAllowed(dragActions(e.Drag.Actions()))
		w.send(event.DragOver{Target: t, X: x, Y: y, Offer: d.offer})
	case wl.DragLeave:
		d.offer.End()
		w.drag = nil
		w.send(event.DragLeave{Target: t, Offer: d.offer})
	case wl.DragDrop:
		d.offer.Drop()
		w.send(event.Drop{Target: t, X: x, Y: y, Offer: d.offer})
	}
}

// StartDrag implements [backend.DragStarter]. Wayland has no link action.
// SetDragPicture implements [backend.DragPicturer].
func (w *wlWindow) SetDragPicture(img *image.RGBA, hot image.Point) { w.win.SetDragPicture(img, hot) }

func (w *wlWindow) StartDrag(data map[string][]byte, allowed event.DragAction) error {
	var actions wayland.DataDeviceManagerDndAction
	if allowed&event.DragCopy != 0 {
		actions |= wayland.DataDeviceManagerDndActionCopy
	}
	if allowed&event.DragMove != 0 {
		actions |= wayland.DataDeviceManagerDndActionMove
	}
	// Text goes under the names older programs ask for too.
	if text, ok := data[backend.TextMIME]; ok {
		data = maps.Clone(data)
		data["text/plain"], data["UTF8_STRING"] = text, text
	}
	if !w.win.StartDrag(data, actions, func(a wayland.DataDeviceManagerDndAction) {
		w.send(event.DragDone{Target: w.target(), Action: dragActions(a)})
	}) {
		return backend.ErrUnsupported
	}
	return nil
}

// CancelDrag implements [backend.DragStarter].
func (w *wlWindow) CancelDrag() { w.win.CancelDrag() }
