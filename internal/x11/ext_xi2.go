package x11

import (
	"context"
	"math/bits"
)

// XInput2 is the XInput extension at version 2 or later: per-device pointer,
// keyboard, touch and raw events delivered as generic events.
type XInput2 struct {
	c    *Conn
	Info ExtInfo
	// Major, Minor is the version the server implements.
	Major, Minor uint16
}

// XInput2 request opcodes.
const (
	xiQueryPointer      = 40
	xiSelectEvents      = 46
	xiQueryVersion      = 47
	xiQueryDevice       = 48
	xiGetSelectedEvents = 60
)

// Pseudo device ids for event selection.
const (
	XIAllDevices       uint16 = 0
	XIAllMasterDevices uint16 = 1
)

// XI2 event types; they are also the bit numbers of an event mask.
const (
	XIDeviceChanged      uint16 = 1
	XIKeyPress           uint16 = 2
	XIKeyRelease         uint16 = 3
	XIButtonPress        uint16 = 4
	XIButtonRelease      uint16 = 5
	XIMotion             uint16 = 6
	XIEnter              uint16 = 7
	XILeave              uint16 = 8
	XIFocusIn            uint16 = 9
	XIFocusOut           uint16 = 10
	XIHierarchyChanged   uint16 = 11
	XIPropertyEvent      uint16 = 12
	XIRawKeyPress        uint16 = 13
	XIRawKeyRelease      uint16 = 14
	XIRawButtonPress     uint16 = 15
	XIRawButtonRelease   uint16 = 16
	XIRawMotion          uint16 = 17
	XITouchBegin         uint16 = 18
	XITouchUpdate        uint16 = 19
	XITouchEnd           uint16 = 20
	XITouchOwnership     uint16 = 21
	XIRawTouchBegin      uint16 = 22
	XIRawTouchUpdate     uint16 = 23
	XIRawTouchEnd        uint16 = 24
	XIGesturePinchBegin  uint16 = 27
	XIGesturePinchUpdate uint16 = 28
	XIGesturePinchEnd    uint16 = 29
	XIGestureSwipeBegin  uint16 = 30
	XIGestureSwipeUpdate uint16 = 31
	XIGestureSwipeEnd    uint16 = 32
)

// XIMask returns the event mask with the bit of each given XI2 event type set.
func XIMask(types ...uint16) uint64 {
	var m uint64
	for _, t := range types {
		if t < 64 {
			m |= 1 << t
		}
	}
	return m
}

// InitXInput2 queries XInputExtension and negotiates version 2.4 (touch and
// touchpad gestures).
// The server answers with the highest version it has, in Major and Minor.
func InitXInput2(ctx context.Context, c *Conn) (*XInput2, error) {
	info, err := c.initExt(ctx, "XInputExtension")
	if err != nil {
		return nil, err
	}
	e := newRequest(c.o, info.MajorOpcode, xiQueryVersion)
	e.u16(2)
	e.u16(4)
	r, err := c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: c.o}
	x := &XInput2{c: c, Info: info, Major: p.u16(8), Minor: p.u16(10)}
	if err := p.err("XIQueryVersion"); err != nil {
		return nil, err
	}
	if x.Major < 2 {
		return nil, ErrNoExtension
	}
	c.registerExt(&extEvents{name: "XInputExtension", major: info.MajorOpcode, first: info.FirstEvent, count: 0,
		firstError: info.FirstError, errCount: 1, ge: decodeXI2Event})
	return x, nil
}

// XIEventMask selects events from a device (XIAllDevices, XIAllMasterDevices or a device id).
type XIEventMask struct {
	Device uint16
	Mask   uint64 // bit n selects event type n, see XIMask
}

// SelectEvents selects XI2 events on a window. Selecting no events for a
// device clears its selection.
func (x *XInput2) SelectEvents(w Window, masks ...XIEventMask) error {
	e := newRequest(x.c.o, x.Info.MajorOpcode, xiSelectEvents)
	e.u32(uint32(w))
	e.u16(uint16(len(masks)))
	e.u16(0)
	for _, m := range masks {
		e.u16(m.Device)
		units := 1
		if m.Mask>>32 != 0 {
			units = 2
		}
		e.u16(uint16(units)) // mask length in 4-byte units
		// The mask is a byte array: bit n is bit n%8 of byte n/8.
		for i := range 4 * units {
			e.u8(byte(m.Mask >> (8 * i)))
		}
	}
	return x.c.send(e)
}

