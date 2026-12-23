package x11

import (
	"context"
)

// RandR is the RANDR extension: screen resources, outputs, CRTCs and monitors.
type RandR struct {
	c    *Conn
	Info ExtInfo
	// Major, Minor is the version the server implements (1.5 has monitors).
	Major, Minor uint32
}

// RandR request opcodes.
const (
	rrQueryVersion              = 0
	rrSelectInput               = 4
	rrGetScreenSizeRange        = 6
	rrGetScreenResources        = 8
	rrGetOutputInfo             = 9
	rrGetCrtcInfo               = 20
	rrGetScreenResourcesCurrent = 25
	rrGetCrtcTransform          = 27
	rrGetOutputPrimary          = 31
	rrGetMonitors               = 42
)

// RandR identifiers.
type (
	// Output is a RandR output (a connector).
	Output uint32
	// Crtc is a RandR CRTC (a scanout engine).
	Crtc uint32
	// Mode is a RandR video mode id.
	Mode uint32
)

// RandR event selection bits for SelectInput.
const (
	RRScreenChangeNotifyMask   uint16 = 1 << 0
	RRCrtcChangeNotifyMask     uint16 = 1 << 1
	RROutputChangeNotifyMask   uint16 = 1 << 2
	RROutputPropertyNotifyMask uint16 = 1 << 3
	RRResourceChangeNotifyMask uint16 = 1 << 6
)

// Output connection states.
const (
	RRConnected         uint8 = 0
	RRDisconnected      uint8 = 1
	RRUnknownConnection uint8 = 2
)

// InitRandR queries RANDR and asks for version 1.5 (the server answers with what it has).
func InitRandR(ctx context.Context, c *Conn) (*RandR, error) {
	info, err := c.initExt(ctx, "RANDR")
	if err != nil {
		return nil, err
	}
	e := newRequest(c.o, info.MajorOpcode, rrQueryVersion)
	e.u32(1)
	e.u32(5)
	r, err := c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: c.o}
	x := &RandR{c: c, Info: info, Major: p.u32(8), Minor: p.u32(12)}
	if err := p.err("RRQueryVersion"); err != nil {
		return nil, err
	}
	c.registerExt(&extEvents{name: "RANDR", major: info.MajorOpcode, first: info.FirstEvent, count: 2,
		firstError: info.FirstError, errCount: 4, decode: decodeRandREvent})
	return x, nil
}

// SelectInput chooses which RandR events w receives (RR*NotifyMask bits).
func (x *RandR) SelectInput(w Window, mask uint16) error {
	e := newRequest(x.c.o, x.Info.MajorOpcode, rrSelectInput)
	e.u32(uint32(w))
	e.u16(mask)
	e.u16(0)
	return x.c.send(e)
}

// ModeInfo describes a video mode.
type ModeInfo struct {
	ID                                  Mode
	Width, Height                       uint16
	DotClock                            uint32
	HSyncStart, HSyncEnd, HTotal, HSkew uint16
	VSyncStart, VSyncEnd, VTotal        uint16
	Flags                               uint32
	Name                                string
}

// RefreshRate returns the mode's refresh rate in hertz, or 0 if unknown.
func (m *ModeInfo) RefreshRate() float64 {
	if m.HTotal == 0 || m.VTotal == 0 {
		return 0
	}
	return float64(m.DotClock) / (float64(m.HTotal) * float64(m.VTotal))
}

// ScreenResources is the reply of GetScreenResources.
type ScreenResources struct {
	Timestamp, ConfigTimestamp Timestamp
	Crtcs                      []Crtc
	Outputs                    []Output
	Modes                      []ModeInfo
}

