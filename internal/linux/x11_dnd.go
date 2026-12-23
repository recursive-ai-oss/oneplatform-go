//go:build linux

package linux

// The target side of XDND, version 5
// (https://freedesktop.org/wiki/Specifications/XDND/).

import (
	"context"
	"slices"
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/dragdrop"
	"recursiveai.org/go/oneplatform/internal/x11"
)

const xdndVersion = 5

// x11Drag is one drag over one window.
type x11Drag struct {
	w       *x11Win
	source  x11.Window
	version uint32
	types   map[string]x11.Atom
	formats []string
	offer   *dragdrop.Offer // nil until the first position message
	time    x11.Timestamp   // of the drop
	x, y    float32
}

// SetAcceptDrops announces or withdraws XdndAware on the window.
func (w *x11Win) SetAcceptDrops(on bool) error {
	b := w.b
	if on {
		b.setPropAtoms(w.xid, b.atom("XdndAware"), b.atom("ATOM"), x11.Atom(xdndVersion))
	} else {
		_ = b.c.DeleteProperty(w.xid, b.atom("XdndAware"))
		w.endDrag()
	}
	w.acceptDrops = on
	b.flush()
	return nil
}

// onDrag handles the XDND client messages and reports whether typ was one.
func (w *x11Win) onDrag(typ x11.Atom, d []uint32) bool {
	b := w.b
	if len(d) < 5 {
		return false
	}
	source := x11.Window(d[0])
	switch typ {
	case b.atom("XdndStatus"):
		if s := b.src; s != nil && s.w == w {
			s.status(d)
		}
	case b.atom("XdndFinished"):
		if s := b.src; s != nil && s.w == w {
			s.finished(d)
		}
	case b.atom("ONEPLATFORM_DRAG_TIMEOUT"):
		if s := b.src; s != nil && s.w == w && (s.dropped || s.released) {
			s.leave()
			s.done(event.DragNone)
		}
	case b.atom("XdndEnter"):
		w.endDrag()
		if w.acceptDrops && source != 0 {
			w.drag = w.dragEnter(source, d)
		}
	case b.atom("XdndPosition"):
		if g := w.drag; g != nil && g.source == source {
			g.position(d)
		} else {
			// The source waits for a status before it says more.
			w.dragReply(source, "XdndStatus", 2, 0, 0, 0)
		}
	case b.atom("XdndLeave"):
		if g := w.drag; g != nil && g.source == source {
			w.endDrag()
		}
	case b.atom("XdndDrop"):
		g := w.drag
		if g == nil || g.source != source || g.offer == nil || g.offer.Dropped() {
			w.dragReply(source, "XdndFinished", 0, 0)
			break
		}
		if g.offer.Accepted() == event.DragNone {
			w.dragReply(source, "XdndFinished", 0, 0)
			w.endDrag()
			break
		}
		g.time = x11.Timestamp(d[2])
		g.offer.Drop()
		b.sink(event.Drop{Target: event.Target{Window: w.id}, X: g.x, Y: g.y, Offer: g.offer})
	default:
		return false
	}
	b.flush()
	return true
}

