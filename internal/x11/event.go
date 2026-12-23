package x11

import (
	"encoding/binary"
)

// Event is a message from the server that is not a reply: a core event, an
// extension event, or an *Error for a request that expects no reply. Switch
// on the concrete type. Events this package does not decode arrive as
// *UnknownEvent with their bytes.
type Event interface{ isEvent() }

// Core event codes.
const (
	evKeyPress         = 2
	evKeyRelease       = 3
	evButtonPress      = 4
	evButtonRelease    = 5
	evMotionNotify     = 6
	evEnterNotify      = 7
	evLeaveNotify      = 8
	evFocusIn          = 9
	evFocusOut         = 10
	evKeymapNotify     = 11
	evExpose           = 12
	evVisibilityNotify = 15
	evCreateNotify     = 16
	evDestroyNotify    = 17
	evUnmapNotify      = 18
	evMapNotify        = 19
	evMapRequest       = 20
	evReparentNotify   = 21
	evConfigureNotify  = 22
	evConfigureRequest = 23
	evPropertyNotify   = 28
	evSelectionClear   = 29
	evSelectionRequest = 30
	evSelectionNotify  = 31
	evClientMessage    = 33
	evMappingNotify    = 34
	evGenericEvent     = 35
)

// UnknownEvent carries an event this package does not decode.
type UnknownEvent struct {
	Code uint8 // event code with the SendEvent bit removed
	Raw  []byte
}

func (*UnknownEvent) isEvent() {}

// KeyEvent is a KeyPress or KeyRelease from core input.
type KeyEvent struct {
	Release                      bool
	Sequence                     uint16
	SentByClient                 bool // sent with SendEvent rather than by the server
	Keycode                      KeyCode
	Time                         Timestamp
	Root, Event, Child           Window
	RootX, RootY, EventX, EventY int16
	State                        uint16
	SameScreen                   bool
}

// ButtonEvent is a ButtonPress or ButtonRelease from core input.
type ButtonEvent struct {
	Release                      bool
	Sequence                     uint16
	SentByClient                 bool
	Button                       uint8
	Time                         Timestamp
	Root, Event, Child           Window
	RootX, RootY, EventX, EventY int16
	State                        uint16
	SameScreen                   bool
}

// MotionEvent is a MotionNotify from core input.
type MotionEvent struct {
	Sequence                     uint16
	SentByClient                 bool
	Hint                         bool // the server sent a motion hint; ask with QueryPointer
	Time                         Timestamp
	Root, Event, Child           Window
	RootX, RootY, EventX, EventY int16
	State                        uint16
	SameScreen                   bool
}

// CrossingEvent is an EnterNotify or LeaveNotify.
type CrossingEvent struct {
	Leave                        bool
	Sequence                     uint16
	SentByClient                 bool
	Detail                       uint8 // 0 ancestor, 1 virtual, 2 inferior, 3 nonlinear, 4 nonlinear virtual
	Time                         Timestamp
	Root, Event, Child           Window
	RootX, RootY, EventX, EventY int16
	State                        uint16
	Mode                         uint8 // 0 normal, 1 grab, 2 ungrab
	SameScreen, Focus            bool
}

// FocusEvent is a FocusIn or FocusOut.
type FocusEvent struct {
	Out          bool
	Sequence     uint16
	SentByClient bool
	Detail       uint8
	Event        Window
	Mode         uint8
}

// ExposeEvent asks the client to redraw a region. Count is the number of
// Expose events still to come for the same window; redraw when it is 0.
type ExposeEvent struct {
	Sequence            uint16
	SentByClient        bool
	Window              Window
	X, Y, Width, Height uint16
	Count               uint16
}

// VisibilityEvent reports a change of window visibility (0 unobscured, 1 partly, 2 fully obscured).
type VisibilityEvent struct {
	Sequence     uint16
	SentByClient bool
	Window       Window
	State        uint8
}

// CreateNotifyEvent reports a created child window.
type CreateNotifyEvent struct {
	Sequence                   uint16
	SentByClient               bool
	Parent, Window             Window
	X, Y                       int16
	Width, Height, BorderWidth uint16
	OverrideRedirect           bool
}

// DestroyNotifyEvent reports a destroyed window.
type DestroyNotifyEvent struct {
	Sequence      uint16
	SentByClient  bool
	Event, Window Window
}

// UnmapNotifyEvent reports an unmapped window.
type UnmapNotifyEvent struct {
	Sequence      uint16
	SentByClient  bool
	Event, Window Window
	FromConfigure bool
}

