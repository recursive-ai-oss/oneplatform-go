package x11

import "context"

// Present is the Present extension: timed presentation of pixmaps to windows
// with completion and idle notification.
type Present struct {
	c    *Conn
	Info ExtInfo
	// Major, Minor is the version the server implements.
	Major, Minor uint32
}

// Present request opcodes.
const (
	presentQueryVersion      = 0
	presentPixmap            = 1
	presentNotifyMSC         = 2
	presentSelectInput       = 3
	presentQueryCapabilities = 4
)

// Present options for PixmapParams.Options.
const (
	PresentOptionAsync        uint32 = 1 << 0
	PresentOptionCopy         uint32 = 1 << 1
	PresentOptionUST          uint32 = 1 << 2
	PresentOptionSuboptimal   uint32 = 1 << 3
	PresentOptionAsyncMayTear uint32 = 1 << 4
)

// Present event selection bits.
const (
	PresentConfigureNotifyMask uint32 = 1 << 0
	PresentCompleteNotifyMask  uint32 = 1 << 1
	PresentIdleNotifyMask      uint32 = 1 << 2
)

// Present capabilities from QueryCapabilities.
const (
	PresentCapabilityAsync        uint32 = 1
	PresentCapabilityFence        uint32 = 2
	PresentCapabilityUST          uint32 = 4
	PresentCapabilityAsyncMayTear uint32 = 8
)

// Present complete-notify kinds and modes.
const (
	PresentCompleteKindPixmap    uint8 = 0
	PresentCompleteKindNotifyMSC uint8 = 1
	PresentCompleteModeCopy      uint8 = 0
	PresentCompleteModeFlip      uint8 = 1
	PresentCompleteModeSkip      uint8 = 2
)

// InitPresent queries Present and negotiates version 1.2.
func InitPresent(ctx context.Context, c *Conn) (*Present, error) {
	info, err := c.initExt(ctx, "Present")
	if err != nil {
		return nil, err
	}
	e := newRequest(c.o, info.MajorOpcode, presentQueryVersion)
	e.u32(1)
	e.u32(2)
	r, err := c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: c.o}
	x := &Present{c: c, Info: info, Major: p.u32(8), Minor: p.u32(12)}
	if err := p.err("PresentQueryVersion"); err != nil {
		return nil, err
	}
	c.registerExt(&extEvents{name: "Present", major: info.MajorOpcode, first: info.FirstEvent, count: 0,
		ge: decodePresentEvent})
	return x, nil
}

// PresentNotify asks to be told when a presentation or MSC target completes.
type PresentNotify struct {
	Window Window
	Serial uint32
}

// PresentPixmapParams are the arguments of Present.Pixmap. Valid and Update
// are XFixes regions (0 for the whole pixmap). TargetMSC 0 with a zero
// Divisor presents at the next vertical blank.
type PresentPixmapParams struct {
	Window                        Window
	Pixmap                        Pixmap
	Serial                        uint32
	Valid, Update                 uint32
	XOff, YOff                    int16
	TargetCrtc                    Crtc
	WaitFence, IdleFence          uint32
	Options                       uint32
	TargetMSC, Divisor, Remainder uint64
	Notify                        []PresentNotify
}

// Pixmap presents a pixmap to a window.
func (x *Present) Pixmap(p PresentPixmapParams) error {
	e := newRequest(x.c.o, x.Info.MajorOpcode, presentPixmap)
	e.u32(uint32(p.Window))
	e.u32(uint32(p.Pixmap))
	e.u32(p.Serial)
	e.u32(p.Valid)
	e.u32(p.Update)
	e.i16(p.XOff)
	e.i16(p.YOff)
	e.u32(uint32(p.TargetCrtc))
	e.u32(p.WaitFence)
	e.u32(p.IdleFence)
	e.u32(p.Options)
	e.u32(0)
	e.u64(p.TargetMSC)
	e.u64(p.Divisor)
	e.u64(p.Remainder)
	for _, n := range p.Notify {
		e.u32(uint32(n.Window))
		e.u32(n.Serial)
	}
	return x.c.send(e)
}

