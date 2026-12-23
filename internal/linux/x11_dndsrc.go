//go:build linux

package linux

// The source side of XDND, version 5.

import (
	"context"
	"maps"
	"slices"
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/x11"
	"recursiveai.org/go/oneplatform/keys"
)

// selDrag is the XdndSelection, served like the clipboard selections.
const selDrag = 2

const (
	dragReplyTimeout = 10 * time.Second // for a target that stops answering
	maxWindowDepth   = 32
)

// x11Source is the drag this program started.
type x11Source struct {
	w       *x11Win
	allowed event.DragAction
	types   []x11.Atom

	target, proxy x11.Window // the XdndAware window under the pointer and where its messages go
	version       uint32
	accepted      event.DragAction
	waiting       bool       // a position is unanswered
	pending       *[3]uint32 // the next position: place, time, action
	released      bool       // the button is up
	dropped       bool
	timer         *time.Timer
}

// StartDrag implements [backend.DragStarter].
func (w *x11Win) StartDrag(data map[string][]byte, allowed event.DragAction) error {
	b := w.b
	if b.src != nil {
		// The program may start again while a target is still reading a drop.
		b.src.done(event.DragNone)
	}
	if err := b.c.SetSelectionOwner(w.xid, b.atom("XdndSelection"), b.now); err != nil {
		return err
	}
	s := &x11Source{w: w, allowed: allowed}
	names := slices.Sorted(maps.Keys(data))
	if _, ok := data[backend.TextMIME]; ok {
		names = append(names, "text/plain", "UTF8_STRING")
	}
	for _, n := range names {
		s.types = append(s.types, b.atom(n))
	}
	b.clip.own[selDrag], b.clip.owned[selDrag] = data, true
	b.setPropAtoms(w.xid, b.atom("XdndTypeList"), x11.AtomAtom, s.types...)
	var actions []x11.Atom
	for _, a := range []event.DragAction{event.DragCopy, event.DragMove, event.DragLink} {
		if allowed&a != 0 {
			actions = append(actions, x11.Atom(w.dragActionAtom(a)))
		}
	}
	b.setPropAtoms(w.xid, b.atom("XdndActionList"), x11.AtomAtom, actions...)
	if !s.grab(backend.CursorNoDrop) {
		b.clip.owned[selDrag], b.clip.own[selDrag] = false, nil
		return backend.ErrUnsupported
	}
	b.src = s
	return nil
}

// CancelDrag implements [backend.DragStarter].
func (w *x11Win) CancelDrag() {
	if s := w.b.src; s != nil && s.w == w {
		s.leave()
		s.done(event.DragNone)
	}
}

// grab takes the pointer, or changes the cursor of the grab it holds.
func (s *x11Source) grab(c backend.Cursor) bool {
	b := s.w.b
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	status, err := b.c.GrabPointer(ctx, s.w.xid, false, uint16(x11.MaskButtonPress|x11.MaskButtonRelease|x11.MaskPointerMotion),
		true, true, 0, b.cursorFor(c, s.w.scale), x11.CurrentTime)
	return err == nil && status == 0
}

// handle takes the input events of a running drag and reports whether ev was
// one.
func (s *x11Source) handle(ev x11.Event) bool {
	b := s.w.b
	switch e := ev.(type) {
	case *x11.MotionEvent:
		if s.released {
			return false
		}
		b.now = e.Time
		s.motion(e.RootX, e.RootY, e.State, e.Time)
	case *x11.ButtonEvent:
		if s.released {
			return false
		}
		b.now = e.Time
		if e.Release && e.Button <= 3 {
			s.release(e.Time)
		}
	case *x11.KeyEvent:
		if s.released || e.Release || keys.FromEvdev(int(e.Keycode)-8) != keys.KeyEscape {
			return false
		}
		s.leave()
		s.done(event.DragNone)
	default:
		return false
	}
	b.flush()
	return true
}

// aware finds the XDND version of a window and where to send its messages.
func (s *x11Source) aware(ctx context.Context, win x11.Window) (proxy x11.Window, version uint32) {
	b := s.w.b
	word := func(w x11.Window, name string) (uint32, bool) {
		p, err := b.c.GetProperty(ctx, w, b.atom(name), 0, 0, 1, false)
		if err != nil || p == nil || p.Format != 32 || len(p.Value) < 4 {
			return 0, false
		}
		l := decodeAtomList(p.Value, b.c.Setup().ImageByteOrder == 1)
		return l[0], true
	}
	proxy = win
	// A proxy is believed only if it names itself.
	if p, ok := word(win, "XdndProxy"); ok {
		if again, ok := word(x11.Window(p), "XdndProxy"); ok && again == p {
			proxy = x11.Window(p)
		}
	}
	v, ok := word(proxy, "XdndAware")
	if !ok || v < 3 {
		return 0, 0
	}
	return proxy, min(v, xdndVersion)
}

// under walks down from the root to the first XdndAware window at a point.
func (s *x11Source) under(x, y int16) (target, proxy x11.Window, version uint32) {
	b := s.w.b
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	win := b.root
	for range maxWindowDepth {
		child, _, _, _, err := b.c.TranslateCoordinates(ctx, b.root, win, x, y)
		if err != nil || child == 0 {
			break
		}
		win = child
		if p, v := s.aware(ctx, win); v != 0 {
			return win, p, v
		}
	}
	return 0, 0, 0
}

