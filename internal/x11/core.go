package x11

import (
	"context"
)

// WindowAttributes are the optional values of CreateWindow and
// ChangeWindowAttributes. Only the fields whose CW* bit is set in Mask are
// sent, in the protocol's order.
type WindowAttributes struct {
	Mask             uint32
	BackPixmap       Pixmap
	BackPixel        uint32
	BorderPixmap     Pixmap
	BorderPixel      uint32
	BitGravity       uint8
	WinGravity       uint8
	BackingStore     uint8
	BackingPlanes    uint32
	BackingPixel     uint32
	OverrideRedirect bool
	SaveUnder        bool
	EventMask        uint32
	DontPropagate    uint32
	Colormap         Colormap
	Cursor           Cursor
}

func (a *WindowAttributes) encode(e *encoder) {
	vals := [...]uint32{uint32(a.BackPixmap), a.BackPixel, uint32(a.BorderPixmap), a.BorderPixel,
		uint32(a.BitGravity), uint32(a.WinGravity), uint32(a.BackingStore), a.BackingPlanes, a.BackingPixel,
		b2u(a.OverrideRedirect), b2u(a.SaveUnder), a.EventMask, a.DontPropagate, uint32(a.Colormap), uint32(a.Cursor)}
	for i, v := range vals {
		if a.Mask&(1<<uint(i)) != 0 {
			e.u32(v)
		}
	}
}

func b2u(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}

// CreateWindowParams are the arguments of CreateWindow. A zero Class is
// InputOutput and a zero Visual is copied from the parent; Depth 0 copies the parent's.
type CreateWindowParams struct {
	Depth         uint8
	Parent        Window
	X, Y          int16
	Width, Height uint16
	BorderWidth   uint16
	Class         uint16
	Visual        VisualID
	Attrs         WindowAttributes
}

// CreateWindow creates window id (from NewWindowID).
func (c *Conn) CreateWindow(id Window, p CreateWindowParams) error {
	if p.Class == 0 {
		p.Class = InputOutput
	}
	e := newRequest(c.o, opCreateWindow, p.Depth)
	e.u32(uint32(id))
	e.u32(uint32(p.Parent))
	e.i16(p.X)
	e.i16(p.Y)
	e.u16(p.Width)
	e.u16(p.Height)
	e.u16(p.BorderWidth)
	e.u16(p.Class)
	e.u32(uint32(p.Visual))
	e.u32(p.Attrs.Mask)
	p.Attrs.encode(e)
	return c.send(e)
}

// ChangeWindowAttributes changes the attributes selected by a.Mask.
func (c *Conn) ChangeWindowAttributes(w Window, a WindowAttributes) error {
	e := newRequest(c.o, opChangeWindowAttributes, 0)
	e.u32(uint32(w))
	e.u32(a.Mask)
	a.encode(e)
	return c.send(e)
}

// WindowAttributesReply is the reply of GetWindowAttributes.
type WindowAttributesReply struct {
	BackingStore                 uint8
	Visual                       VisualID
	Class                        uint16
	BitGravity, WinGravity       uint8
	BackingPlanes, BackingPixel  uint32
	SaveUnder, MapIsInstalled    bool
	MapState                     uint8
	OverrideRedirect             bool
	Colormap                     Colormap
	AllEventMasks, YourEventMask uint32
	DoNotPropagateMask           uint16
}

// GetWindowAttributes returns a window's attributes.
func (c *Conn) GetWindowAttributes(ctx context.Context, w Window) (*WindowAttributesReply, error) {
	e := newRequest(c.o, opGetWindowAttributes, 0)
	e.u32(uint32(w))
	r, err := c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	d := &reader{b: r.Data, o: c.o}
	out := &WindowAttributesReply{BackingStore: d.u8(1), Visual: VisualID(d.u32(8)), Class: d.u16(12),
		BitGravity: d.u8(14), WinGravity: d.u8(15), BackingPlanes: d.u32(16), BackingPixel: d.u32(20),
		SaveUnder: d.u8(24) != 0, MapIsInstalled: d.u8(25) != 0, MapState: d.u8(26), OverrideRedirect: d.u8(27) != 0,
		Colormap: Colormap(d.u32(28)), AllEventMasks: d.u32(32), YourEventMask: d.u32(36), DoNotPropagateMask: d.u16(40)}
	return out, d.err("GetWindowAttributes")
}

