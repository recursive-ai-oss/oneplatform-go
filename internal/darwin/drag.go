//go:build darwin && !ios && (amd64 || arm64)

package darwin

// Drag and drop with other programs: the content view is the
// NSDraggingDestination and the NSDraggingSource. A drag has a pasteboard of
// its own; the clipboard is not touched.

import (
	"bytes"
	"image"
	"image/png"
	"slices"
	"strings"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/dragdrop"
	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

const (
	typeURL  = "public.url"
	typeHTML = "public.html"

	// NSDragOperation bits.
	opNone    = 0
	opCopy    = 1
	opLink    = 2
	opGeneric = 4
	opMove    = 16
)

func operations(a event.DragAction) (op uintptr) {
	if a&event.DragCopy != 0 {
		op |= opCopy
	}
	if a&event.DragMove != 0 {
		op |= opMove
	}
	if a&event.DragLink != 0 {
		op |= opLink
	}
	return op
}

func actions(op uintptr) (a event.DragAction) {
	if op&(opCopy|opGeneric) != 0 {
		a |= event.DragCopy
	}
	if op&opMove != 0 {
		a |= event.DragMove
	}
	if op&opLink != 0 {
		a |= event.DragLink
	}
	return a
}

// drop is the drag over a window.
type drop struct {
	offer  *dragdrop.Offer
	answer event.DragAction
	data   map[string][]byte // read at the drop
	x, y   float32

	did      event.DragAction // what the program passed to Finish
	finished bool
}

// Answer implements [dragdrop.Source].
func (d *drop) Answer(a event.DragAction) { d.answer = a }

// Read implements [dragdrop.Source].
func (d *drop) Read(mime string) ([]byte, error) {
	if b, ok := d.data[mime]; ok {
		return slices.Clone(b), nil
	}
	return nil, event.ErrDragData
}

// Finish implements [dragdrop.Source].
func (d *drop) Finish(a event.DragAction) { d.did, d.finished = a, true }

// sourceDrag is the drag a window started. AppKit runs one at a time.
type sourceDrag struct {
	w         *win
	data      map[string][]byte
	allowed   event.DragAction
	cancelled bool
}

// Main thread only.
var (
	takesDrops = map[*win]bool{}
	drops      = map[*win]*drop{}
	dragging   *sourceDrag
)

// SetAcceptDrops implements [backend.DropTarget].
func (w *win) SetAcceptDrops(on bool) error {
	if !ns.IsMainThread() || w.closed {
		return backend.ErrClosed
	}
	ns.Pool(func() {
		if !on {
			ns.Send(w.view, "unregisterDraggedTypes")
			delete(takesDrops, w)
			delete(drops, w)
			return
		}
		var types []ns.ID
		for _, t := range []string{typeFileURL, typeURL, typeText, typeHTML} {
			types = append(types, ns.String(t))
		}
		ns.Send(w.view, "registerForDraggedTypes:", ns.Array(types...))
		takesDrops[w] = true
	})
	return nil
}

// dragFormats are the media types on a drag's pasteboard.
func dragFormats(pb ns.ID) []string {
	var out []string
	add := func(m string) {
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	for _, t := range types(pb) {
		switch t {
		case typeFileURL, typeURL:
			add(dragdrop.URIList)
		case typeText:
			add(backend.TextMIME)
		case typeHTML:
			add(dragdrop.HTML)
		}
	}
	return out
}

// readDrag copies what the pasteboard offers, within the clipboard's bounds.
func readDrag(pb ns.ID) map[string][]byte {
	out := map[string][]byte{}
	items := ns.Send(pb, "pasteboardItems")
	var list strings.Builder
	total := 0
	text := func(item ns.ID, t string, limit int) string {
		s, err := ns.GoString(ns.Send(item, "stringForType:", ns.String(t)), limit)
		if err != nil || total+len(s) > maxClipData {
			return ""
		}
		total += len(s)
		return s
	}
	for i, n := uintptr(0), min(ns.Send(items, "count"), maxClipItems); i < n; i++ {
		item := ns.Send(items, "objectAtIndex:", i)
		u := text(item, typeFileURL, maxClipURL)
		if u == "" {
			u = text(item, typeURL, maxClipURL)
		} else if path, err := ns.GoString(ns.Send(ns.Send(ns.Send(ns.Class("NSURL"), "URLWithString:", ns.String(u)), "filePathURL"), "absoluteString"), maxClipURL); err == nil && path != "" {
			// A file reference URL names no path; this one does.
			u = path
		}
		if u != "" {
			list.WriteString(u + "\r\n")
		}
		if _, ok := out[backend.TextMIME]; !ok {
			if s := text(item, typeText, maxClipData); s != "" {
				out[backend.TextMIME] = []byte(s)
			}
		}
		if _, ok := out[dragdrop.HTML]; !ok {
			if s := text(item, typeHTML, maxClipData); s != "" {
				out[dragdrop.HTML] = []byte(s)
			}
		}
	}
	if list.Len() > 0 {
		out[dragdrop.URIList] = []byte(list.String())
	}
	return out
}

// position is the drag's place in the content, from its window coordinates.
func (w *win) dragPosition(info ns.ID) (x, y float32) {
	p := ns.PointPoint(w.view, "convertPoint:fromView:", ns.GetPoint(info, "draggingLocation"), 0)
	return float32(p.X), float32(ns.GetRect(w.view, "bounds").H - p.Y)
}

func (w *win) dragEntered(info ns.ID) uintptr {
	if !takesDrops[w] {
		return opNone
	}
	var formats []string
	ns.Pool(func() { formats = dragFormats(ns.Send(info, "draggingPasteboard")) })
	d := &drop{}
	d.offer = dragdrop.New(d, formats, actions(ns.Send(info, "draggingSourceOperationMask")))
	d.x, d.y = w.dragPosition(info)
	drops[w] = d
	w.b.emit(event.DragEnter{Target: w.target(), X: d.x, Y: d.y, Offer: d.offer})
	return opNone // refused until the program answers
}

// dragUpdated is called again and again; only movement is an event.
func (w *win) dragUpdated(info ns.ID) uintptr {
	d := drops[w]
	if d == nil {
		return opNone
	}
	allowed := actions(ns.Send(info, "draggingSourceOperationMask"))
	x, y := w.dragPosition(info)
	if x != d.x || y != d.y || allowed != d.offer.Allowed() {
		d.x, d.y = x, y
		d.offer.SetAllowed(allowed)
		w.b.emit(event.DragOver{Target: w.target(), X: x, Y: y, Offer: d.offer})
	}
	return operations(d.answer & allowed)
}

func (w *win) dragExited() {
	if d := drops[w]; d != nil {
		delete(drops, w)
		d.offer.End()
		w.b.emit(event.DragLeave{Target: w.target(), Offer: d.offer})
	}
}

func (w *win) performDrop(info ns.ID) bool {
	d := drops[w]
	if d == nil {
		return false
	}
	if d.answer&d.offer.Allowed() == 0 {
		w.dragExited()
		return false
	}
	delete(drops, w)
	ns.Pool(func() { d.data = readDrag(ns.Send(info, "draggingPasteboard")) })
	x, y := w.dragPosition(info)
	d.offer.Drop()
	w.b.emit(event.Drop{Target: w.target(), X: x, Y: y, Offer: d.offer})
	// The answer is all the source hears, so the program is given the drop
	// before it is made: the events now, and a turn of its loop through the
	// menu loop handler where it has one.
	if !w.b.delivering {
		ns.Send(ns.Retain(w.win), "autorelease") // the program may close it
		w.b.delivering = true
		defer func() { w.b.delivering = false }()
		w.b.drain()
		if !d.finished && w.b.menuTurn != nil {
			w.b.menuTurn()
		}
	}
	return taken(d.answer, d.did, d.finished)
}

// taken is what performDragOperation: returns. It cannot name another action
// than the one negotiated, so where that is a move and the program did not
// move, the drop is refused and the source keeps its original.
func taken(answered, did event.DragAction, finished bool) bool {
	a := dragdrop.Dropped(answered, did, finished)
	return a != event.DragNone && (answered != event.DragMove || a == event.DragMove)
}

// ---- the source ----

// dragItems lays the data out as pasteboard items: the first carries every
// type and the first address, each further address has an item of its own.
func dragItems(data map[string][]byte) []ns.ID {
	newItem := func() ns.ID { return ns.Send(ns.New("NSPasteboardItem"), "autorelease") }
	items := []ns.ID{newItem()}
	for m, b := range data {
		if m != dragdrop.URIList {
			ns.Send(items[0], "setData:forType:", ns.Data(b), ns.String(pasteboardType(m)))
		}
	}
	files, urls := dragdrop.ParseURIList(data[dragdrop.URIList])
	n := 0
	add := func(address, typ string) {
		if n > 0 {
			items = append(items, newItem())
		}
		n++
		ns.Send(items[len(items)-1], "setString:forType:", ns.String(address), ns.String(typ))
	}
	for _, f := range files {
		u := ns.Send(ns.Class("NSURL"), "fileURLWithPath:", ns.String(f))
		if s, err := ns.GoString(ns.Send(u, "absoluteString"), maxClipURL); err == nil {
			add(s, typeFileURL)
		}
	}
	for _, u := range urls {
		add(u, typeURL)
	}
	return items
}

// SetDragPicture implements [backend.DragPicturer].
func (w *win) SetDragPicture(img *image.RGBA, hot image.Point) {
	w.dragImage, w.dragHot = img, hot
}

// dragPicture is the picture as an NSImage and its frame in the view, 0 and
// the frame of a small empty item with none.
func (w *win) dragPicture(at ns.Point) (ns.ID, ns.Rect) {
	blank := ns.Rect{X: at.X, Y: at.Y, W: 16, H: 16}
	if w.dragImage == nil {
		return 0, blank
	}
	var b bytes.Buffer
	if png.Encode(&b, w.dragImage) != nil {
		return 0, blank
	}
	img := ns.Send(ns.Send(ns.Send(ns.Class("NSImage"), "alloc"), "initWithData:", ns.Data(b.Bytes())), "autorelease")
	if img == 0 {
		return 0, blank
	}
	// The view's origin is at the bottom left, and frames are in points.
	s := max(w.scale, 1)
	return img, ns.Rect{X: at.X - float64(w.dragHot.X)/s, Y: at.Y - float64(w.dragImage.Rect.Dy()-w.dragHot.Y)/s,
		W: float64(w.dragImage.Rect.Dx()) / s, H: float64(w.dragImage.Rect.Dy()) / s}
}

// StartDrag implements [backend.DragStarter]. It needs the press of the left
// button that began the drag.
func (w *win) StartDrag(data map[string][]byte, allowed event.DragAction) error {
	if !ns.IsMainThread() || w.closed {
		return backend.ErrClosed
	}
	if dragging != nil {
		return backend.ErrDragInProgress
	}
	if w.lastDown == 0 {
		return backend.ErrUnsupported
	}
	var session ns.ID
	ns.Pool(func() {
		at := ns.PointPoint(w.view, "convertPoint:fromView:", ns.GetPoint(w.lastDown, "locationInWindow"), 0)
		var list []ns.ID
		picture, frame := w.dragPicture(at)
		for _, item := range dragItems(data) {
			d := ns.Send(ns.Send(ns.Send(ns.Class("NSDraggingItem"), "alloc"), "initWithPasteboardWriter:", item), "autorelease")
			// An item needs a frame; with no picture the pointer alone shows
			// the drag. One picture stands for all the items.
			ns.SendRect(d, "setDraggingFrame:contents:", frame, uintptr(picture))
			picture = 0
			list = append(list, d)
		}
		// The delegate is told of the end through this, so set it first.
		dragging = &sourceDrag{w: w, data: data, allowed: allowed}
		session = ns.Send(w.view, "beginDraggingSessionWithItems:event:source:", ns.Array(list...), w.lastDown, w.view)
	})
	if session == 0 {
		dragging = nil
		return backend.ErrUnsupported
	}
	return nil
}

// CancelDrag implements [backend.DragStarter]. AppKit cannot take a dragging
// session back: it runs until the button is let go, and its end is not
// reported again.
func (w *win) CancelDrag() {
	if dragging != nil && dragging.w == w {
		dragging.cancelled = true
	}
}

// dragEnded takes the end of the session.
func dragEnded(op uintptr) {
	s := dragging
	dragging = nil
	if s == nil || s.w.closed {
		return
	}
	s.w.lastDown = 0
	if !s.cancelled {
		s.w.b.emit(event.DragDone{Target: s.w.target(), Action: actions(op) & s.allowed})
	}
}

func dragMethods() []ns.Method {
	answer := func(sel string, fn func(*win, ns.ID) uintptr) ns.Method {
		return ns.Method{Sel: sel, Types: "Q@:@", Do: on(func(w *win, c *ns.Call) { c.Return(fn(w, ns.ID(c.Int(0)))) })}
	}
	return []ns.Method{
		answer("draggingEntered:", (*win).dragEntered),
		answer("draggingUpdated:", (*win).dragUpdated),
		{Sel: "draggingExited:", Types: "v@:@", Do: on(func(w *win, _ *ns.Call) { w.dragExited() })},
		{Sel: "performDragOperation:", Types: "B@:@", Do: on(func(w *win, c *ns.Call) { c.ReturnBool(w.performDrop(ns.ID(c.Int(0)))) })},
		{Sel: "draggingSession:sourceOperationMaskForDraggingContext:", Types: "Q@:@q", Do: func(c *ns.Call) {
			if dragging != nil {
				c.Return(operations(dragging.allowed))
			}
		}},
		// The point is in two floating-point registers, so the operation is the
		// second integer argument.
		{Sel: "draggingSession:endedAtPoint:operation:", Types: "v@:@{CGPoint=dd}Q", Do: func(c *ns.Call) { dragEnded(c.Int(1)) }},
	}
}

var (
	_ backend.DropTarget  = (*win)(nil)
	_ backend.DragStarter = (*win)(nil)
)