func (s *x11Source) send(message string, data ...uint32) {
	if s.target == 0 {
		return
	}
	b := s.w.b
	_ = b.c.SendClientMessage(s.proxy, 0, s.target, b.atom(message), append([]uint32{uint32(s.w.xid)}, data...)...)
}

// action is what the held modifiers ask for, within what is allowed: Shift
// moves, Control copies, both link.
func (s *x11Source) action(state uint16) event.DragAction {
	want := event.DragNone
	switch state & 5 { // Shift and Control
	case 1:
		want = event.DragMove
	case 4:
		want = event.DragCopy
	case 5:
		want = event.DragLink
	}
	for _, a := range []event.DragAction{want, event.DragCopy, event.DragMove, event.DragLink} {
		if s.allowed&a != 0 {
			return a
		}
	}
	return event.DragNone
}

func (s *x11Source) motion(x, y int16, state uint16, t x11.Timestamp) {
	target, proxy, version := s.under(x, y)
	if target != s.target {
		s.leave()
		s.target, s.proxy, s.version = target, proxy, version
		s.accepted, s.waiting, s.pending = event.DragNone, false, nil
		s.grab(backend.CursorNoDrop)
		if target != 0 {
			flags := version << 24
			if len(s.types) > 3 {
				flags |= 1
			}
			first := [3]uint32{}
			for i := range min(len(s.types), 3) {
				first[i] = uint32(s.types[i])
			}
			s.send("XdndEnter", flags, first[0], first[1], first[2])
		}
	}
	if s.target == 0 {
		return
	}
	s.pending = &[3]uint32{uint32(uint16(x))<<16 | uint32(uint16(y)), uint32(t), s.w.dragActionAtom(s.action(state))}
	s.position()
}

// position sends the newest position once the last one is answered.
func (s *x11Source) position() {
	if p := s.pending; p != nil && !s.waiting {
		s.pending, s.waiting = nil, true
		s.send("XdndPosition", 0, p[0], p[1], p[2])
	}
}

func (s *x11Source) leave() {
	if !s.dropped {
		s.send("XdndLeave", 0, 0, 0, 0)
	}
}

// status takes the target's answer.
func (s *x11Source) status(d []uint32) {
	if x11.Window(d[0]) != s.target || s.dropped {
		return
	}
	s.waiting = false
	accepted := event.DragNone
	if d[1]&1 != 0 {
		accepted = s.w.dragAction(x11.Atom(d[4]))
		if accepted == event.DragNone {
			accepted = event.DragCopy
		}
	}
	if accepted != s.accepted && !s.released {
		c := backend.CursorNoDrop
		switch accepted {
		case event.DragCopy:
			c = backend.CursorCopy
		case event.DragMove:
			c = backend.CursorGrabbing
		case event.DragLink:
			c = backend.CursorAlias
		}
		s.grab(c)
	}
	s.accepted = accepted
	if s.pending != nil {
		s.position()
	} else if s.released {
		s.drop()
	}
}

func (s *x11Source) release(t x11.Timestamp) {
	s.released = true
	_ = s.w.b.c.UngrabPointer(x11.CurrentTime)
	s.w.b.now = t
	if s.target == 0 {
		s.done(event.DragNone)
		return
	}
	s.expect()
	if !s.waiting && s.pending == nil {
		s.drop()
	}
}

func (s *x11Source) drop() {
	if s.accepted == event.DragNone {
		s.leave()
		s.done(event.DragNone)
		return
	}
	s.dropped = true
	s.send("XdndDrop", 0, uint32(s.w.b.now), 0, 0)
	s.expect()
}

// expect bounds the wait for the target's next message.
func (s *x11Source) expect() {
	if s.timer != nil {
		s.timer.Stop()
	}
	// The timer only posts a message to our own window, so the drag is ended
	// on the event loop.
	b, win, typ := s.w.b, s.w.xid, s.w.b.atom("ONEPLATFORM_DRAG_TIMEOUT")
	s.timer = time.AfterFunc(dragReplyTimeout, func() {
		_ = b.c.SendClientMessage(win, 0, win, typ, 0, 0, 0, 0, 0)
		b.flush()
	})
}

// finished takes XdndFinished. Before version 5 it says nothing of the
// outcome, so a move is not believed: the program would delete what it moved.
func (s *x11Source) finished(d []uint32) {
	if x11.Window(d[0]) != s.target || !s.dropped {
		return
	}
	a := s.accepted
	if s.version < 5 && a == event.DragMove {
		a = event.DragCopy
	}
	if s.version >= 5 {
		a = event.DragNone
		if d[1]&1 != 0 {
			a = s.w.dragAction(x11.Atom(d[2]))
		}
	}
	s.done(a & s.allowed)
}

// done ends the drag and tells the program.
func (s *x11Source) done(a event.DragAction) {
	b := s.w.b
	if b.src != s {
		return
	}
	b.src = nil
	if s.timer != nil {
		s.timer.Stop()
	}
	if !s.released {
		_ = b.c.UngrabPointer(x11.CurrentTime)
	}
	b.clip.owned[selDrag], b.clip.own[selDrag] = false, nil
	_ = b.c.DeleteProperty(s.w.xid, b.atom("XdndTypeList"))
	b.flush()
	b.sink(event.DragDone{Target: event.Target{Window: s.w.id}, Action: a})
}

var _ backend.DragStarter = (*x11Win)(nil)
