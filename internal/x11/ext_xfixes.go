package x11

import (
	"context"
)

// XFixes is the XFIXES extension: selection ownership notification, regions,
// input shape and cursor visibility.
type XFixes struct {
	c    *Conn
	Info ExtInfo
	// Major, Minor is the version the server implements.
	Major, Minor uint32
}

// XFixes request opcodes.
const (
	xfQueryVersion         = 0
	xfSelectSelectionInput = 2
	xfSelectCursorInput    = 3
	xfCreateRegion         = 5
	xfDestroyRegion        = 10
	xfSetWindowShapeRegion = 21
	xfSetCursorName        = 23
	xfHideCursor           = 29
	xfShowCursor           = 30
)

// XFixes selection event bits.
const (
	XFixesSetSelectionOwnerNotifyMask      uint32 = 1 << 0
	XFixesSelectionWindowDestroyNotifyMask uint32 = 1 << 1
	XFixesSelectionClientCloseNotifyMask   uint32 = 1 << 2
)

// Shape kinds for SetWindowShapeRegion.
const (
	ShapeBounding uint8 = 0
	ShapeClip     uint8 = 1
	ShapeInput    uint8 = 2
)

// InitXFixes queries XFIXES and negotiates version 4.0.
func InitXFixes(ctx context.Context, c *Conn) (*XFixes, error) {
	info, err := c.initExt(ctx, "XFIXES")
	if err != nil {
		return nil, err
	}
	e := newRequest(c.o, info.MajorOpcode, xfQueryVersion)
	e.u32(4)
	e.u32(0)
	r, err := c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: c.o}
	x := &XFixes{c: c, Info: info, Major: p.u32(8), Minor: p.u32(12)}
	if err := p.err("XFixesQueryVersion"); err != nil {
		return nil, err
	}
	c.registerExt(&extEvents{name: "XFIXES", major: info.MajorOpcode, first: info.FirstEvent, count: 2,
		firstError: info.FirstError, errCount: 1, decode: decodeXFixesEvent})
	return x, nil
}

// SelectSelectionInput asks for events when a selection's owner changes.
func (x *XFixes) SelectSelectionInput(w Window, selection Atom, mask uint32) error {
	e := newRequest(x.c.o, x.Info.MajorOpcode, xfSelectSelectionInput)
	e.u32(uint32(w))
	e.u32(uint32(selection))
	e.u32(mask)
	return x.c.send(e)
}

// SelectCursorInput asks for XFixesCursorNotify events when the displayed cursor changes.
func (x *XFixes) SelectCursorInput(w Window, mask uint32) error {
	e := newRequest(x.c.o, x.Info.MajorOpcode, xfSelectCursorInput)
	e.u32(uint32(w))
	e.u32(mask)
	return x.c.send(e)
}

// Region is an XFixes region id.
type Region uint32

// CreateRegion creates a region from rectangles; no rectangles makes an empty region.
func (x *XFixes) CreateRegion(id Region, rects ...Rectangle) error {
	e := newRequest(x.c.o, x.Info.MajorOpcode, xfCreateRegion)
	e.u32(uint32(id))
	for _, r := range rects {
		e.i16(r.X)
		e.i16(r.Y)
		e.u16(r.Width)
		e.u16(r.Height)
	}
	return x.c.send(e)
}

// DestroyRegion frees a region.
func (x *XFixes) DestroyRegion(id Region) error {
	e := newRequest(x.c.o, x.Info.MajorOpcode, xfDestroyRegion)
	e.u32(uint32(id))
	return x.c.send(e)
}

// SetWindowShapeRegion sets a window's bounding, clip or input shape to a
// region (0 resets it). An empty input region makes the window click-through.
func (x *XFixes) SetWindowShapeRegion(w Window, kind uint8, xOff, yOff int16, region Region) error {
	e := newRequest(x.c.o, x.Info.MajorOpcode, xfSetWindowShapeRegion)
	e.u32(uint32(w))
	e.u8(kind)
	e.zero(3)
	e.i16(xOff)
	e.i16(yOff)
	e.u32(uint32(region))
	return x.c.send(e)
}

// HideCursor hides the pointer cursor while this client is connected and the pointer is over w's screen.
func (x *XFixes) HideCursor(w Window) error {
	e := newRequest(x.c.o, x.Info.MajorOpcode, xfHideCursor)
	e.u32(uint32(w))
	return x.c.send(e)
}

// ShowCursor undoes HideCursor.
func (x *XFixes) ShowCursor(w Window) error {
	e := newRequest(x.c.o, x.Info.MajorOpcode, xfShowCursor)
	e.u32(uint32(w))
	return x.c.send(e)
}

// SetCursorName names a cursor, so a screen recorder or another client can
// tell which shape is showing. A name over 1024 bytes is cut.
func (x *XFixes) SetCursorName(cursor Cursor, name string) error {
	if len(name) > 1024 {
		name = name[:1024]
	}
	e := newRequest(x.c.o, x.Info.MajorOpcode, xfSetCursorName)
	e.u32(uint32(cursor))
	e.u16(uint16(len(name)))
	e.zero(2)
	e.raw([]byte(name))
	e.padTo4()
	return x.c.send(e)
}

// XFixesSelectionNotifyEvent reports a selection owner change (Subtype 0 owner set, 1 owner window destroyed, 2 owner client closed).
type XFixesSelectionNotifyEvent struct {
	Sequence                      uint16
	Subtype                       uint8
	Window, Owner                 Window
	Selection                     Atom
	Timestamp, SelectionTimestamp Timestamp
}

// XFixesCursorNotifyEvent reports that the displayed cursor changed.
type XFixesCursorNotifyEvent struct {
	Sequence     uint16
	Subtype      uint8
	Window       Window
	CursorSerial uint32
	Timestamp    Timestamp
	Name         Atom
}

func (*XFixesSelectionNotifyEvent) isEvent() {}
func (*XFixesCursorNotifyEvent) isEvent()    {}

func decodeXFixesEvent(rel uint8, raw []byte, o byteOrder) Event {
	r := &reader{b: raw, o: o}
	switch rel {
	case 0:
		return &XFixesSelectionNotifyEvent{Sequence: r.u16(2), Subtype: r.u8(1), Window: Window(r.u32(4)),
			Owner: Window(r.u32(8)), Selection: Atom(r.u32(12)), Timestamp: Timestamp(r.u32(16)),
			SelectionTimestamp: Timestamp(r.u32(20))}
	case 1:
		return &XFixesCursorNotifyEvent{Sequence: r.u16(2), Subtype: r.u8(1), Window: Window(r.u32(4)),
			CursorSerial: r.u32(8), Timestamp: Timestamp(r.u32(12)), Name: Atom(r.u32(16))}
	}
	return nil
}