// DestroyWindow destroys a window and its children.
func (c *Conn) DestroyWindow(w Window) error { return c.winReq(opDestroyWindow, w) }

// MapWindow maps a window, making it visible once its ancestors are.
func (c *Conn) MapWindow(w Window) error { return c.winReq(opMapWindow, w) }

// UnmapWindow unmaps a window.
func (c *Conn) UnmapWindow(w Window) error { return c.winReq(opUnmapWindow, w) }

func (c *Conn) winReq(op uint8, w Window) error {
	e := newRequest(c.o, op, 0)
	e.u32(uint32(w))
	return c.send(e)
}

// ReparentWindow moves w under parent at (x, y).
func (c *Conn) ReparentWindow(w, parent Window, x, y int16) error {
	e := newRequest(c.o, opReparentWindow, 0)
	e.u32(uint32(w))
	e.u32(uint32(parent))
	e.i16(x)
	e.i16(y)
	return c.send(e)
}

// WindowConfig is the argument of ConfigureWindow; only fields whose Config*
// bit is in Mask are sent.
type WindowConfig struct {
	Mask          uint16
	X, Y          int32
	Width, Height uint32
	BorderWidth   uint32
	Sibling       Window
	StackMode     uint8
}

// ConfigureWindow moves, resizes or restacks a window.
func (c *Conn) ConfigureWindow(w Window, cfg WindowConfig) error {
	e := newRequest(c.o, opConfigureWindow, 0)
	e.u32(uint32(w))
	e.u16(cfg.Mask)
	e.u16(0)
	vals := [...]uint32{uint32(cfg.X), uint32(cfg.Y), cfg.Width, cfg.Height, cfg.BorderWidth, uint32(cfg.Sibling), uint32(cfg.StackMode)}
	for i, v := range vals {
		if cfg.Mask&(1<<uint(i)) != 0 {
			e.u32(v)
		}
	}
	return c.send(e)
}

// Geometry is the reply of GetGeometry.
type Geometry struct {
	Depth         uint8
	Root          Window
	X, Y          int16
	Width, Height uint16
	BorderWidth   uint16
}

// GetGeometry returns the geometry of a drawable.
func (c *Conn) GetGeometry(ctx context.Context, d Drawable) (*Geometry, error) {
	e := newRequest(c.o, opGetGeometry, 0)
	e.u32(uint32(d))
	r, err := c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: c.o}
	g := &Geometry{Depth: p.u8(1), Root: Window(p.u32(8)), X: p.i16(12), Y: p.i16(14),
		Width: p.u16(16), Height: p.u16(18), BorderWidth: p.u16(20)}
	return g, p.err("GetGeometry")
}

// Tree is the reply of QueryTree.
type Tree struct {
	Root, Parent Window
	Children     []Window
}

// QueryTree returns a window's root, parent and children.
func (c *Conn) QueryTree(ctx context.Context, w Window) (*Tree, error) {
	e := newRequest(c.o, opQueryTree, 0)
	e.u32(uint32(w))
	r, err := c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: c.o}
	t := &Tree{Root: Window(p.u32(8)), Parent: Window(p.u32(12))}
	for _, id := range p.u32s(32, int(p.u16(16))) {
		t.Children = append(t.Children, Window(id))
	}
	return t, p.err("QueryTree")
}

// InternAtom returns the atom for a name, creating it unless onlyIfExists is
// set, in which case a missing atom is returned as 0 (None).
func (c *Conn) InternAtom(ctx context.Context, name string, onlyIfExists bool) (Atom, error) {
	if len(name) > 0xffff {
		return 0, &ProtocolError{What: "atom name too long"}
	}
	e := newRequest(c.o, opInternAtom, uint8(b2u(onlyIfExists)))
	e.u16(uint16(len(name)))
	e.u16(0)
	e.raw([]byte(name))
	r, err := c.call(ctx, e)
	if err != nil {
		return 0, err
	}
	p := &reader{b: r.Data, o: c.o}
	a := Atom(p.u32(8))
	return a, p.err("InternAtom")
}