// GetSelectedEvents returns the masks this client selected on a window.
func (x *XInput2) GetSelectedEvents(ctx context.Context, w Window) ([]XIEventMask, error) {
	e := newRequest(x.c.o, x.Info.MajorOpcode, xiGetSelectedEvents)
	e.u32(uint32(w))
	r, err := x.c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: x.c.o}
	n := int(p.u16(8))
	var out []XIEventMask
	off := 32
	for range n {
		if p.bad {
			break
		}
		m := XIEventMask{Device: p.u16(off)}
		l := 4 * int(p.u16(off+2))
		for i, b := range p.slice(off+4, l) {
			if i < 8 {
				m.Mask |= uint64(b) << (8 * i)
			}
		}
		off += 4 + l
		out = append(out, m)
	}
	return out, p.err("XIGetSelectedEvents")
}

// XIDevice describes an input device.
type XIDevice struct {
	ID, Use, Attachment uint16
	Enabled             bool
	Name                string
	Classes             []XIClass
}

// Device use values (XIDevice.Use).
const (
	XIMasterPointer  uint16 = 1
	XIMasterKeyboard uint16 = 2
	XISlavePointer   uint16 = 3
	XISlaveKeyboard  uint16 = 4
	XIFloatingSlave  uint16 = 5
)

// XIClass is one capability of a device: *XIButtonClass, *XIKeyClass,
// *XIValuatorClass, *XIScrollClass, *XITouchClass or *XIUnknownClass.
type XIClass interface{ isXIClass() }

// XIButtonClass lists a device's buttons.
type XIButtonClass struct {
	Source     uint16
	NumButtons int
	State      []byte
	Labels     []Atom
}

// XIKeyClass lists a device's key codes.
type XIKeyClass struct {
	Source   uint16
	Keycodes []uint32
}

// XIValuatorClass describes one axis of a device.
type XIValuatorClass struct {
	Source, Number  uint16
	Label           Atom
	Min, Max, Value float64
	Resolution      uint32
	Absolute        bool
}

// XIScrollClass marks an axis as scrolling (Type 1 vertical, 2 horizontal).
type XIScrollClass struct {
	Source, Number, Type uint16
	Flags                uint32
	Increment            float64
}

// XITouchClass describes touch support (Direct reports true for a touchscreen).
type XITouchClass struct {
	Source     uint16
	Direct     bool
	NumTouches uint8
}

// XIUnknownClass is a class this package does not decode.
type XIUnknownClass struct {
	Type, Source uint16
	Raw          []byte
}

func (*XIButtonClass) isXIClass()   {}
func (*XIKeyClass) isXIClass()      {}
func (*XIValuatorClass) isXIClass() {}
func (*XIScrollClass) isXIClass()   {}
func (*XITouchClass) isXIClass()    {}
func (*XIUnknownClass) isXIClass()  {}

func fp3232(r *reader, off int) float64 {
	return float64(r.i32(off)) + float64(r.u32(off+4))/4294967296
}

func fp1616(r *reader, off int) float64 { return float64(r.i32(off)) / 65536 }