// MapNotifyEvent reports a mapped window.
type MapNotifyEvent struct {
	Sequence         uint16
	SentByClient     bool
	Event, Window    Window
	OverrideRedirect bool
}

// MapRequestEvent is a window manager's notice that a client asked to map a window.
type MapRequestEvent struct {
	Sequence       uint16
	SentByClient   bool
	Parent, Window Window
}

// ReparentNotifyEvent reports a window moved to a new parent. A window
// manager adding decorations produces it.
type ReparentNotifyEvent struct {
	Sequence              uint16
	SentByClient          bool
	Event, Window, Parent Window
	X, Y                  int16
	OverrideRedirect      bool
}

// ConfigureNotifyEvent reports a window's new geometry. X and Y are relative
// to the parent, or to the root for a synthetic event from a window manager.
type ConfigureNotifyEvent struct {
	Sequence                    uint16
	SentByClient                bool
	Event, Window, AboveSibling Window
	X, Y                        int16
	Width, Height, BorderWidth  uint16
	OverrideRedirect            bool
}

// ConfigureRequestEvent is a window manager's notice that a client asked to
// reconfigure a window. ValueMask holds the Config* bits that were requested.
type ConfigureRequestEvent struct {
	Sequence                   uint16
	SentByClient               bool
	StackMode                  uint8
	Parent, Window, Sibling    Window
	X, Y                       int16
	Width, Height, BorderWidth uint16
	ValueMask                  uint16
}

// PropertyNotifyEvent reports a changed or deleted property.
type PropertyNotifyEvent struct {
	Sequence     uint16
	SentByClient bool
	Window       Window
	Atom         Atom
	Time         Timestamp
	Deleted      bool
}

// SelectionClearEvent tells a selection owner it lost the selection.
type SelectionClearEvent struct {
	Sequence     uint16
	SentByClient bool
	Time         Timestamp
	Owner        Window
	Selection    Atom
}

// SelectionRequestEvent asks the selection owner to convert and store the selection.
type SelectionRequestEvent struct {
	Sequence                    uint16
	SentByClient                bool
	Time                        Timestamp
	Owner, Requestor            Window
	Selection, Target, Property Atom
}

// SelectionNotifyEvent answers ConvertSelection. Property is None when the conversion failed.
type SelectionNotifyEvent struct {
	Sequence                    uint16
	SentByClient                bool
	Time                        Timestamp
	Requestor                   Window
	Selection, Target, Property Atom
}

// ClientMessageEvent is a message sent by another client. Data holds the 20
// payload bytes; for Format 16 and 32 they are normalised to little-endian
// (see Words16 and Words32).
type ClientMessageEvent struct {
	Sequence     uint16
	SentByClient bool
	Format       uint8
	Window       Window
	Type         Atom
	Data         [20]byte
}

// Words32 returns the payload as five 32-bit values, for Format 32.
func (e *ClientMessageEvent) Words32() [5]uint32 {
	var w [5]uint32
	for i := range w {
		w[i] = binary.LittleEndian.Uint32(e.Data[4*i:])
	}
	return w
}

// Words16 returns the payload as ten 16-bit values, for Format 16.
func (e *ClientMessageEvent) Words16() [10]uint16 {
	var w [10]uint16
	for i := range w {
		w[i] = binary.LittleEndian.Uint16(e.Data[2*i:])
	}
	return w
}

// MappingNotifyEvent reports a changed keyboard, modifier or pointer mapping
// (Request 0 modifier, 1 keyboard, 2 pointer).
type MappingNotifyEvent struct {
	Sequence     uint16
	SentByClient bool
	Request      uint8
	FirstKeycode KeyCode
	Count        uint8
}

// KeymapNotifyEvent carries the key state bit vector (keys 8..255) on window entry.
type KeymapNotifyEvent struct {
	Keys [31]byte
}

func (*KeyEvent) isEvent()              {}
func (*ButtonEvent) isEvent()           {}
func (*MotionEvent) isEvent()           {}
func (*CrossingEvent) isEvent()         {}
func (*FocusEvent) isEvent()            {}
func (*ExposeEvent) isEvent()           {}
func (*VisibilityEvent) isEvent()       {}
func (*CreateNotifyEvent) isEvent()     {}
func (*DestroyNotifyEvent) isEvent()    {}
func (*UnmapNotifyEvent) isEvent()      {}
func (*MapNotifyEvent) isEvent()        {}
func (*MapRequestEvent) isEvent()       {}
func (*ReparentNotifyEvent) isEvent()   {}
func (*ConfigureNotifyEvent) isEvent()  {}
func (*ConfigureRequestEvent) isEvent() {}
func (*PropertyNotifyEvent) isEvent()   {}
func (*SelectionClearEvent) isEvent()   {}
func (*SelectionRequestEvent) isEvent() {}
func (*SelectionNotifyEvent) isEvent()  {}
func (*ClientMessageEvent) isEvent()    {}
func (*MappingNotifyEvent) isEvent()    {}
func (*KeymapNotifyEvent) isEvent()     {}

