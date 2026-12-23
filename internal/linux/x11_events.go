//go:build linux

package linux

import (
	"context"
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/x11"
	"recursiveai.org/go/oneplatform/keys"
)

func (b *x11Backend) winFor(id x11.Window) *x11Win { return b.wins[id] }

// handle turns one X event into window events and bookkeeping.
func (b *x11Backend) handle(ev x11.Event) {
	if b.src != nil && b.src.handle(ev) {
		return
	}
	switch e := ev.(type) {
	case *x11.KeyEvent:
		if w := b.winFor(e.Event); w != nil {
			b.onKey(w, e)
		}
	case *x11.ButtonEvent:
		b.onButton(e)
	case *x11.MotionEvent:
		if w := b.winFor(e.Event); w != nil && !e.SentByClient {
			b.now = e.Time
			w.onMotion(float32(e.EventX), float32(e.EventY))
		}
	case *x11.CrossingEvent:
		b.onCrossing(e)
	case *x11.FocusEvent:
		b.onFocus(e)
	case *x11.ConfigureNotifyEvent:
		if w := b.winFor(e.Window); w != nil {
			w.onConfigure(e)
		}
	case *x11.ReparentNotifyEvent:
		if w := b.winFor(e.Window); w != nil {
			w.refreshPosition()
			w.updateFrame()
			if w.clickThrough {
				// The window manager copies the input shape to its new frame
				// when it hears of a change, so say it again once framed.
				_ = w.SetClickThrough(true)
			}
		}
	case *x11.MapNotifyEvent:
		if w := b.winFor(e.Window); w != nil {
			w.mapped = true
			w.refreshPosition()
			if w.minimized {
				w.minimized = false
				w.emitState()
			}
		}
	case *x11.UnmapNotifyEvent:
		if w := b.winFor(e.Window); w != nil {
			w.mapped = false
		}
	case *x11.DestroyNotifyEvent:
		if w := b.winFor(e.Window); w != nil && !w.closed {
			w.closed = true
			delete(b.wins, w.xid)
			b.sink(event.CloseRequested{Target: event.Target{Window: w.id}})
		}
	case *x11.ClientMessageEvent:
		b.onClientMessage(e)
	case *x11.PropertyNotifyEvent:
		if !b.clip.onPropertyNotify(e) {
			b.onProperty(e)
		}
	case *x11.ExposeEvent:
		if w := b.winFor(e.Window); w != nil && w.pres != nil {
			w.pres.expose(int(e.X), int(e.Y), int(e.Width), int(e.Height))
		}
	case *x11.SelectionRequestEvent:
		b.clip.onRequest(e)
	case *x11.SelectionClearEvent:
		b.clip.onClear(e)
	case *x11.SelectionNotifyEvent:
		b.clip.onNotify(e)
	case *x11.SHMCompletionEvent:
		for _, w := range b.order {
			if w.pres != nil {
				w.pres.completed(e.Seg)
			}
		}
	case *x11.PresentIdleNotifyEvent:
		if w := b.winFor(e.Window); w != nil && w.dma != nil {
			w.dma.idle(e.Serial)
		}
	case *x11.XIDeviceEvent:
		b.onXIDevice(e)
	case *x11.XIGestureEvent:
		b.onXIGesture(e)
	case *x11.XIRawEvent:
		b.onXIRaw(e)
	case *x11.MappingNotifyEvent:
		b.loadKeyboard(context.Background())
	case *x11.RRScreenChangeNotifyEvent:
		b.loadDPI(context.Background())
		b.sink(event.DisplaysChanged{})
	}
}

func (b *x11Backend) onButton(e *x11.ButtonEvent) {
	w := b.winFor(e.Event)
	if e.SentByClient {
		return
	}
	b.now = e.Time
	b.lastBtn = e.Time
	if w == nil {
		// A click outside a grabbed popup is delivered to the grab window with
		// coordinates outside it.
		return
	}
	down := !e.Release
	x, y := float32(e.EventX)/w.scale, float32(e.EventY)/w.scale
	if b.grab != nil && b.grab == w && down {
		if e.EventX < 0 || e.EventY < 0 || e.EventX >= int16(w.pw) || e.EventY >= int16(w.ph) {
			w.dismiss()
			return
		}
	}
	t := event.Target{Window: w.id}
	switch e.Button {
	case 1, 2, 3, 8, 9:
		btn := map[uint8]event.Button{1: event.ButtonLeft, 2: event.ButtonMiddle, 3: event.ButtonRight, 8: event.ButtonBack, 9: event.ButtonForward}[e.Button]
		if down {
			w.onMotion(float32(e.EventX), float32(e.EventY))
		}
		b.sink(event.PointerButton{Target: t, Button: btn, Down: down, X: x, Y: y, Modifiers: b.keyst.Modifiers()})
	case 4, 5, 6, 7:
		if !down {
			return
		}
		var dx, dy float32
		switch e.Button {
		case 4:
			dy = 1
		case 5:
			dy = -1
		case 6:
			dx = -1
		case 7:
			dx = 1
		}
		b.sink(event.Scroll{Target: t, DX: dx, DY: dy, Modifiers: b.keyst.Modifiers()})
	}
}