// parseXIClasses decodes n classes starting at off and returns the offset after them.
func parseXIClasses(r *reader, off, n int) ([]XIClass, int) {
	var out []XIClass
	for range n {
		typ, l, src := r.u16(off), 4*int(r.u16(off+2)), r.u16(off+4)
		if r.bad || l < 8 || !r.ok(off, l) {
			r.bad = true
			return out, off
		}
		switch typ {
		case 0:
			k := &XIKeyClass{Source: src, Keycodes: r.u32s(off+8, int(r.u16(off+6)))}
			out = append(out, k)
		case 1:
			nb := int(r.u16(off + 6))
			words := (nb + 31) / 32
			b := &XIButtonClass{Source: src, NumButtons: nb, State: r.slice(off+8, 4*words)}
			for _, a := range r.u32s(off+8+4*words, nb) {
				b.Labels = append(b.Labels, Atom(a))
			}
			out = append(out, b)
		case 2:
			out = append(out, &XIValuatorClass{Source: src, Number: r.u16(off + 6), Label: Atom(r.u32(off + 8)),
				Min: fp3232(r, off+12), Max: fp3232(r, off+20), Value: fp3232(r, off+28),
				Resolution: r.u32(off + 36), Absolute: r.u8(off+40) == 1})
		case 3:
			out = append(out, &XIScrollClass{Source: src, Number: r.u16(off + 6), Type: r.u16(off + 8),
				Flags: r.u32(off + 12), Increment: fp3232(r, off+16)})
		case 8:
			out = append(out, &XITouchClass{Source: src, Direct: r.u8(off+6) == 1, NumTouches: r.u8(off + 7)})
		default:
			out = append(out, &XIUnknownClass{Type: typ, Source: src, Raw: r.slice(off, l)})
		}
		off += l
	}
	return out, off
}

// QueryDevice lists devices; id is a device id, XIAllDevices or XIAllMasterDevices.
func (x *XInput2) QueryDevice(ctx context.Context, id uint16) ([]XIDevice, error) {
	e := newRequest(x.c.o, x.Info.MajorOpcode, xiQueryDevice)
	e.u16(id)
	e.u16(0)
	r, err := x.c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: x.c.o}
	n := int(p.u16(8))
	var out []XIDevice
	off := 32
	for range n {
		d := XIDevice{ID: p.u16(off), Use: p.u16(off + 2), Attachment: p.u16(off + 4), Enabled: p.u8(off+10) != 0}
		nc, nl := int(p.u16(off+6)), int(p.u16(off+8))
		d.Name = string(p.slice(off+12, nl))
		off += 12 + pad4(nl)
		d.Classes, off = parseXIClasses(p, off, nc)
		if p.bad {
			break
		}
		out = append(out, d)
	}
	return out, p.err("XIQueryDevice")
}

// XIPointerState is the reply of XIQueryPointer.
type XIPointerState struct {
	Root, Child  Window
	RootX, RootY float64
	WinX, WinY   float64
	SameScreen   bool
	Buttons      []byte
	Mods, Group  uint32
}

// QueryPointer returns a master pointer's position with sub-pixel precision.
func (x *XInput2) QueryPointer(ctx context.Context, w Window, device uint16) (*XIPointerState, error) {
	e := newRequest(x.c.o, x.Info.MajorOpcode, xiQueryPointer)
	e.u32(uint32(w))
	e.u16(device)
	e.u16(0)
	r, err := x.c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: x.c.o}
	s := &XIPointerState{Root: Window(p.u32(8)), Child: Window(p.u32(12)),
		RootX: fp1616(p, 16), RootY: fp1616(p, 20), WinX: fp1616(p, 24), WinY: fp1616(p, 28),
		SameScreen: p.u8(32) != 0, Mods: p.u32(48), Group: p.u32(52)}
	s.Buttons = p.slice(56, 4*int(p.u16(34)))
	return s, p.err("XIQueryPointer")
}

// XIAxis is the value of one valuator (axis).
type XIAxis struct {
	Axis  int
	Value float64
}

// XIModifiers is the modifier state of a device event.
type XIModifiers struct{ Base, Latched, Locked, Effective uint32 }

// XIGroup is the keyboard group state of a device event.
type XIGroup struct{ Base, Latched, Locked, Effective uint8 }

// XIGestureEvent is one step of a touchpad pinch or swipe (XI 2.4). DX and
// DY are the movement since the last event; Scale, relative to the start, and
// DeltaAngle, in degrees clockwise since the last event, are a pinch's.
type XIGestureEvent struct {
	Type, Device      uint16
	Sequence          uint16
	Time              Timestamp
	Fingers           uint32
	Event             Window
	EventX, EventY    float64
	DX, DY            float64
	Scale, DeltaAngle float64
	Cancelled         bool
}