// GetScreenResources returns the resources of w's screen; current selects
// GetScreenResourcesCurrent, which does not poll the hardware.
func (x *RandR) GetScreenResources(ctx context.Context, w Window, current bool) (*ScreenResources, error) {
	minor := uint8(rrGetScreenResources)
	if current {
		minor = rrGetScreenResourcesCurrent
	}
	e := newRequest(x.c.o, x.Info.MajorOpcode, minor)
	e.u32(uint32(w))
	r, err := x.c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: x.c.o}
	nc, no, nm, nb := int(p.u16(16)), int(p.u16(18)), int(p.u16(20)), int(p.u16(22))
	out := &ScreenResources{Timestamp: Timestamp(p.u32(8)), ConfigTimestamp: Timestamp(p.u32(12))}
	off := 32
	for _, v := range p.u32s(off, nc) {
		out.Crtcs = append(out.Crtcs, Crtc(v))
	}
	off += 4 * nc
	for _, v := range p.u32s(off, no) {
		out.Outputs = append(out.Outputs, Output(v))
	}
	off += 4 * no
	modesOff := off
	off += 32 * nm
	if p.bad || nm > len(r.Data)/32 {
		return nil, p.err("RRGetScreenResources")
	}
	names := p.slice(off, nb)
	if p.bad {
		return nil, p.err("RRGetScreenResources")
	}
	noff := 0
	for i := range nm {
		o := modesOff + 32*i
		m := ModeInfo{ID: Mode(p.u32(o)), Width: p.u16(o + 4), Height: p.u16(o + 6), DotClock: p.u32(o + 8),
			HSyncStart: p.u16(o + 12), HSyncEnd: p.u16(o + 14), HTotal: p.u16(o + 16), HSkew: p.u16(o + 18),
			VSyncStart: p.u16(o + 20), VSyncEnd: p.u16(o + 22), VTotal: p.u16(o + 24), Flags: p.u32(o + 28)}
		nl := int(p.u16(o + 26))
		if nl > len(names)-noff {
			return nil, &ProtocolError{What: "RRGetScreenResources: mode names exceed the reply"}
		}
		m.Name = string(names[noff : noff+nl])
		noff += nl
		out.Modes = append(out.Modes, m)
	}
	return out, p.err("RRGetScreenResources")
}

// OutputInfo is the reply of GetOutputInfo.
type OutputInfo struct {
	Status            uint8
	Timestamp         Timestamp
	Crtc              Crtc
	WidthMM, HeightMM uint32
	Connection        uint8
	SubpixelOrder     uint8
	Crtcs             []Crtc
	Modes             []Mode
	NumPreferred      int
	Clones            []Output
	Name              string
}

// GetOutputInfo returns an output's name, size in millimetres and modes.
func (x *RandR) GetOutputInfo(ctx context.Context, out Output, configTime Timestamp) (*OutputInfo, error) {
	e := newRequest(x.c.o, x.Info.MajorOpcode, rrGetOutputInfo)
	e.u32(uint32(out))
	e.u32(uint32(configTime))
	r, err := x.c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: x.c.o}
	o := &OutputInfo{Status: p.u8(1), Timestamp: Timestamp(p.u32(8)), Crtc: Crtc(p.u32(12)),
		WidthMM: p.u32(16), HeightMM: p.u32(20), Connection: p.u8(24), SubpixelOrder: p.u8(25),
		NumPreferred: int(p.u16(30))}
	nc, nm, nclone, nl := int(p.u16(26)), int(p.u16(28)), int(p.u16(32)), int(p.u16(34))
	off := 36
	for _, v := range p.u32s(off, nc) {
		o.Crtcs = append(o.Crtcs, Crtc(v))
	}
	off += 4 * nc
	for _, v := range p.u32s(off, nm) {
		o.Modes = append(o.Modes, Mode(v))
	}
	off += 4 * nm
	for _, v := range p.u32s(off, nclone) {
		o.Clones = append(o.Clones, Output(v))
	}
	off += 4 * nclone
	o.Name = string(p.slice(off, nl))
	return o, p.err("RRGetOutputInfo")
}

// CrtcInfo is the reply of GetCrtcInfo.
type CrtcInfo struct {
	Status              uint8
	Timestamp           Timestamp
	X, Y                int16
	Width, Height       uint16
	Mode                Mode
	Rotation, Rotations uint16
	Outputs, Possible   []Output
}

