//go:build windows

package windows

// Drag and drop with other programs through OLE. The callbacks run on the loop
// thread; the offer a program sees is touched only as events are delivered.

import (
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/dragdrop"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// applied is an event that changes state the program's goroutine owns as it is
// delivered.
type applied struct {
	event.Event
	apply func()
}

func htmlFormat() uint16 { return uint16(w32.RegisterClipboardFormat("HTML Format")) }
func urlFormat() uint16  { return uint16(w32.RegisterClipboardFormat("UniformResourceLocatorW")) }

// ---- the target ----

// dropTarget is the IDropTarget of one window.
type dropTarget struct {
	w    *win
	drag *drag // the drag over the window
}

// drag is one drag over a window. Its answer crosses from the program's
// goroutine to the loop thread.
type drag struct {
	offer  *dragdrop.Offer
	answer atomic.Uint32
	data   map[string][]byte // read at the drop

	x, y   float32
	effect uint32

	done chan event.DragAction // set for the drop
}

// Answer implements [dragdrop.Source].
func (g *drag) Answer(a event.DragAction) { g.answer.Store(uint32(a)) }

// Read implements [dragdrop.Source]. The data is fetched at the drop.
func (g *drag) Read(mime string) ([]byte, error) {
	if b, ok := g.data[mime]; ok {
		return slices.Clone(b), nil
	}
	return nil, event.ErrDragData
}

// Finish implements [dragdrop.Source], ending the wait of the drop.
func (g *drag) Finish(a event.DragAction) {
	select {
	case g.done <- a:
	default:
	}
}

// offered names the MIME types of the formats the data has.
func offered(data w32.DataObject) []string {
	var out []string
	if data.Has(w32.CFHDrop) || data.Has(urlFormat()) {
		out = append(out, dragdrop.URIList)
	}
	if data.Has(w32.CF_UNICODETEXT) {
		out = append(out, backend.TextMIME)
	}
	if data.Has(htmlFormat()) {
		out = append(out, dragdrop.HTML)
	}
	return out
}

// read fetches every format offered.
func read(data w32.DataObject) map[string][]byte {
	out := map[string][]byte{}
	var list strings.Builder
	paths := dragdrop.ParseDropFiles(data.Bytes(w32.CFHDrop, dragdrop.MaxData))
	for _, p := range paths {
		list.WriteString(fileURI(p) + "\r\n")
	}
	// A drag can carry a link beside its files; a link that names a file is
	// one of them.
	if u := dragdrop.UTF16String(data.Bytes(urlFormat(), dragdrop.MaxData)); u != "" &&
		(len(paths) == 0 || !strings.HasPrefix(u, "file:")) {
		list.WriteString(u + "\r\n")
	}
	if list.Len() > 0 {
		out[dragdrop.URIList] = []byte(list.String())
	}
	if b := data.Bytes(w32.CF_UNICODETEXT, dragdrop.MaxData); b != nil {
		out[backend.TextMIME] = []byte(dragdrop.UTF16String(b))
	}
	if f, ok := dragdrop.ParseCFHTML(data.Bytes(htmlFormat(), dragdrop.MaxData)); ok {
		out[dragdrop.HTML] = f
	}
	return out
}

func (t *dropTarget) position(x, y int32) (float32, float32) {
	w := t.w
	sc := float32(w.scale)
	return float32(int(x)-w.x) / sc, float32(int(y)-w.y) / sc
}

// DragEnter implements [w32.DropHandler]. The effect values are the bits of
// [event.DragAction].
func (t *dropTarget) DragEnter(data w32.DataObject, _ uint32, x, y int32, effect uint32) uint32 {
	g := &drag{effect: effect}
	g.offer = dragdrop.New(g, offered(data), event.DragAction(effect&7))
	g.x, g.y = t.position(x, y)
	t.drag = g
	t.w.b.emit(event.DragEnter{Target: t.w.target(), X: g.x, Y: g.y, Offer: g.offer})
	return w32.DropEffectNone // refused until the program answers
}

// DragOver implements [w32.DropHandler]. Windows calls it many times a second;
// only a change is an event.
func (t *dropTarget) DragOver(_ uint32, x, y int32, effect uint32) uint32 {
	g := t.drag
	if g == nil {
		return w32.DropEffectNone
	}
	px, py := t.position(x, y)
	if px != g.x || py != g.y || effect != g.effect {
		g.x, g.y, g.effect = px, py, effect
		offer := g.offer
		t.w.b.emit(applied{event.DragOver{Target: t.w.target(), X: px, Y: py, Offer: offer},
			func() { offer.SetAllowed(event.DragAction(effect & 7)) }})
	}
	return g.answer.Load() & effect
}

// DragLeave implements [w32.DropHandler].
func (t *dropTarget) DragLeave() {
	if g := t.drag; g != nil {
		t.drag = nil
		t.w.b.emit(applied{event.DragLeave{Target: t.w.target(), Offer: g.offer}, g.offer.End})
	}
}

// Drop implements [w32.DropHandler]. The effect returned is all the source
// hears, so the drop waits for the program to finish with it.
func (t *dropTarget) Drop(data w32.DataObject, _ uint32, x, y int32, effect uint32) uint32 {
	g := t.drag
	if g == nil {
		return w32.DropEffectNone
	}
	taken := g.answer.Load() & effect
	if taken == 0 {
		t.DragLeave()
		return w32.DropEffectNone
	}
	t.drag = nil
	g.data = read(data)
	px, py := t.position(x, y)
	g.done = make(chan event.DragAction, 1)
	t.w.b.emit(applied{event.Drop{Target: t.w.target(), X: px, Y: py, Offer: g.offer}, g.offer.Drop})
	did, finished := t.w.b.awaitDrop(t.w, g.done)
	return uint32(dragdrop.Dropped(event.DragAction(taken), did, finished)) & effect
}

// dropWait is how long a drop waits for the program. The source's program is
// held until it returns.
var dropWait = 5 * time.Second

// awaitDrop waits, on the loop thread, for the program to finish a drop. The
// program may need this thread to do so, so its calls are still run and sent
// messages still delivered; work posted to run later is left queued, as it may
// open a menu or a dialog of its own. finished is false when the program took
// too long. A window that closes, or a backend that does, counts as nothing
// done.
func (b *be) awaitDrop(w *win, done <-chan event.DragAction) (did event.DragAction, finished bool) {
	timeout := time.NewTimer(dropWait)
	defer timeout.Stop()
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	for {
		b.runCalls()
		var m w32.Msg
		w32.PeekMessage(&m, false) // delivers messages other threads send
		select {
		case a := <-done:
			return a, true
		case <-timeout.C:
			return event.DragNone, false
		case <-tick.C:
		}
		if w.closed || b.closing.Load() {
			return event.DragNone, true
		}
	}
}

// SetAcceptDrops implements [backend.DropTarget].
func (w *win) SetAcceptDrops(on bool) error {
	var err error
	if !w.b.do(func() {
		switch {
		case w.closed:
			err = backend.ErrClosed
		case !on:
			if w.revokeDrop != nil {
				w.revokeDrop()
				w.revokeDrop = nil
			}
		case w.revokeDrop == nil:
			if !w32.OleInitialize() {
				err = backend.ErrUnsupported
				return
			}
			revoke, ok := w32.RegisterDropTarget(w.hwnd, &dropTarget{w: w})
			if !ok {
				err = backend.ErrUnsupported
				return
			}
			w.revokeDrop = revoke
		}
	}) {
		return backend.ErrClosed
	}
	return err
}

// ---- the source ----

type dragSource struct{ cancel atomic.Bool }

// dataFormats lays the data of a drag out in the clipboard formats.
func dataFormats(data map[string][]byte) (formats []uint16, blocks map[uint16][]byte) {
	blocks = map[uint16][]byte{}
	add := func(f uint16, b []byte) {
		if _, ok := blocks[f]; !ok && f != 0 {
			formats = append(formats, f)
			blocks[f] = b
		}
	}
	if list, ok := data[dragdrop.URIList]; ok {
		files, urls := dragdrop.ParseURIList(list)
		if len(files) > 0 {
			add(w32.CFHDrop, dragdrop.DropFiles(files))
		}
		if len(urls) > 0 {
			add(urlFormat(), dragdrop.UTF16Bytes(urls[0]))
		}
	}
	if text, ok := data[backend.TextMIME]; ok {
		add(w32.CF_UNICODETEXT, dragdrop.UTF16Bytes(string(text)))
	}
	for m, b := range data {
		switch m {
		case dragdrop.URIList, backend.TextMIME:
		case dragdrop.HTML:
			add(htmlFormat(), dragdrop.CFHTML(b))
		default:
			add(uint16(w32.RegisterClipboardFormat(m)), b)
		}
	}
	return formats, blocks
}

const buttonKeys = w32.MKLButton | w32.MKRButton | w32.MKMButton

// heldButtons are the MK bits of the buttons down now.
func heldButtons() (held uint32) {
	// VK_LBUTTON, VK_RBUTTON, VK_MBUTTON; a swapped mouse reports the
	// physical button, so left and right are asked for together.
	if w32.GetKeyState(1) < 0 || w32.GetKeyState(2) < 0 {
		held |= w32.MKLButton | w32.MKRButton
	}
	if w32.GetKeyState(4) < 0 {
		held |= w32.MKMButton
	}
	return held
}

// StartDrag implements [backend.DragStarter]. OLE runs the drag in a loop of
// its own on the window's thread, so it is started without waiting.
func (w *win) StartDrag(data map[string][]byte, allowed event.DragAction) error {
	b := w.b
	if !b.dragging.CompareAndSwap(false, true) {
		return backend.ErrDragInProgress
	}
	formats, blocks := dataFormats(data)
	s := &dragSource{}
	var ok bool
	if !b.do(func() {
		if ok = !w.closed && w32.OleInitialize(); ok {
			w.source = s
		}
	}) || !ok {
		b.dragging.Store(false)
		return backend.ErrUnsupported
	}
	b.post(func() {
		defer b.dragging.Store(false)
		if w.closed || s.cancel.Load() {
			return
		}
		// OLE takes the mouse capture; the button's release goes to it.
		w32.ReleaseCapture()
		w.btnMask = 0
		obj := w32.NewDataObject(formats, blocks)
		held := heldButtons()
		effect := w32.DoDragDrop(obj, uint32(allowed&7), func(escape bool, keys uint32) w32.DragStep {
			switch {
			case escape || s.cancel.Load() || held == 0:
				return w32.DragCancel
			case keys&held&buttonKeys == 0:
				return w32.DragDrop
			}
			return w32.DragContinue
		})
		w32.Release(uintptr(obj))
		if w.source == s {
			w.source = nil
		}
		// A cancel by the program has already been reported.
		if !s.cancel.Load() {
			b.emit(event.DragDone{Target: w.target(), Action: event.DragAction(effect) & allowed})
		}
	})
	return nil
}

// CancelDrag implements [backend.DragStarter].
func (w *win) CancelDrag() {
	w.b.do(func() {
		if w.source != nil {
			w.source.cancel.Store(true)
			w.source = nil
		}
	})
}

// dropDrags ends a closing window's part in drag and drop.
func (w *win) dropDrags() {
	if w.revokeDrop != nil {
		w.revokeDrop()
		w.revokeDrop = nil
	}
	if w.source != nil {
		w.source.cancel.Store(true)
		w.source = nil
	}
}

var (
	_ backend.DropTarget  = (*win)(nil)
	_ backend.DragStarter = (*win)(nil)
)

// fileURI is the file: URI of a drive or UNC path.
func fileURI(p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	if rest, ok := strings.CutPrefix(p, "//"); ok {
		host, path, _ := strings.Cut(rest, "/")
		return (&url.URL{Scheme: "file", Host: host, Path: "/" + path}).String()
	}
	return (&url.URL{Scheme: "file", Path: "/" + p}).String()
}