// GetAtomName returns the name of an atom.
func (c *Conn) GetAtomName(ctx context.Context, a Atom) (string, error) {
	e := newRequest(c.o, opGetAtomName, 0)
	e.u32(uint32(a))
	r, err := c.call(ctx, e)
	if err != nil {
		return "", err
	}
	p := &reader{b: r.Data, o: c.o}
	s := string(p.slice(32, int(p.u16(8))))
	return s, p.err("GetAtomName")
}

// ChangeProperty sets, prepends to or appends to a property. format is 8, 16
// or 32; data holds the items in the connection's byte order (use the Pack
// helpers). The number of items is derived from len(data).
func (c *Conn) ChangeProperty(mode uint8, w Window, property, typ Atom, format uint8, data []byte) error {
	if format != 8 && format != 16 && format != 32 {
		return &ProtocolError{What: "property format must be 8, 16 or 32"}
	}
	if len(data)%(int(format)/8) != 0 {
		return &ProtocolError{What: "property data is not a whole number of items"}
	}
	e := newRequest(c.o, opChangeProperty, mode)
	e.u32(uint32(w))
	e.u32(uint32(property))
	e.u32(uint32(typ))
	e.u8(format)
	e.zero(3)
	e.u32(uint32(len(data) / (int(format) / 8)))
	e.raw(data)
	return c.send(e)
}

// SetPropertyString replaces a STRING-typed or UTF8_STRING-typed property with text.
func (c *Conn) SetPropertyString(w Window, property, typ Atom, text string) error {
	return c.ChangeProperty(PropModeReplace, w, property, typ, 8, []byte(text))
}

// SetPropertyAtoms replaces a property with a list of atoms (type ATOM).
func (c *Conn) SetPropertyAtoms(w Window, property Atom, atoms ...Atom) error {
	return c.ChangeProperty(PropModeReplace, w, property, AtomAtom, 32, c.PackUint32s(func(yield func(uint32) bool) {
		for _, a := range atoms {
			if !yield(uint32(a)) {
				return
			}
		}
	}))
}

// PackUint32s encodes values as format-32 property data in the connection's byte order.
func (c *Conn) PackUint32s(seq func(yield func(uint32) bool)) []byte {
	var b []byte
	seq(func(v uint32) bool { b = c.o.AppendUint32(b, v); return true })
	return b
}

// DeleteProperty removes a property.
func (c *Conn) DeleteProperty(w Window, property Atom) error {
	e := newRequest(c.o, opDeleteProperty, 0)
	e.u32(uint32(w))
	e.u32(uint32(property))
	return c.send(e)
}

// Property is the reply of GetProperty. Value is in the connection's byte
// order; Format 0 means the property does not exist.
type Property struct {
	Format     uint8
	Type       Atom
	BytesAfter uint32
	Items      uint32
	Value      []byte
}

// GetProperty reads length32 4-byte units of a property from offset32 (in
// 4-byte units). typ may be 0 for any type. With del set, the property is
// deleted when everything was read.
func (c *Conn) GetProperty(ctx context.Context, w Window, property, typ Atom, offset32, length32 uint32, del bool) (*Property, error) {
	e := newRequest(c.o, opGetProperty, uint8(b2u(del)))
	e.u32(uint32(w))
	e.u32(uint32(property))
	e.u32(uint32(typ))
	e.u32(offset32)
	e.u32(length32)
	r, err := c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: c.o}
	out := &Property{Format: p.u8(1), Type: Atom(p.u32(8)), BytesAfter: p.u32(12), Items: p.u32(16)}
	if out.Format != 0 {
		if out.Format != 8 && out.Format != 16 && out.Format != 32 {
			return nil, &ProtocolError{What: "GetProperty: bad format"}
		}
		n := uint64(out.Items) * uint64(out.Format) / 8
		if n > uint64(len(r.Data)) {
			return nil, &ProtocolError{What: "GetProperty: item count exceeds the reply"}
		}
		out.Value = p.slice(32, int(n))
	}
	return out, p.err("GetProperty")
}

// ListProperties returns the atoms of a window's properties.
func (c *Conn) ListProperties(ctx context.Context, w Window) ([]Atom, error) {
	e := newRequest(c.o, opListProperties, 0)
	e.u32(uint32(w))
	r, err := c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: c.o}
	var out []Atom
	for _, a := range p.u32s(32, int(p.u16(8))) {
		out = append(out, Atom(a))
	}
	return out, p.err("ListProperties")
}