// GetCrtcInfo returns a CRTC's position, mode and outputs.
func (x *RandR) GetCrtcInfo(ctx context.Context, crtc Crtc, configTime Timestamp) (*CrtcInfo, error) {
	e := newRequest(x.c.o, x.Info.MajorOpcode, rrGetCrtcInfo)
	e.u32(uint32(crtc))
	e.u32(uint32(configTime))
	r, err := x.c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: x.c.o}
	ci := &CrtcInfo{Status: p.u8(1), Timestamp: Timestamp(p.u32(8)), X: p.i16(12), Y: p.i16(14),
		Width: p.u16(16), Height: p.u16(18), Mode: Mode(p.u32(20)), Rotation: p.u16(24), Rotations: p.u16(26)}
	n1, n2 := int(p.u16(28)), int(p.u16(30))
	for _, v := range p.u32s(32, n1) {
		ci.Outputs = append(ci.Outputs, Output(v))
	}
	for _, v := range p.u32s(32+4*n1, n2) {
		ci.Possible = append(ci.Possible, Output(v))
	}
	return ci, p.err("RRGetCrtcInfo")
}

// Transform is a 3x3 projective matrix in 16.16 fixed point, row major, as
// RandR and Render use it. The identity has 1<<16 on the diagonal.
type Transform [9]int32

// Scale returns the horizontal and vertical scale factors the transform
// applies (1, 1 for the identity). RandR output scaling sets them; a
// transform that scales by 2 shows the framebuffer region at half size.
func (t Transform) Scale() (sx, sy float64) { return float64(t[0]) / 65536, float64(t[4]) / 65536 }

// CrtcTransform is the reply of GetCrtcTransform.
type CrtcTransform struct {
	Pending, Current Transform
	HasTransforms    bool
}

// GetCrtcTransform returns the CRTC's current and pending transforms.
func (x *RandR) GetCrtcTransform(ctx context.Context, crtc Crtc) (*CrtcTransform, error) {
	e := newRequest(x.c.o, x.Info.MajorOpcode, rrGetCrtcTransform)
	e.u32(uint32(crtc))
	r, err := x.c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: x.c.o}
	t := &CrtcTransform{HasTransforms: p.u8(44) != 0}
	for i := range 9 {
		t.Pending[i] = p.i32(8 + 4*i)
		t.Current[i] = p.i32(48 + 4*i)
	}
	return t, p.err("RRGetCrtcTransform")
}

// GetOutputPrimary returns the primary output, or 0.
func (x *RandR) GetOutputPrimary(ctx context.Context, w Window) (Output, error) {
	e := newRequest(x.c.o, x.Info.MajorOpcode, rrGetOutputPrimary)
	e.u32(uint32(w))
	r, err := x.c.call(ctx, e)
	if err != nil {
		return 0, err
	}
	p := &reader{b: r.Data, o: x.c.o}
	o := Output(p.u32(8))
	return o, p.err("RRGetOutputPrimary")
}

// ScreenSizeRange is the reply of GetScreenSizeRange.
type ScreenSizeRange struct{ MinWidth, MinHeight, MaxWidth, MaxHeight uint16 }

// GetScreenSizeRange returns the range of sizes the screen can take.
func (x *RandR) GetScreenSizeRange(ctx context.Context, w Window) (ScreenSizeRange, error) {
	e := newRequest(x.c.o, x.Info.MajorOpcode, rrGetScreenSizeRange)
	e.u32(uint32(w))
	r, err := x.c.call(ctx, e)
	if err != nil {
		return ScreenSizeRange{}, err
	}
	p := &reader{b: r.Data, o: x.c.o}
	return ScreenSizeRange{p.u16(8), p.u16(10), p.u16(12), p.u16(14)}, p.err("RRGetScreenSizeRange")
}

// MonitorInfo describes a RandR 1.5 monitor.
type MonitorInfo struct {
	Name               Atom
	Primary, Automatic bool
	X, Y               int16
	Width, Height      uint16
	WidthMM, HeightMM  uint32
	Outputs            []Output
}