// onMotion reports pointer motion in content logical pixels.
func (w *x11Win) onMotion(px, py float32) {
	x, y := px/w.scale, py/w.scale
	if w.cursorLocked {
		return // raw motion reports it
	}
	dx, dy := x-w.px, y-w.py
	w.px, w.py = x, y
	w.b.sink(event.PointerMove{Target: event.Target{Window: w.id}, X: x, Y: y, DX: dx, DY: dy, Modifiers: w.b.keyst.Modifiers()})
}

func (b *x11Backend) onCrossing(e *x11.CrossingEvent) {
	w := b.winFor(e.Event)
	if w == nil || e.Mode == 1 || e.Mode == 2 && false {
		return
	}
	if e.Detail == 2 { // inferior: a child window of ours, not a real crossing
		return
	}
	inside := !e.Leave
	w.pointerIn = inside
	x, y := float32(e.EventX)/w.scale, float32(e.EventY)/w.scale
	if inside {
		w.px, w.py = x, y
	}
	b.sink(event.PointerInside{Target: event.Target{Window: w.id}, Inside: inside, X: x, Y: y})
}

func (b *x11Backend) onFocus(e *x11.FocusEvent) {
	w := b.winFor(e.Event)
	if w == nil || e.Mode == 1 || e.Mode == 2 { // ignore grab-induced focus changes
		return
	}
	if e.Detail == 4 || e.Detail == 5 || e.Detail == 6 { // pointer-related details
		return
	}
	in := !e.Out
	if w.focused == in {
		return
	}
	b.compose.reset()
	w.focused = in
	if !in {
		for _, k := range b.heldKeys() {
			b.sink(event.Key{Target: event.Target{Window: w.id}, Key: k, Down: false})
			b.keyst.Key(k, false)
		}
	}
	b.sink(event.Focus{Target: event.Target{Window: w.id}, Focused: in})
}

func (b *x11Backend) heldKeys() []keys.Key {
	var out []keys.Key
	for k := range keys.All() {
		if b.keyst.Down(k) {
			out = append(out, k)
		}
	}
	return out
}

func (w *x11Win) onConfigure(e *x11.ConfigureNotifyEvent) {
	b := w.b
	pw, ph := int(e.Width), int(e.Height)
	resized := pw != w.pw || ph != w.ph
	w.pw, w.ph = pw, ph
	moved := false
	if w.overrideRedirect {
		w.x, w.y = int(e.X), int(e.Y)
	} else {
		moved = w.refreshPosition()
	}
	w.updateFrame()
	if resized {
		if w.pres != nil {
			w.pres.resized(pw, ph)
		}
		b.sink(event.Resize{Target: event.Target{Window: w.id}, Width: int(float32(pw)/w.scale + 0.5), Height: int(float32(ph)/w.scale + 0.5)})
	}
	if moved {
		b.sink(event.Move{Target: event.Target{Window: w.id}, X: w.x, Y: w.y})
	}
	if w.parent != nil {
		w.posInParent = [2]int{int(float32(w.x-w.parent.x) / w.scale), int(float32(w.y-w.parent.y) / w.scale)}
	}
}

// refreshPosition reads the content's position on the root, which changes when
// the window manager reparents it into a frame.
func (w *x11Win) refreshPosition() bool {
	if w.overrideRedirect {
		return false
	}
	b := w.b
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, dx, dy, _, err := b.c.TranslateCoordinates(ctx, w.xid, b.root, 0, 0)
	if err != nil || (int(dx) == w.x && int(dy) == w.y) {
		return false
	}
	w.x, w.y = int(dx), int(dy)
	return true
}