// SetSelectionOwner makes owner (or None) the owner of a selection.
func (c *Conn) SetSelectionOwner(owner Window, selection Atom, t Timestamp) error {
	e := newRequest(c.o, opSetSelectionOwner, 0)
	e.u32(uint32(owner))
	e.u32(uint32(selection))
	e.u32(uint32(t))
	return c.send(e)
}

// GetSelectionOwner returns a selection's owner, or None.
func (c *Conn) GetSelectionOwner(ctx context.Context, selection Atom) (Window, error) {
	e := newRequest(c.o, opGetSelectionOwner, 0)
	e.u32(uint32(selection))
	r, err := c.call(ctx, e)
	if err != nil {
		return 0, err
	}
	p := &reader{b: r.Data, o: c.o}
	w := Window(p.u32(8))
	return w, p.err("GetSelectionOwner")
}

// ConvertSelection asks the selection owner to convert it to target and store it in property.
func (c *Conn) ConvertSelection(requestor Window, selection, target, property Atom, t Timestamp) error {
	e := newRequest(c.o, opConvertSelection, 0)
	e.u32(uint32(requestor))
	e.u32(uint32(selection))
	e.u32(uint32(target))
	e.u32(uint32(property))
	e.u32(uint32(t))
	return c.send(e)
}

// SendEvent sends a 32-byte event message to a window. event must be exactly
// 32 bytes in the connection's byte order; use ClientMessage for the usual case.
func (c *Conn) SendEvent(propagate bool, dest Window, mask uint32, event []byte) error {
	if len(event) != 32 {
		return &ProtocolError{What: "SendEvent: event must be 32 bytes"}
	}
	e := newRequest(c.o, opSendEvent, uint8(b2u(propagate)))
	e.u32(uint32(dest))
	e.u32(mask)
	e.raw(event)
	return c.send(e)
}

// SendClientMessage sends a ClientMessage event with a format-32 payload of up to five words.
func (c *Conn) SendClientMessage(dest Window, mask uint32, window Window, typ Atom, data ...uint32) error {
	if len(data) > 5 {
		return &ProtocolError{What: "ClientMessage carries at most five 32-bit words"}
	}
	ev := make([]byte, 0, 32)
	ev = append(ev, evClientMessage, 32)
	ev = c.o.AppendUint16(ev, 0)
	ev = c.o.AppendUint32(ev, uint32(window))
	ev = c.o.AppendUint32(ev, uint32(typ))
	for i := range 5 {
		var v uint32
		if i < len(data) {
			v = data[i]
		}
		ev = c.o.AppendUint32(ev, v)
	}
	return c.SendEvent(false, dest, mask, ev)
}

// GrabPointer grabs the pointer; it returns the status (0 success).
func (c *Conn) GrabPointer(ctx context.Context, grabWindow Window, ownerEvents bool, eventMask uint16, pointerAsync, keyboardAsync bool, confineTo Window, cursor Cursor, t Timestamp) (uint8, error) {
	e := newRequest(c.o, opGrabPointer, uint8(b2u(ownerEvents)))
	e.u32(uint32(grabWindow))
	e.u16(eventMask)
	e.u8(uint8(b2u(pointerAsync)))
	e.u8(uint8(b2u(keyboardAsync)))
	e.u32(uint32(confineTo))
	e.u32(uint32(cursor))
	e.u32(uint32(t))
	r, err := c.call(ctx, e)
	if err != nil {
		return 0, err
	}
	return r.Data[1], nil
}

// UngrabPointer releases a pointer grab.
func (c *Conn) UngrabPointer(t Timestamp) error {
	e := newRequest(c.o, opUngrabPointer, 0)
	e.u32(uint32(t))
	return c.send(e)
}

// GrabKeyboard grabs the keyboard; it returns the status (0 success).
func (c *Conn) GrabKeyboard(ctx context.Context, grabWindow Window, ownerEvents, pointerAsync, keyboardAsync bool, t Timestamp) (uint8, error) {
	e := newRequest(c.o, opGrabKeyboard, uint8(b2u(ownerEvents)))
	e.u32(uint32(grabWindow))
	e.u32(uint32(t))
	e.u8(uint8(b2u(pointerAsync)))
	e.u8(uint8(b2u(keyboardAsync)))
	e.zero(2)
	r, err := c.call(ctx, e)
	if err != nil {
		return 0, err
	}
	return r.Data[1], nil
}