// XIDeviceEvent is a key, button, motion or touch event (types XIKeyPress to
// XIMotion and XITouchBegin to XITouchEnd). Detail is the keycode, button or
// touch id. Positions have sub-pixel precision.
type XIDeviceEvent struct {
	Type, Device, Source         uint16
	Sequence                     uint16
	Time                         Timestamp
	Detail                       uint32
	Root, Event, Child           Window
	RootX, RootY, EventX, EventY float64
	Flags                        uint32
	Mods                         XIModifiers
	Group                        XIGroup
	Buttons                      []byte // bit n set when button n is down
	Valuators                    []XIAxis
}

// XIEnterEvent is an Enter, Leave, FocusIn or FocusOut event (types XIEnter to XIFocusOut).
type XIEnterEvent struct {
	Type, Device, Source         uint16
	Sequence                     uint16
	Time                         Timestamp
	Mode, Detail                 uint8
	Root, Event, Child           Window
	RootX, RootY, EventX, EventY float64
	SameScreen, Focus            bool
	Mods                         XIModifiers
	Group                        XIGroup
	Buttons                      []byte
}

// XIRawEvent is a raw key, button, motion or touch event (types XIRawKeyPress
// to XIRawMotion and XIRawTouchBegin to XIRawTouchEnd), delivered to the root
// window without regard to grabs. Valuators are the values after pointer
// acceleration; RawValues the values from the hardware.
type XIRawEvent struct {
	Type, Device, Source uint16
	Sequence             uint16
	Time                 Timestamp
	Detail               uint32
	Flags                uint32
	Valuators, RawValues []XIAxis
}

// XIHierarchyInfo describes a device in a hierarchy change.
type XIHierarchyInfo struct {
	Device, Attachment uint16
	Use                uint8
	Enabled            bool
	Flags              uint32
}

// XIHierarchyEvent reports devices added, removed, enabled or reattached.
type XIHierarchyEvent struct {
	Sequence uint16
	Device   uint16
	Time     Timestamp
	Flags    uint32
	Info     []XIHierarchyInfo
}

// XIDeviceChangedEvent reports that a device's classes changed (a different slave became active).
type XIDeviceChangedEvent struct {
	Sequence       uint16
	Device, Source uint16
	Time           Timestamp
	Reason         uint8
	Classes        []XIClass
}

// XIEvent is an XI2 event this package does not decode (property, touch
// ownership, barrier, gesture): the type, device and the whole message.
type XIEvent struct {
	Type, Device uint16
	Raw          []byte
}

func (*XIDeviceEvent) isEvent()        {}
func (*XIGestureEvent) isEvent()       {}
func (*XIEnterEvent) isEvent()         {}
func (*XIRawEvent) isEvent()           {}
func (*XIHierarchyEvent) isEvent()     {}
func (*XIDeviceChangedEvent) isEvent() {}
func (*XIEvent) isEvent()              {}

// readAxes reads the values for each bit set in the mask at maskOff
// (maskLen words) from the packed list at valOff; it returns the axes and
// the offset after the list.
func readAxes(r *reader, maskOff, maskLen, valOff int) ([]XIAxis, int) {
	if maskLen < 0 || !r.ok(maskOff, 4*maskLen) {
		r.bad = true
		return nil, valOff
	}
	var out []XIAxis
	for i := range 4 * maskLen {
		b := r.b[maskOff+i]
		for ; b != 0; b &= b - 1 {
			bit := bits.TrailingZeros8(b)
			if !r.ok(valOff, 8) {
				r.bad = true
				return out, valOff
			}
			out = append(out, XIAxis{Axis: 8*i + bit, Value: fp3232(r, valOff)})
			valOff += 8
		}
	}
	return out, valOff
}