func (w *x11Win) dragEnter(source x11.Window, d []uint32) *x11Drag {
	b := w.b
	g := &x11Drag{w: w, source: source, version: d[1] >> 24, types: map[string]x11.Atom{}}
	atoms := d[2:5]
	if d[1]&1 != 0 { // more than three types: they are in a property
		if data, _, ok := b.readProp(source, b.atom("XdndTypeList"), false); ok {
			atoms = decodeAtomList(data, b.c.Setup().ImageByteOrder == 1)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, a := range atoms {
		if a == 0 {
			continue
		}
		if n, err := b.c.GetAtomName(ctx, x11.Atom(a)); err == nil && g.types[n] == 0 {
			g.types[n] = x11.Atom(a)
			g.formats = append(g.formats, n)
		}
	}
	return g
}

func (w *x11Win) dragAction(a x11.Atom) event.DragAction {
	switch a {
	case 0:
	case w.b.atom("XdndActionCopy"):
		return event.DragCopy
	case w.b.atom("XdndActionMove"):
		return event.DragMove
	case w.b.atom("XdndActionLink"):
		return event.DragLink
	}
	return event.DragNone
}

func (w *x11Win) dragActionAtom(a event.DragAction) uint32 {
	switch a {
	case event.DragCopy:
		return uint32(w.b.atom("XdndActionCopy"))
	case event.DragMove:
		return uint32(w.b.atom("XdndActionMove"))
	case event.DragLink:
		return uint32(w.b.atom("XdndActionLink"))
	}
	return 0
}

// position takes a pointer position: root coordinates in the third word and
// the action the source asks for in the fifth.
func (g *x11Drag) position(d []uint32) {
	w := g.w
	b := w.b
	g.x = float32(int(int16(d[2]>>16))-w.x) / w.scale
	g.y = float32(int(int16(d[2]))-w.y) / w.scale
	allowed := w.dragAction(x11.Atom(d[4]))
	if data, _, ok := b.readProp(g.source, b.atom("XdndActionList"), false); ok {
		for _, a := range decodeAtomList(data, b.c.Setup().ImageByteOrder == 1) {
			allowed |= w.dragAction(x11.Atom(a))
		}
	}
	if allowed == event.DragNone {
		allowed = event.DragCopy // an action of the source's own
	}
	target := event.Target{Window: w.id}
	if g.offer == nil {
		slices.Sort(g.formats)
		g.offer = dragdrop.New(g, g.formats, allowed)
		g.status(g.offer.Accepted())
		b.sink(event.DragEnter{Target: target, X: g.x, Y: g.y, Offer: g.offer})
		return
	}
	if g.offer.Dropped() {
		return
	}
	g.offer.SetAllowed(allowed)
	g.status(g.offer.Accepted())
	b.sink(event.DragOver{Target: target, X: g.x, Y: g.y, Offer: g.offer})
}

// status says what a drop would do and asks to hear every movement.
func (g *x11Drag) status(a event.DragAction) {
	flags := uint32(2)
	if a != event.DragNone {
		flags |= 1
	}
	g.w.dragReply(g.source, "XdndStatus", flags, 0, 0, g.w.dragActionAtom(a))
}

func (w *x11Win) dragReply(source x11.Window, message string, data ...uint32) {
	if source == 0 {
		return
	}
	_ = w.b.c.SendClientMessage(source, 0, source, w.b.atom(message), append([]uint32{uint32(w.xid)}, data...)...)
}

// Answer implements [dragdrop.Source].
func (g *x11Drag) Answer(a event.DragAction) {
	g.status(a)
	g.w.b.flush()
}

// Read implements [dragdrop.Source].
func (g *x11Drag) Read(mime string) ([]byte, error) {
	b := g.w.b
	target, ok := g.types[mime]
	if !ok {
		return nil, event.ErrDragData
	}
	data, _, ok := b.clip.convertFrom(b.atom("XdndSelection"), target, g.time)
	if !ok {
		return nil, event.ErrDragData
	}
	return data, nil
}

// Finish implements [dragdrop.Source].
func (g *x11Drag) Finish(a event.DragAction) {
	g.finish(g.offer.Dropped(), a)
	if g.w.drag == g {
		g.w.drag = nil
	}
}

func (g *x11Drag) finish(dropped bool, a event.DragAction) {
	if dropped {
		var accepted uint32
		if a != event.DragNone {
			accepted = 1
		}
		g.w.dragReply(g.source, "XdndFinished", accepted, g.w.dragActionAtom(a))
		g.w.b.flush()
	}
}

// endDrag drops the current drag: one still over the window leaves it, and a
// dropped one the program never finished is refused.
func (w *x11Win) endDrag() {
	g := w.drag
	if g == nil {
		return
	}
	w.drag = nil
	if g.offer == nil {
		return
	}
	g.offer.End()
	if g.offer.Dropped() {
		g.finish(true, event.DragNone)
		return
	}
	w.b.sink(event.DragLeave{Target: event.Target{Window: w.id}, Offer: g.offer})
}