// UngrabKeyboard releases a keyboard grab.
func (c *Conn) UngrabKeyboard(t Timestamp) error {
	e := newRequest(c.o, opUngrabKeyboard, 0)
	e.u32(uint32(t))
	return c.send(e)
}

// PointerState is the reply of QueryPointer.
type PointerState struct {
	SameScreen   bool
	Root, Child  Window
	RootX, RootY int16
	WinX, WinY   int16
	Mask         uint16
}

// QueryPointer returns the pointer position relative to the root and to w.
func (c *Conn) QueryPointer(ctx context.Context, w Window) (*PointerState, error) {
	e := newRequest(c.o, opQueryPointer, 0)
	e.u32(uint32(w))
	r, err := c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: c.o}
	s := &PointerState{SameScreen: p.u8(1) != 0, Root: Window(p.u32(8)), Child: Window(p.u32(12)),
		RootX: p.i16(16), RootY: p.i16(18), WinX: p.i16(20), WinY: p.i16(22), Mask: p.u16(24)}
	return s, p.err("QueryPointer")
}

// TranslateCoordinates converts a point from src's to dst's coordinates.
func (c *Conn) TranslateCoordinates(ctx context.Context, src, dst Window, x, y int16) (child Window, dx, dy int16, same bool, err error) {
	e := newRequest(c.o, opTranslateCoordinates, 0)
	e.u32(uint32(src))
	e.u32(uint32(dst))
	e.i16(x)
	e.i16(y)
	r, err := c.call(ctx, e)
	if err != nil {
		return
	}
	p := &reader{b: r.Data, o: c.o}
	child, dx, dy, same = Window(p.u32(8)), p.i16(12), p.i16(14), p.u8(1) != 0
	err = p.err("TranslateCoordinates")
	return
}

// WarpPointer moves the pointer. A zero src means unconditional.
func (c *Conn) WarpPointer(src, dst Window, srcX, srcY int16, srcW, srcH uint16, dstX, dstY int16) error {
	e := newRequest(c.o, opWarpPointer, 0)
	e.u32(uint32(src))
	e.u32(uint32(dst))
	e.i16(srcX)
	e.i16(srcY)
	e.u16(srcW)
	e.u16(srcH)
	e.i16(dstX)
	e.i16(dstY)
	return c.send(e)
}

// SetInputFocus sets the keyboard focus; revert is a RevertTo* value.
func (c *Conn) SetInputFocus(focus Window, revert uint8, t Timestamp) error {
	e := newRequest(c.o, opSetInputFocus, revert)
	e.u32(uint32(focus))
	e.u32(uint32(t))
	return c.send(e)
}

// GetInputFocus returns the focus window and revert mode.
func (c *Conn) GetInputFocus(ctx context.Context) (Window, uint8, error) {
	r, err := c.call(ctx, newRequest(c.o, opGetInputFocus, 0))
	if err != nil {
		return 0, 0, err
	}
	p := &reader{b: r.Data, o: c.o}
	w, rv := Window(p.u32(8)), p.u8(1)
	return w, rv, p.err("GetInputFocus")
}

// CreatePixmap creates a pixmap of the given depth.
func (c *Conn) CreatePixmap(id Pixmap, depth uint8, d Drawable, width, height uint16) error {
	e := newRequest(c.o, opCreatePixmap, depth)
	e.u32(uint32(id))
	e.u32(uint32(d))
	e.u16(width)
	e.u16(height)
	return c.send(e)
}

// FreePixmap releases a pixmap.
func (c *Conn) FreePixmap(id Pixmap) error {
	e := newRequest(c.o, opFreePixmap, 0)
	e.u32(uint32(id))
	return c.send(e)
}

