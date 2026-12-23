package x11

import (
	"context"
)

// XKB is the X Keyboard extension. This package only moves its data: the
// keyboard map arrives as the bytes of the GetMap reply for a keymap reader
// to interpret, and state changes arrive as events.
type XKB struct {
	c    *Conn
	Info ExtInfo
	// Major, Minor is the version the server implements.
	Major, Minor uint16
}

// XKB request opcodes.
const (
	xkbUseExtension   = 0
	xkbSelectEvents   = 1
	xkbGetState       = 4
	xkbGetMap         = 8
	xkbPerClientFlags = 21
)

// XKBUseCoreKbd names the core keyboard device in XKB requests.
const XKBUseCoreKbd uint16 = 0x0100

// XKB event selection bits (SelectEvents).
const (
	XKBNewKeyboardNotifyMask     uint16 = 1 << 0
	XKBMapNotifyMask             uint16 = 1 << 1
	XKBStateNotifyMask           uint16 = 1 << 2
	XKBControlsNotifyMask        uint16 = 1 << 3
	XKBIndicatorStateNotifyMask  uint16 = 1 << 4
	XKBIndicatorMapNotifyMask    uint16 = 1 << 5
	XKBNamesNotifyMask           uint16 = 1 << 6
	XKBCompatMapNotifyMask       uint16 = 1 << 7
	XKBBellNotifyMask            uint16 = 1 << 8
	XKBActionMessageMask         uint16 = 1 << 9
	XKBAccessXNotifyMask         uint16 = 1 << 10
	XKBExtensionDeviceNotifyMask uint16 = 1 << 11
)

// XKB state components for StateNotify details.
const (
	XKBModifierStateMask  uint16 = 1 << 0
	XKBGroupStateMask     uint16 = 1 << 4
	XKBAllStateComponents uint16 = 0x3fff
)

// Map component bits for GetMap's Full and Partial.
const (
	XKBKeyTypesMask       uint16 = 1 << 0
	XKBKeySymsMask        uint16 = 1 << 1
	XKBModifierMapMask    uint16 = 1 << 2
	XKBExplicitComponents uint16 = 1 << 3
	XKBKeyActionsMask     uint16 = 1 << 4
	XKBKeyBehaviorsMask   uint16 = 1 << 5
	XKBVirtualModsMask    uint16 = 1 << 6
	XKBVirtualModMapMask  uint16 = 1 << 7
	XKBAllClientInfo      uint16 = XKBKeyTypesMask | XKBKeySymsMask | XKBModifierMapMask
	XKBAllMapComponents   uint16 = 0xff
)

// Per-client flags.
const (
	// XKBDetectableAutoRepeat makes the server send KeyRelease only for real
	// releases, not for each auto-repeat.
	XKBDetectableAutoRepeat uint32 = 1 << 0
)

// InitXKB queries the XKEYBOARD extension and enables it for this client
// (UseExtension 1.0). Without it, XKB events and requests are not available.
func InitXKB(ctx context.Context, c *Conn) (*XKB, error) {
	info, err := c.initExt(ctx, "XKEYBOARD")
	if err != nil {
		return nil, err
	}
	e := newRequest(c.o, info.MajorOpcode, xkbUseExtension)
	e.u16(1)
	e.u16(0)
	r, err := c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: c.o}
	x := &XKB{c: c, Info: info, Major: p.u16(8), Minor: p.u16(10)}
	if err := p.err("XkbUseExtension"); err != nil {
		return nil, err
	}
	if p.u8(1) == 0 {
		return nil, ErrNoExtension
	}
	c.registerExt(&extEvents{name: "XKEYBOARD", major: info.MajorOpcode, first: info.FirstEvent, count: 1,
		firstError: info.FirstError, errCount: 1, decode: decodeXKBEvent})
	return x, nil
}

// XKBDetail narrows an event selection: Affect names the detail bits to
// change and Value gives their new setting.
type XKBDetail struct{ Affect, Value uint32 }

// detail field widths in bytes by event bit number; MapNotify (bit 1) has none.
var xkbDetailWidth = [12]int{2, 0, 2, 4, 4, 4, 2, 1, 1, 1, 2, 2}

// SelectEvents selects XKB events for a device (XKBUseCoreKbd). Event types
// in affectWhich are changed: those in clear are deselected, those in
// selectAll are selected with every detail, and the rest are selected with
// the narrowing given in details, indexed by event bit number (bit 0
// NewKeyboardNotify, bit 2 StateNotify, ...). affectMap and mapBits narrow
// MapNotify the same way (XKB*Mask map components).
func (x *XKB) SelectEvents(device, affectWhich, clear, selectAll, affectMap, mapBits uint16, details map[int]XKBDetail) error {
	e := newRequest(x.c.o, x.Info.MajorOpcode, xkbSelectEvents)
	e.u16(device)
	e.u16(affectWhich)
	e.u16(clear)
	e.u16(selectAll)
	e.u16(affectMap)
	e.u16(mapBits)
	need := affectWhich &^ clear &^ selectAll
	for bit := range 12 {
		w := xkbDetailWidth[bit]
		if need&(1<<uint(bit)) == 0 || w == 0 {
			continue
		}
		d := details[bit]
		for _, v := range [2]uint32{d.Affect, d.Value} {
			switch w {
			case 1:
				e.u8(uint8(v))
			case 2:
				e.u16(uint16(v))
			default:
				e.u32(v)
			}
		}
	}
	return x.c.send(e)
}