func (w *x11Win) updateFrame() {
	b := w.b
	if p, ok := b.getProp(w.xid, b.atom("_NET_FRAME_EXTENTS"), x11.AtomCardinal); ok {
		if v := b.u32s(p); len(v) >= 4 {
			w.frame = [4]int{int(v[0]), int(v[1]), int(v[2]), int(v[3])}
			w.haveFrame = true
			if fp := w.fixPos; fp != nil {
				// The window manager placed the frame's corner at the requested
				// position; move so the content is there instead.
				w.fixPos = nil
				if w.refreshPosition(); w.x != fp[0] || w.y != fp[1] {
					w.configure(x11.WindowConfig{Mask: x11.ConfigX | x11.ConfigY, X: int32(fp[0] - w.frame[0]), Y: int32(fp[1] - w.frame[2])})
				}
			}
		}
	}
}

func (w *x11Win) emitState() {
	w.b.sink(event.StateChanged{Target: event.Target{Window: w.id}, Maximized: w.maximized, Minimized: w.minimized, Fullscreen: w.fullscreen})
}

func (b *x11Backend) onProperty(e *x11.PropertyNotifyEvent) {
	b.now = e.Time
	if e.Window == b.root {
		switch e.Atom {
		case x11.AtomResourceManager:
			b.loadDPI(context.Background())
		case b.atom("_NET_SUPPORTED"):
			b.loadWM(context.Background())
		}
		return
	}
	w := b.winFor(e.Window)
	if w == nil || e.Deleted && e.Atom != b.atom("_NET_WM_STATE") {
		return
	}
	switch e.Atom {
	case b.atom("_NET_WM_STATE"):
		w.readState()
	case b.atom("_NET_FRAME_EXTENTS"):
		w.updateFrame()
	case b.atom("WM_STATE"):
		if p, ok := b.getProp(w.xid, b.atom("WM_STATE"), b.atom("WM_STATE")); ok {
			if v := b.u32s(p); len(v) > 0 {
				min := v[0] == 3
				if min != w.minimized {
					w.minimized = min
					w.emitState()
				}
			}
		}
	}
}

// readState reads _NET_WM_STATE after the window manager changed it.
func (w *x11Win) readState() {
	b := w.b
	var max, fs, above, minimized bool
	var hz, vt bool
	if p, ok := b.getProp(w.xid, b.atom("_NET_WM_STATE"), x11.AtomAtom); ok {
		for _, a := range b.u32s(p) {
			switch x11.Atom(a) {
			case b.atom("_NET_WM_STATE_MAXIMIZED_HORZ"):
				hz = true
			case b.atom("_NET_WM_STATE_MAXIMIZED_VERT"):
				vt = true
			case b.atom("_NET_WM_STATE_FULLSCREEN"):
				fs = true
			case b.atom("_NET_WM_STATE_ABOVE"):
				above = true
			case b.atom("_NET_WM_STATE_HIDDEN"):
				minimized = true
			}
		}
	}
	max = hz && vt
	if max != w.maximized || fs != w.fullscreen || minimized != w.minimized {
		w.maximized, w.fullscreen, w.minimized = max, fs, minimized
		w.emitState()
	}
	w.keepAbove = above
}

func (b *x11Backend) onClientMessage(e *x11.ClientMessageEvent) {
	w := b.winFor(e.Window)
	if w == nil || e.Format != 32 {
		return
	}
	d := e.Words32()
	if w.onDrag(e.Type, d[:]) {
		return
	}
	switch e.Type {
	case b.atom("WM_PROTOCOLS"):
		switch x11.Atom(d[0]) {
		case b.atom("WM_DELETE_WINDOW"):
			b.sink(event.CloseRequested{Target: event.Target{Window: w.id}})
		case b.atom("_NET_WM_PING"):
			// Answer the window manager's liveness check by echoing the message to the root.
			_ = b.c.SendClientMessage(b.root, x11.MaskSubstructureRedirect|x11.MaskSubstructureNotify, w.xid, e.Type, d[0], d[1], d[2], d[3], d[4])
		}
	}
}

// dismiss closes a popup after a click outside its grab.
func (w *x11Win) dismiss() {
	b := w.b
	id := w.id
	w.Close()
	b.sink(event.PopupDismissed{Target: event.Target{Window: id}})
}

var _ backend.Window = (*x11Win)(nil)