// GCValues are the optional values of CreateGC and ChangeGC; only fields
// whose GC* bit is in Mask are sent.
type GCValues struct {
	Mask                 uint32
	Function             uint8
	PlaneMask            uint32
	Foreground           uint32
	Background           uint32
	LineWidth            uint16
	LineStyle, CapStyle  uint8
	JoinStyle, FillStyle uint8
	FillRule             uint8
	Tile, Stipple        Pixmap
	TSXOrigin, TSYOrigin int16
	Font                 uint32
	SubwindowMode        uint8
	GraphicsExposures    bool
	ClipXOrigin          int16
	ClipYOrigin          int16
	ClipMask             Pixmap
	DashOffset           uint16
	DashList             uint8
	ArcMode              uint8
}

func (g *GCValues) encode(e *encoder) {
	vals := [...]uint32{uint32(g.Function), g.PlaneMask, g.Foreground, g.Background, uint32(g.LineWidth),
		uint32(g.LineStyle), uint32(g.CapStyle), uint32(g.JoinStyle), uint32(g.FillStyle), uint32(g.FillRule),
		uint32(g.Tile), uint32(g.Stipple), uint32(uint16(g.TSXOrigin)), uint32(uint16(g.TSYOrigin)), g.Font,
		uint32(g.SubwindowMode), b2u(g.GraphicsExposures), uint32(uint16(g.ClipXOrigin)), uint32(uint16(g.ClipYOrigin)),
		uint32(g.ClipMask), uint32(g.DashOffset), uint32(g.DashList), uint32(g.ArcMode)}
	for i, v := range vals {
		if g.Mask&(1<<uint(i)) != 0 {
			e.u32(v)
		}
	}
}

// CreateGC creates a graphics context for drawing on d's screen and depth.
func (c *Conn) CreateGC(id GC, d Drawable, v GCValues) error {
	e := newRequest(c.o, opCreateGC, 0)
	e.u32(uint32(id))
	e.u32(uint32(d))
	e.u32(v.Mask)
	v.encode(e)
	return c.send(e)
}

// ChangeGC changes the values selected by v.Mask.
func (c *Conn) ChangeGC(id GC, v GCValues) error {
	e := newRequest(c.o, opChangeGC, 0)
	e.u32(uint32(id))
	e.u32(v.Mask)
	v.encode(e)
	return c.send(e)
}

// FreeGC releases a graphics context.
func (c *Conn) FreeGC(id GC) error {
	e := newRequest(c.o, opFreeGC, 0)
	e.u32(uint32(id))
	return c.send(e)
}

// ClearArea clears a window area to its background; zero width or height extends to the edge.
func (c *Conn) ClearArea(w Window, x, y int16, width, height uint16, exposures bool) error {
	e := newRequest(c.o, opClearArea, uint8(b2u(exposures)))
	e.u32(uint32(w))
	e.i16(x)
	e.i16(y)
	e.u16(width)
	e.u16(height)
	return c.send(e)
}

// CopyArea copies a rectangle between drawables of the same depth.
func (c *Conn) CopyArea(src, dst Drawable, gc GC, sx, sy, dx, dy int16, width, height uint16) error {
	e := newRequest(c.o, opCopyArea, 0)
	e.u32(uint32(src))
	e.u32(uint32(dst))
	e.u32(uint32(gc))
	e.i16(sx)
	e.i16(sy)
	e.i16(dx)
	e.i16(dy)
	e.u16(width)
	e.u16(height)
	return c.send(e)
}

// Rectangle is a rectangle in drawable coordinates.
type Rectangle struct {
	X, Y          int16
	Width, Height uint16
}

// PolyFillRectangle fills rectangles with the GC's foreground.
func (c *Conn) PolyFillRectangle(d Drawable, gc GC, rects ...Rectangle) error {
	e := newRequest(c.o, opPolyFillRectangle, 0)
	e.u32(uint32(d))
	e.u32(uint32(gc))
	for _, r := range rects {
		e.i16(r.X)
		e.i16(r.Y)
		e.u16(r.Width)
		e.u16(r.Height)
	}
	return c.send(e)
}

// PutImage sends an image to a drawable. data is ZPixmap rows (format
// ImageZPixmap) padded as the server's pixmap format for depth requires.
// Large images use BIG-REQUESTS; an image over the server's limit returns
// ErrRequestTooLarge, and the caller should send it in bands or use shared memory.
func (c *Conn) PutImage(format uint8, d Drawable, gc GC, width, height uint16, dstX, dstY int16, leftPad, depth uint8, data []byte) error {
	e := newRequest(c.o, opPutImage, format)
	e.u32(uint32(d))
	e.u32(uint32(gc))
	e.u16(width)
	e.u16(height)
	e.i16(dstX)
	e.i16(dstY)
	e.u8(leftPad)
	e.u8(depth)
	e.zero(2)
	e.raw(data)
	return c.send(e)
}

