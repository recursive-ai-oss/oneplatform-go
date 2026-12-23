//go:build linux

package wl

import (
	"io"
	"os"
	"slices"
	"time"

	"recursiveai.org/go/oneplatform/internal/wayland"
)

// readTimeout bounds how long a drag source has to send its data.
const readTimeout = 5 * time.Second

// DragKind is the step a [DragEvent] reports.
type DragKind int

// The steps of a drag over a window.
const (
	DragEnter DragKind = iota
	DragMotion
	DragLeave
	DragDrop
)

// DragEvent is a drag from another client over a window that takes drops.
// X and Y are in the content area, and are zero on DragLeave.
type DragEvent struct {
	Kind DragKind
	X, Y float64
	Drag *Drag
}

func (DragEvent) event() {}

// Drag is one wl_data_offer of a drag over one of our surfaces.
type Drag struct {
	w             *Window // nil when the surface takes no drops
	offer         *wayland.DataOffer
	st            *offerState
	serial        uint32
	own           map[string][]byte // set when the drag is this client's own
	dropped, done bool
}

// Formats lists the MIME types offered.
func (g *Drag) Formats() []string { return slices.Clone(g.st.mimes) }

// Actions are the actions the source permits. Compositors before version 3
// of the data device only ever copy.
func (g *Drag) Actions() wayland.DataDeviceManagerDndAction {
	if g.offer.Version() < 3 {
		return wayland.DataDeviceManagerDndActionCopy
	}
	return g.st.sourceActions & (wayland.DataDeviceManagerDndActionCopy | wayland.DataDeviceManagerDndActionMove)
}

// Answer accepts the drag with one action, naming the type that will be read,
// or refuses it with none.
func (g *Drag) Answer(action wayland.DataDeviceManagerDndAction, mime string) {
	if g.done {
		return
	}
	if action == 0 {
		mime = ""
	}
	g.offer.Accept(g.serial, mime)
	if g.offer.Version() >= 3 {
		g.offer.SetActions(action, action)
	}
}

// Read asks the source for one type and waits for at most limit bytes. It does
// not dispatch events: the source is another process.
func (g *Drag) Read(mime string, limit int) ([]byte, error) {
	if g.done || !slices.Contains(g.st.mimes, mime) {
		return nil, ErrNoSelection
	}
	// Our own source answers from the event loop, which is waiting here.
	if g.own != nil {
		if b := g.own[mime]; len(b) <= limit {
			return slices.Clone(b), nil
		}
		return nil, ErrTooLarge
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	g.offer.Receive(mime, w)
	w.Close()
	if err := r.SetReadDeadline(time.Now().Add(readTimeout)); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > limit {
		return nil, ErrTooLarge
	}
	return b, nil
}

// Finish ends the drag. A dropped one that was taken with an action tells the
// source it succeeded; anything else cancels it.
func (g *Drag) Finish(taken bool) {
	if g.done {
		return
	}
	g.done = true
	// finish is a protocol error without a negotiated action.
	if taken && g.dropped && g.st.action != 0 && g.offer.Version() >= 3 {
		g.offer.Finish()
	}
	g.offer.Destroy()
}

// CanAcceptDrops reports whether drags can reach a window: the compositor has
// a data device manager.
func (w *Window) CanAcceptDrops() bool {
	s := w.d.seat
	return s != nil && s.hasDrops
}

// SetAcceptDrops lets drags over the window through to its handler. It
// reports false where the compositor has no data device manager.
func (w *Window) SetAcceptDrops(on bool) bool {
	if s := w.d.seat; s == nil || !s.hasDrops {
		return !on
	}
	w.acceptDrops = on
	return true
}

func (s *Seat) bindDrops(dev *wayland.DataDevice, offers map[*wayland.DataOffer]*offerState) {
	s.hasDrops = true
	var x, y float64
	emit := func(g *Drag, k DragKind) {
		l, t, _, _ := g.w.Frame()
		g.w.emit(DragEvent{Kind: k, X: x - float64(l), Y: y - float64(t), Drag: g})
	}
	leave := func() {
		g := s.drag
		s.drag = nil
		// After a drop the offer lives until the program finishes with it.
		if g == nil || g.dropped {
			return
		}
		if g.w != nil {
			g.w.emit(DragEvent{Kind: DragLeave, Drag: g})
		}
		g.Finish(false)
	}
	dev.OnEnter(func(serial uint32, surf *wayland.Surface, fx, fy wayland.Fixed, o *wayland.DataOffer) {
		leave()
		st := offers[o]
		if o == nil || st == nil { // a drag within one client that carries no data
			return
		}
		delete(offers, o) // the drag owns it now
		g := &Drag{offer: o, st: st, serial: serial}
		if s.source != nil {
			g.own = s.source.data
		}
		if w := s.d.windows[surf]; w != nil && w.acceptDrops {
			g.w = w
		}
		s.drag = g
		// Refused until the program answers.
		g.Answer(0, "")
		if g.w != nil {
			x, y = fx.Float64(), fy.Float64()
			emit(g, DragEnter)
		}
	})
	dev.OnMotion(func(_ uint32, fx, fy wayland.Fixed) {
		if g := s.drag; g != nil && g.w != nil && !g.dropped {
			x, y = fx.Float64(), fy.Float64()
			emit(g, DragMotion)
		}
	})
	dev.OnLeave(leave)
	dev.OnDrop(func() {
		if g := s.drag; g != nil && g.w != nil {
			g.dropped = true
			emit(g, DragDrop)
		}
	})
}

// forgetDrag ends a drag over a window that is closing.
func (s *Seat) forgetDrag(w *Window) {
	if g := s.drag; g != nil && g.w == w {
		g.Finish(false)
		s.drag = nil
	}
}