// XKBState is the reply of GetState.
type XKBState struct {
	Device                                  uint8
	Mods, BaseMods, LatchedMods, LockedMods uint8
	Group, LockedGroup                      uint8
	BaseGroup, LatchedGroup                 int16
	CompatState                             uint8
	GrabMods, CompatGrabMods                uint8
	LookupMods, CompatLookupMods            uint8
	PtrBtnState                             uint16
}

// GetState returns the keyboard state of a device.
func (x *XKB) GetState(ctx context.Context, device uint16) (*XKBState, error) {
	e := newRequest(x.c.o, x.Info.MajorOpcode, xkbGetState)
	e.u16(device)
	e.u16(0)
	r, err := x.c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: x.c.o}
	s := &XKBState{Device: p.u8(1), Mods: p.u8(8), BaseMods: p.u8(9), LatchedMods: p.u8(10), LockedMods: p.u8(11),
		Group: p.u8(12), LockedGroup: p.u8(13), BaseGroup: p.i16(14), LatchedGroup: p.i16(16),
		CompatState: p.u8(18), GrabMods: p.u8(19), CompatGrabMods: p.u8(20), LookupMods: p.u8(21),
		CompatLookupMods: p.u8(22), PtrBtnState: p.u16(24)}
	return s, p.err("XkbGetState")
}

// XKBGetMapParams selects the parts of the keyboard map to fetch. Full
// lists components wanted completely, Partial those wanted for the ranges.
type XKBGetMapParams struct {
	Device            uint16
	Full, Partial     uint16
	FirstType, NTypes uint8
	FirstKeySym       KeyCode
	NKeySyms          uint8
	FirstKeyAct       KeyCode
	NKeyActs          uint8
	FirstKeyBehavior  KeyCode
	NKeyBehaviors     uint8
	VirtualMods       uint16
	FirstKeyExplicit  KeyCode
	NKeyExplicit      uint8
	FirstModMapKey    KeyCode
	NModMapKeys       uint8
	FirstVModMapKey   KeyCode
	NVModMapKeys      uint8
}

// XKBMap is the reply of GetMap: the fixed fields that say what is
// present, and Raw, the complete reply message, whose bytes after the
// 40-byte header are the key types, symbols, actions and so on, for a
// keymap reader.
type XKBMap struct {
	Device                 uint8
	MinKeyCode, MaxKeyCode KeyCode
	Present                uint16 // XKB*Mask bits of the components in the reply
	TotalTypes             uint8
	TotalSyms              uint16
	TotalActs              uint16
	VirtualMods            uint16
	Raw                    []byte
}

// GetMap requests the keyboard map. The reply is not interpreted beyond its header.
func (x *XKB) GetMap(ctx context.Context, q XKBGetMapParams) (*XKBMap, error) {
	e := newRequest(x.c.o, x.Info.MajorOpcode, xkbGetMap)
	e.u16(q.Device)
	e.u16(q.Full)
	e.u16(q.Partial)
	e.u8(q.FirstType)
	e.u8(q.NTypes)
	e.u8(uint8(q.FirstKeySym))
	e.u8(q.NKeySyms)
	e.u8(uint8(q.FirstKeyAct))
	e.u8(q.NKeyActs)
	e.u8(uint8(q.FirstKeyBehavior))
	e.u8(q.NKeyBehaviors)
	e.u16(q.VirtualMods)
	e.u8(uint8(q.FirstKeyExplicit))
	e.u8(q.NKeyExplicit)
	e.u8(uint8(q.FirstModMapKey))
	e.u8(q.NModMapKeys)
	e.u8(uint8(q.FirstVModMapKey))
	e.u8(q.NVModMapKeys)
	e.u16(0)
	r, err := x.c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: x.c.o}
	m := &XKBMap{Device: p.u8(1), MinKeyCode: KeyCode(p.u8(10)), MaxKeyCode: KeyCode(p.u8(11)), Present: p.u16(12),
		TotalTypes: p.u8(16), TotalSyms: p.u16(18), TotalActs: p.u16(22), VirtualMods: p.u16(38), Raw: r.Data}
	if len(r.Data) < 40 {
		return nil, &ProtocolError{What: "XkbGetMap: reply shorter than its header"}
	}
	return m, nil
}

// XKBClientFlags is the reply of PerClientFlags.
type XKBClientFlags struct {
	Supported, Value, AutoCtrls, AutoCtrlValues uint32
}