// decodeCore decodes a 32-byte core event. The caller has already stripped
// extension events.
func decodeCore(raw []byte, o byteOrder) Event {
	r := &reader{b: raw, o: o}
	code := raw[0] & 0x7f
	sent := raw[0]&0x80 != 0
	seq := r.u16(2)
	var ev Event
	switch code {
	case evKeyPress, evKeyRelease:
		ev = &KeyEvent{Release: code == evKeyRelease, Sequence: seq, SentByClient: sent,
			Keycode: KeyCode(r.u8(1)), Time: Timestamp(r.u32(4)),
			Root: Window(r.u32(8)), Event: Window(r.u32(12)), Child: Window(r.u32(16)),
			RootX: r.i16(20), RootY: r.i16(22), EventX: r.i16(24), EventY: r.i16(26),
			State: r.u16(28), SameScreen: r.u8(30) != 0}
	case evButtonPress, evButtonRelease:
		ev = &ButtonEvent{Release: code == evButtonRelease, Sequence: seq, SentByClient: sent,
			Button: r.u8(1), Time: Timestamp(r.u32(4)),
			Root: Window(r.u32(8)), Event: Window(r.u32(12)), Child: Window(r.u32(16)),
			RootX: r.i16(20), RootY: r.i16(22), EventX: r.i16(24), EventY: r.i16(26),
			State: r.u16(28), SameScreen: r.u8(30) != 0}
	case evMotionNotify:
		ev = &MotionEvent{Sequence: seq, SentByClient: sent, Hint: r.u8(1) == 1, Time: Timestamp(r.u32(4)),
			Root: Window(r.u32(8)), Event: Window(r.u32(12)), Child: Window(r.u32(16)),
			RootX: r.i16(20), RootY: r.i16(22), EventX: r.i16(24), EventY: r.i16(26),
			State: r.u16(28), SameScreen: r.u8(30) != 0}
	case evEnterNotify, evLeaveNotify:
		f := r.u8(31)
		ev = &CrossingEvent{Leave: code == evLeaveNotify, Sequence: seq, SentByClient: sent,
			Detail: r.u8(1), Time: Timestamp(r.u32(4)),
			Root: Window(r.u32(8)), Event: Window(r.u32(12)), Child: Window(r.u32(16)),
			RootX: r.i16(20), RootY: r.i16(22), EventX: r.i16(24), EventY: r.i16(26),
			State: r.u16(28), Mode: r.u8(30), SameScreen: f&2 != 0, Focus: f&1 != 0}
	case evFocusIn, evFocusOut:
		ev = &FocusEvent{Out: code == evFocusOut, Sequence: seq, SentByClient: sent,
			Detail: r.u8(1), Event: Window(r.u32(4)), Mode: r.u8(8)}
	case evKeymapNotify:
		k := &KeymapNotifyEvent{}
		copy(k.Keys[:], raw[1:32])
		ev = k
	case evExpose:
		ev = &ExposeEvent{Sequence: seq, SentByClient: sent, Window: Window(r.u32(4)),
			X: r.u16(8), Y: r.u16(10), Width: r.u16(12), Height: r.u16(14), Count: r.u16(16)}
	case evVisibilityNotify:
		ev = &VisibilityEvent{Sequence: seq, SentByClient: sent, Window: Window(r.u32(4)), State: r.u8(8)}
	case evCreateNotify:
		ev = &CreateNotifyEvent{Sequence: seq, SentByClient: sent, Parent: Window(r.u32(4)), Window: Window(r.u32(8)),
			X: r.i16(12), Y: r.i16(14), Width: r.u16(16), Height: r.u16(18), BorderWidth: r.u16(20),
			OverrideRedirect: r.u8(22) != 0}
	case evDestroyNotify:
		ev = &DestroyNotifyEvent{Sequence: seq, SentByClient: sent, Event: Window(r.u32(4)), Window: Window(r.u32(8))}
	case evUnmapNotify:
		ev = &UnmapNotifyEvent{Sequence: seq, SentByClient: sent, Event: Window(r.u32(4)), Window: Window(r.u32(8)),
			FromConfigure: r.u8(12) != 0}
	case evMapNotify:
		ev = &MapNotifyEvent{Sequence: seq, SentByClient: sent, Event: Window(r.u32(4)), Window: Window(r.u32(8)),
			OverrideRedirect: r.u8(12) != 0}
	case evMapRequest:
		ev = &MapRequestEvent{Sequence: seq, SentByClient: sent, Parent: Window(r.u32(4)), Window: Window(r.u32(8))}
	case evReparentNotify:
		ev = &ReparentNotifyEvent{Sequence: seq, SentByClient: sent, Event: Window(r.u32(4)), Window: Window(r.u32(8)),
			Parent: Window(r.u32(12)), X: r.i16(16), Y: r.i16(18), OverrideRedirect: r.u8(20) != 0}
	case evConfigureNotify:
		ev = &ConfigureNotifyEvent{Sequence: seq, SentByClient: sent, Event: Window(r.u32(4)), Window: Window(r.u32(8)),
			AboveSibling: Window(r.u32(12)), X: r.i16(16), Y: r.i16(18), Width: r.u16(20), Height: r.u16(22),
			BorderWidth: r.u16(24), OverrideRedirect: r.u8(26) != 0}
	case evConfigureRequest:
		ev = &ConfigureRequestEvent{Sequence: seq, SentByClient: sent, StackMode: r.u8(1),
			Parent: Window(r.u32(4)), Window: Window(r.u32(8)), Sibling: Window(r.u32(12)),
			X: r.i16(16), Y: r.i16(18), Width: r.u16(20), Height: r.u16(22), BorderWidth: r.u16(24),
			ValueMask: r.u16(26)}
	case evPropertyNotify:
		ev = &PropertyNotifyEvent{Sequence: seq, SentByClient: sent, Window: Window(r.u32(4)), Atom: Atom(r.u32(8)),
			Time: Timestamp(r.u32(12)), Deleted: r.u8(16) == 1}
	case evSelectionClear:
		ev = &SelectionClearEvent{Sequence: seq, SentByClient: sent, Time: Timestamp(r.u32(4)),
			Owner: Window(r.u32(8)), Selection: Atom(r.u32(12))}
	case evSelectionRequest:
		ev = &SelectionRequestEvent{Sequence: seq, SentByClient: sent, Time: Timestamp(r.u32(4)),
			Owner: Window(r.u32(8)), Requestor: Window(r.u32(12)), Selection: Atom(r.u32(16)),
			Target: Atom(r.u32(20)), Property: Atom(r.u32(24))}
	case evSelectionNotify:
		ev = &SelectionNotifyEvent{Sequence: seq, SentByClient: sent, Time: Timestamp(r.u32(4)),
			Requestor: Window(r.u32(8)), Selection: Atom(r.u32(12)), Target: Atom(r.u32(16)), Property: Atom(r.u32(20))}
	case evClientMessage:
		m := &ClientMessageEvent{Sequence: seq, SentByClient: sent, Format: r.u8(1),
			Window: Window(r.u32(4)), Type: Atom(r.u32(8))}
		copy(m.Data[:], raw[12:32])
		if o == binary.BigEndian && m.Format != 8 {
			// Words16/Words32 read little-endian; normalise the payload.
			if m.Format == 32 {
				for i := 0; i < 20; i += 4 {
					binary.LittleEndian.PutUint32(m.Data[i:], binary.BigEndian.Uint32(raw[12+i:]))
				}
			} else if m.Format == 16 {
				for i := 0; i < 20; i += 2 {
					binary.LittleEndian.PutUint16(m.Data[i:], binary.BigEndian.Uint16(raw[12+i:]))
				}
			}
		}
		ev = m
	case evMappingNotify:
		ev = &MappingNotifyEvent{Sequence: seq, SentByClient: sent, Request: r.u8(4), FirstKeycode: KeyCode(r.u8(5)), Count: r.u8(6)}
	default:
		return &UnknownEvent{Code: code, Raw: append([]byte(nil), raw...)}
	}
	return ev
}

// decodeError decodes a 32-byte error message.
func decodeError(raw []byte, o byteOrder) *Error {
	r := &reader{b: raw, o: o}
	return &Error{Code: ErrorCode(r.u8(1)), Sequence: r.u16(2), BadValue: r.u32(4), Minor: r.u16(8), Major: r.u8(10)}
}
