package x11

import (
	"context"
	"fmt"
)

// XTest is the XTEST extension (X Test Extension Protocol): events made with
// FakeInput reach the server as if a real input device had produced them, so
// they go to whichever window the server gives such events to.
type XTest struct {
	c    *Conn
	Info ExtInfo
	// Major, Minor is the version the server implements.
	Major uint8
	Minor uint16
}

// XTest request opcodes.
const (
	xtGetVersion = 0
	xtFakeInput  = 2
)

// Event types FakeInput accepts (the core event codes).
const (
	FakeKeyPress      uint8 = 2
	FakeKeyRelease    uint8 = 3
	FakeButtonPress   uint8 = 4
	FakeButtonRelease uint8 = 5
	FakeMotionNotify  uint8 = 6
)

// InitXTest queries XTEST and negotiates version 2.1.
func InitXTest(ctx context.Context, c *Conn) (*XTest, error) {
	info, err := c.initExt(ctx, "XTEST")
	if err != nil {
		return nil, err
	}
	e := newRequest(c.o, info.MajorOpcode, xtGetVersion)
	e.u8(2) // client major version
	e.u8(0)
	e.u16(1) // client minor version
	r, err := c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: c.o}
	x := &XTest{c: c, Info: info, Major: p.u8(1), Minor: p.u16(8)}
	if err := p.err("XTestGetVersion"); err != nil {
		return nil, err
	}
	return x, nil
}

// FakeInput sends one fake event. typ is one of the Fake* constants. detail is
// the key code or button number, and for FakeMotionNotify 0 for an absolute
// move to (x, y) in root's coordinates or 1 for a move by (x, y). A zero
// delayMS means now.
func (x *XTest) FakeInput(typ, detail uint8, delayMS uint32, root Window, px, py int16) error {
	if typ < FakeKeyPress || typ > FakeMotionNotify {
		return fmt.Errorf("x11: FakeInput type %d is not a key, button or motion event", typ)
	}
	e := newRequest(x.c.o, x.Info.MajorOpcode, xtFakeInput)
	e.u8(typ)
	e.u8(detail)
	e.zero(2)
	e.u32(delayMS)
	e.u32(uint32(root))
	e.zero(8)
	e.i16(px)
	e.i16(py)
	e.zero(7)
	e.u8(0) // device id: the core pointer and keyboard
	return x.c.send(e)
}