// Image is the reply of GetImage.
type Image struct {
	Depth  uint8
	Visual VisualID
	Data   []byte
}

// GetImage reads a rectangle of a drawable as ZPixmap (format ImageZPixmap)
// or XY data. planeMask 0xffffffff selects all planes.
func (c *Conn) GetImage(ctx context.Context, format uint8, d Drawable, x, y int16, width, height uint16, planeMask uint32) (*Image, error) {
	e := newRequest(c.o, opGetImage, format)
	e.u32(uint32(d))
	e.i16(x)
	e.i16(y)
	e.u16(width)
	e.u16(height)
	e.u32(planeMask)
	r, err := c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: c.o}
	return &Image{Depth: p.u8(1), Visual: VisualID(p.u32(8)), Data: r.Data[32:]}, p.err("GetImage")
}

// CreateColormap creates a colormap for a visual; alloc 0 is AllocNone (TrueColor).
func (c *Conn) CreateColormap(id Colormap, alloc uint8, w Window, visual VisualID) error {
	e := newRequest(c.o, opCreateColormap, alloc)
	e.u32(uint32(id))
	e.u32(uint32(w))
	e.u32(uint32(visual))
	return c.send(e)
}

// FreeColormap releases a colormap.
func (c *Conn) FreeColormap(id Colormap) error {
	e := newRequest(c.o, opFreeColormap, 0)
	e.u32(uint32(id))
	return c.send(e)
}

// FreeCursor releases a cursor.
func (c *Conn) FreeCursor(id Cursor) error {
	e := newRequest(c.o, opFreeCursor, 0)
	e.u32(uint32(id))
	return c.send(e)
}

// ListExtensions returns the names of the server's extensions.
func (c *Conn) ListExtensions(ctx context.Context) ([]string, error) {
	r, err := c.call(ctx, newRequest(c.o, opListExtensions, 0))
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: c.o}
	n := int(p.u8(1))
	off := 32
	out := make([]string, 0, n)
	for range n {
		l := int(p.u8(off))
		out = append(out, string(p.slice(off+1, l)))
		off += 1 + l
		if p.bad {
			break
		}
	}
	return out, p.err("ListExtensions")
}

// KeyboardMapping is the reply of GetKeyboardMapping: KeysymsPerKeycode
// keysyms for each keycode from the first requested.
type KeyboardMapping struct {
	KeysymsPerKeycode int
	Keysyms           []uint32
}

// GetKeyboardMapping returns the keysyms of count keycodes from first.
func (c *Conn) GetKeyboardMapping(ctx context.Context, first KeyCode, count uint8) (*KeyboardMapping, error) {
	e := newRequest(c.o, opGetKeyboardMapping, 0)
	e.u8(uint8(first))
	e.u8(count)
	e.zero(2)
	r, err := c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: c.o}
	m := &KeyboardMapping{KeysymsPerKeycode: int(p.u8(1))}
	m.Keysyms = p.u32s(32, int(p.u32(4)))
	return m, p.err("GetKeyboardMapping")
}

// GetModifierMapping returns the keycodes of the eight modifiers, n each.
func (c *Conn) GetModifierMapping(ctx context.Context) (perModifier int, keycodes []KeyCode, err error) {
	r, err := c.call(ctx, newRequest(c.o, opGetModifierMapping, 0))
	if err != nil {
		return 0, nil, err
	}
	p := &reader{b: r.Data, o: c.o}
	perModifier = int(p.u8(1))
	for _, b := range p.slice(32, 8*perModifier) {
		keycodes = append(keycodes, KeyCode(b))
	}
	return perModifier, keycodes, p.err("GetModifierMapping")
}

// Bell rings the keyboard bell; percent is -100..100.
func (c *Conn) Bell(percent int8) error {
	return c.send(newRequest(c.o, opBell, uint8(percent)))
}

// NoOperation sends a request the server ignores; length extra words of padding follow.
func (c *Conn) NoOperation() error { return c.send(newRequest(c.o, opNoOperation, 0)) }