// NotifyMSC asks for a CompleteNotify (kind NotifyMSC) when the window's
// CRTC reaches the target MSC.
func (x *Present) NotifyMSC(w Window, serial uint32, targetMSC, divisor, remainder uint64) error {
	e := newRequest(x.c.o, x.Info.MajorOpcode, presentNotifyMSC)
	e.u32(uint32(w))
	e.u32(serial)
	e.u32(0)
	e.u64(targetMSC)
	e.u64(divisor)
	e.u64(remainder)
	return x.c.send(e)
}

// SelectInput selects Present events (Present*NotifyMask) for a window. eid
// is an id from NewID that names the selection and tags its events.
func (x *Present) SelectInput(eid uint32, w Window, mask uint32) error {
	e := newRequest(x.c.o, x.Info.MajorOpcode, presentSelectInput)
	e.u32(eid)
	e.u32(uint32(w))
	e.u32(mask)
	return x.c.send(e)
}

// QueryCapabilities returns the PresentCapability* bits of a window or CRTC.
func (x *Present) QueryCapabilities(ctx context.Context, target uint32) (uint32, error) {
	e := newRequest(x.c.o, x.Info.MajorOpcode, presentQueryCapabilities)
	e.u32(target)
	r, err := x.c.call(ctx, e)
	if err != nil {
		return 0, err
	}
	p := &reader{b: r.Data, o: x.c.o}
	v := p.u32(8)
	return v, p.err("PresentQueryCapabilities")
}

// PresentCompleteNotifyEvent reports that a presentation or MSC wait is done.
type PresentCompleteNotifyEvent struct {
	Sequence   uint16
	Kind, Mode uint8
	EventID    uint32
	Window     Window
	Serial     uint32
	UST, MSC   uint64
}

// PresentIdleNotifyEvent reports that the server no longer uses a pixmap.
type PresentIdleNotifyEvent struct {
	Sequence  uint16
	EventID   uint32
	Window    Window
	Serial    uint32
	Pixmap    Pixmap
	IdleFence uint32
}

// PresentConfigureNotifyEvent reports a window's new geometry.
type PresentConfigureNotifyEvent struct {
	Sequence                  uint16
	EventID                   uint32
	Window                    Window
	X, Y                      int16
	Width, Height             uint16
	OffX, OffY                int16
	PixmapWidth, PixmapHeight uint16
	PixmapFlags               uint32
}

func (*PresentCompleteNotifyEvent) isEvent()  {}
func (*PresentIdleNotifyEvent) isEvent()      {}
func (*PresentConfigureNotifyEvent) isEvent() {}

func decodePresentEvent(raw []byte, o byteOrder) Event {
	r := &reader{b: raw, o: o}
	var ev Event
	switch r.u16(8) {
	case 0:
		ev = &PresentConfigureNotifyEvent{Sequence: r.u16(2), EventID: r.u32(12), Window: Window(r.u32(16)),
			X: r.i16(20), Y: r.i16(22), Width: r.u16(24), Height: r.u16(26), OffX: r.i16(28), OffY: r.i16(30),
			PixmapWidth: r.u16(32), PixmapHeight: r.u16(34), PixmapFlags: r.u32(36)}
	case 1:
		ev = &PresentCompleteNotifyEvent{Sequence: r.u16(2), Kind: r.u8(10), Mode: r.u8(11), EventID: r.u32(12),
			Window: Window(r.u32(16)), Serial: r.u32(20), UST: r.u64(24), MSC: r.u64(32)}
	case 2:
		ev = &PresentIdleNotifyEvent{Sequence: r.u16(2), EventID: r.u32(12), Window: Window(r.u32(16)),
			Serial: r.u32(20), Pixmap: Pixmap(r.u32(24)), IdleFence: r.u32(28)}
	default:
		return nil
	}
	if r.bad {
		return nil
	}
	return ev
}