func decodeXI2Event(raw []byte, o byteOrder) Event {
	r := &reader{b: raw, o: o}
	seq := r.u16(2)
	typ, dev := r.u16(8), r.u16(10)
	unknown := func() Event { return &XIEvent{Type: typ, Device: dev, Raw: append([]byte(nil), raw...)} }
	var ev Event
	switch typ {
	case XIGesturePinchBegin, XIGesturePinchUpdate, XIGesturePinchEnd, XIGestureSwipeBegin, XIGestureSwipeUpdate, XIGestureSwipeEnd:
		g := &XIGestureEvent{Type: typ, Device: dev, Sequence: seq, Time: Timestamp(r.u32(12)), Fingers: r.u32(16),
			Event: Window(r.u32(24)), EventX: fp1616(r, 40), EventY: fp1616(r, 44), DX: fp1616(r, 48), DY: fp1616(r, 52)}
		flags := 88
		if typ <= XIGesturePinchEnd {
			g.Scale, g.DeltaAngle, flags = fp1616(r, 64), fp1616(r, 68), 96
		}
		g.Cancelled = r.u32(flags)&1 != 0
		ev = g
	case XIKeyPress, XIKeyRelease, XIButtonPress, XIButtonRelease, XIMotion, XITouchBegin, XITouchUpdate, XITouchEnd:
		bl, vl := int(r.u16(48)), int(r.u16(50))
		d := &XIDeviceEvent{Type: typ, Device: dev, Source: r.u16(52), Sequence: seq, Time: Timestamp(r.u32(12)),
			Detail: r.u32(16), Root: Window(r.u32(20)), Event: Window(r.u32(24)), Child: Window(r.u32(28)),
			RootX: fp1616(r, 32), RootY: fp1616(r, 36), EventX: fp1616(r, 40), EventY: fp1616(r, 44),
			Flags: r.u32(56), Mods: XIModifiers{r.u32(60), r.u32(64), r.u32(68), r.u32(72)},
			Group: XIGroup{r.u8(76), r.u8(77), r.u8(78), r.u8(79)}}
		d.Buttons = r.slice(80, 4*bl)
		d.Valuators, _ = readAxes(r, 80+4*bl, vl, 80+4*bl+4*vl)
		ev = d
	case XIEnter, XILeave, XIFocusIn, XIFocusOut:
		bl := int(r.u16(50))
		ev = &XIEnterEvent{Type: typ, Device: dev, Source: r.u16(16), Sequence: seq, Time: Timestamp(r.u32(12)),
			Mode: r.u8(18), Detail: r.u8(19), Root: Window(r.u32(20)), Event: Window(r.u32(24)), Child: Window(r.u32(28)),
			RootX: fp1616(r, 32), RootY: fp1616(r, 36), EventX: fp1616(r, 40), EventY: fp1616(r, 44),
			SameScreen: r.u8(48) != 0, Focus: r.u8(49) != 0,
			Mods:    XIModifiers{r.u32(52), r.u32(56), r.u32(60), r.u32(64)},
			Group:   XIGroup{r.u8(68), r.u8(69), r.u8(70), r.u8(71)},
			Buttons: r.slice(72, 4*bl)}
	case XIRawKeyPress, XIRawKeyRelease, XIRawButtonPress, XIRawButtonRelease, XIRawMotion, XIRawTouchBegin, XIRawTouchUpdate, XIRawTouchEnd:
		vl := int(r.u16(22))
		x := &XIRawEvent{Type: typ, Device: dev, Source: r.u16(20), Sequence: seq, Time: Timestamp(r.u32(12)),
			Detail: r.u32(16), Flags: r.u32(24)}
		var next int
		x.Valuators, next = readAxes(r, 32, vl, 32+4*vl)
		// The raw values follow the transformed ones, for the same set of axes.
		for _, a := range x.Valuators {
			x.RawValues = append(x.RawValues, XIAxis{Axis: a.Axis, Value: fp3232(r, next)})
			next += 8
		}
		ev = x
	case XIHierarchyChanged:
		h := &XIHierarchyEvent{Sequence: seq, Device: dev, Time: Timestamp(r.u32(12)), Flags: r.u32(16)}
		n := int(r.u16(20))
		if n > len(raw)/12 {
			return unknown()
		}
		for i := range n {
			o := 32 + 12*i
			h.Info = append(h.Info, XIHierarchyInfo{Device: r.u16(o), Attachment: r.u16(o + 2), Use: r.u8(o + 4),
				Enabled: r.u8(o+5) != 0, Flags: r.u32(o + 8)})
		}
		ev = h
	case XIDeviceChanged:
		c := &XIDeviceChangedEvent{Sequence: seq, Device: dev, Time: Timestamp(r.u32(12)), Source: r.u16(18), Reason: r.u8(20)}
		c.Classes, _ = parseXIClasses(r, 32, int(r.u16(16)))
		ev = c
	default:
		return unknown()
	}
	if r.bad {
		return unknown()
	}
	return ev
}