// GetMonitors returns the monitors of w's screen (RandR 1.5); active limits
// the list to monitors that are on.
func (x *RandR) GetMonitors(ctx context.Context, w Window, active bool) ([]MonitorInfo, error) {
	e := newRequest(x.c.o, x.Info.MajorOpcode, rrGetMonitors)
	e.u32(uint32(w))
	e.bool(active)
	r, err := x.c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: x.c.o}
	n := int(p.u32(12))
	var out []MonitorInfo
	off := 32
	for range n {
		if p.bad || n > len(r.Data)/24 {
			return nil, &ProtocolError{What: "RRGetMonitors: monitor count exceeds the reply"}
		}
		m := MonitorInfo{Name: Atom(p.u32(off)), Primary: p.u8(off+4) != 0, Automatic: p.u8(off+5) != 0,
			X: p.i16(off + 8), Y: p.i16(off + 10), Width: p.u16(off + 12), Height: p.u16(off + 14),
			WidthMM: p.u32(off + 16), HeightMM: p.u32(off + 20)}
		no := int(p.u16(off + 6))
		for _, v := range p.u32s(off+24, no) {
			m.Outputs = append(m.Outputs, Output(v))
		}
		off += 24 + 4*no
		out = append(out, m)
	}
	return out, p.err("RRGetMonitors")
}

// RRScreenChangeNotifyEvent reports a change of the screen size or rotation.
type RRScreenChangeNotifyEvent struct {
	Sequence                   uint16
	Rotation                   uint8
	Timestamp, ConfigTimestamp Timestamp
	Root, Window               Window
	SizeID, SubpixelOrder      uint16
	WidthPixels, HeightPixels  uint16
	WidthMM, HeightMM          uint16
}

// RRCrtcChangeNotifyEvent reports a CRTC's new configuration.
type RRCrtcChangeNotifyEvent struct {
	Sequence      uint16
	Timestamp     Timestamp
	Window        Window
	Crtc          Crtc
	Mode          Mode
	Rotation      uint16
	X, Y          int16
	Width, Height uint16
}

// RROutputChangeNotifyEvent reports a change to an output (connection, CRTC or mode).
type RROutputChangeNotifyEvent struct {
	Sequence                   uint16
	Timestamp, ConfigTimestamp Timestamp
	Window                     Window
	Output                     Output
	Crtc                       Crtc
	Mode                       Mode
	Rotation                   uint16
	Connection, SubpixelOrder  uint8
}

// RRNotifyEvent is any other RRNotify subcode (output property, provider, resource, lease), undecoded.
type RRNotifyEvent struct {
	SubCode uint8
	Raw     []byte
}

func (*RRScreenChangeNotifyEvent) isEvent() {}
func (*RRCrtcChangeNotifyEvent) isEvent()   {}
func (*RROutputChangeNotifyEvent) isEvent() {}
func (*RRNotifyEvent) isEvent()             {}

func decodeRandREvent(rel uint8, raw []byte, o byteOrder) Event {
	r := &reader{b: raw, o: o}
	switch rel {
	case 0:
		return &RRScreenChangeNotifyEvent{Sequence: r.u16(2), Rotation: r.u8(1), Timestamp: Timestamp(r.u32(4)),
			ConfigTimestamp: Timestamp(r.u32(8)), Root: Window(r.u32(12)), Window: Window(r.u32(16)),
			SizeID: r.u16(20), SubpixelOrder: r.u16(22), WidthPixels: r.u16(24), HeightPixels: r.u16(26),
			WidthMM: r.u16(28), HeightMM: r.u16(30)}
	case 1:
		switch sub := r.u8(1); sub {
		case 0:
			return &RRCrtcChangeNotifyEvent{Sequence: r.u16(2), Timestamp: Timestamp(r.u32(4)), Window: Window(r.u32(8)),
				Crtc: Crtc(r.u32(12)), Mode: Mode(r.u32(16)), Rotation: r.u16(20), X: r.i16(24), Y: r.i16(26),
				Width: r.u16(28), Height: r.u16(30)}
		case 1:
			return &RROutputChangeNotifyEvent{Sequence: r.u16(2), Timestamp: Timestamp(r.u32(4)),
				ConfigTimestamp: Timestamp(r.u32(8)), Window: Window(r.u32(12)), Output: Output(r.u32(16)),
				Crtc: Crtc(r.u32(20)), Mode: Mode(r.u32(24)), Rotation: r.u16(28), Connection: r.u8(30), SubpixelOrder: r.u8(31)}
		default:
			return &RRNotifyEvent{SubCode: sub, Raw: append([]byte(nil), raw[:32]...)}
		}
	}
	return nil
}