// PerClientFlags changes the flags of this client (XKBDetectableAutoRepeat
// and others): change selects the flags to touch and value their setting.
func (x *XKB) PerClientFlags(ctx context.Context, device uint16, change, value uint32) (*XKBClientFlags, error) {
	e := newRequest(x.c.o, x.Info.MajorOpcode, xkbPerClientFlags)
	e.u16(device)
	e.u16(0)
	e.u32(change)
	e.u32(value)
	e.u32(0)
	e.u32(0)
	e.u32(0)
	r, err := x.c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: x.c.o}
	return &XKBClientFlags{p.u32(8), p.u32(12), p.u32(16), p.u32(20)}, p.err("XkbPerClientFlags")
}

// XKBNewKeyboardNotifyEvent reports a new keyboard or a changed key range;
// fetch the map again.
type XKBNewKeyboardNotifyEvent struct {
	Sequence                     uint16
	Time                         Timestamp
	Device, OldDevice            uint8
	MinKeyCode, MaxKeyCode       KeyCode
	OldMinKeyCode, OldMaxKeyCode KeyCode
	RequestMajor, RequestMinor   uint8
	Changed                      uint16
}

// XKBMapNotifyEvent reports a change to the keyboard map; Changed holds
// XKB*Mask component bits and the ranges say which keys.
type XKBMapNotifyEvent struct {
	Sequence               uint16
	Time                   Timestamp
	Device                 uint8
	Changed                uint16
	MinKeyCode, MaxKeyCode KeyCode
	FirstKeySym            KeyCode
	NKeySyms               uint8
	FirstModMapKey         KeyCode
	NModMapKeys            uint8
	VirtualMods            uint16
}

// XKBStateNotifyEvent reports a change of modifiers or group; Changed holds
// the XKB state component bits that moved.
type XKBStateNotifyEvent struct {
	Sequence                                uint16
	Time                                    Timestamp
	Device                                  uint8
	Mods, BaseMods, LatchedMods, LockedMods uint8
	Group                                   uint8
	BaseGroup, LatchedGroup                 int16
	LockedGroup                             uint8
	CompatState                             uint8
	GrabMods, CompatGrabMods                uint8
	LookupMods, CompatLookupMods            uint8
	PtrBtnState, Changed                    uint16
	Keycode                                 KeyCode
	EventType                               uint8
	RequestMajor, RequestMinor              uint8
}

// XKBEvent is an XKB event this package does not decode (indicators,
// controls, names, bell and so on): its XKB subtype and the 32 bytes.
type XKBEvent struct {
	Subtype uint8
	Raw     []byte
}

func (*XKBNewKeyboardNotifyEvent) isEvent() {}
func (*XKBMapNotifyEvent) isEvent()         {}
func (*XKBStateNotifyEvent) isEvent()       {}
func (*XKBEvent) isEvent()                  {}

func decodeXKBEvent(rel uint8, raw []byte, o byteOrder) Event {
	if rel != 0 {
		return nil
	}
	r := &reader{b: raw, o: o}
	seq, t := r.u16(2), Timestamp(r.u32(4))
	switch sub := r.u8(1); sub {
	case 0:
		return &XKBNewKeyboardNotifyEvent{Sequence: seq, Time: t, Device: r.u8(8), OldDevice: r.u8(9),
			MinKeyCode: KeyCode(r.u8(10)), MaxKeyCode: KeyCode(r.u8(11)), OldMinKeyCode: KeyCode(r.u8(12)),
			OldMaxKeyCode: KeyCode(r.u8(13)), RequestMajor: r.u8(14), RequestMinor: r.u8(15), Changed: r.u16(16)}
	case 1:
		return &XKBMapNotifyEvent{Sequence: seq, Time: t, Device: r.u8(8), Changed: r.u16(10),
			MinKeyCode: KeyCode(r.u8(12)), MaxKeyCode: KeyCode(r.u8(13)), FirstKeySym: KeyCode(r.u8(16)),
			NKeySyms: r.u8(17), FirstModMapKey: KeyCode(r.u8(24)), NModMapKeys: r.u8(25), VirtualMods: r.u16(28)}
	case 2:
		return &XKBStateNotifyEvent{Sequence: seq, Time: t, Device: r.u8(8), Mods: r.u8(9), BaseMods: r.u8(10),
			LatchedMods: r.u8(11), LockedMods: r.u8(12), Group: r.u8(13), BaseGroup: r.i16(14), LatchedGroup: r.i16(16),
			LockedGroup: r.u8(18), CompatState: r.u8(19), GrabMods: r.u8(20), CompatGrabMods: r.u8(21),
			LookupMods: r.u8(22), CompatLookupMods: r.u8(23), PtrBtnState: r.u16(24), Changed: r.u16(26),
			Keycode: KeyCode(r.u8(28)), EventType: r.u8(29), RequestMajor: r.u8(30), RequestMinor: r.u8(31)}
	default:
		return &XKBEvent{Subtype: sub, Raw: append([]byte(nil), raw[:32]...)}
	}
}
