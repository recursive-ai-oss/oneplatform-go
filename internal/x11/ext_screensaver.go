package x11

import (
	"context"
	"time"
)

// ScreenSaver is the MIT-SCREEN-SAVER extension.
type ScreenSaver struct {
	c    *Conn
	Info ExtInfo
}

const (
	ssQueryVersion = 0
	ssQueryInfo    = 1
)

// InitScreenSaver queries MIT-SCREEN-SAVER.
func InitScreenSaver(ctx context.Context, c *Conn) (*ScreenSaver, error) {
	info, err := c.initExt(ctx, "MIT-SCREEN-SAVER")
	if err != nil {
		return nil, err
	}
	e := newRequest(c.o, info.MajorOpcode, ssQueryVersion)
	e.u8(1)
	e.u8(1)
	e.zero(2)
	if _, err := c.call(ctx, e); err != nil {
		return nil, err
	}
	return &ScreenSaver{c: c, Info: info}, nil
}

// IdleTime is how long ago the user last used an input device on the screen
// of d.
func (s *ScreenSaver) IdleTime(ctx context.Context, d Drawable) (time.Duration, error) {
	e := newRequest(s.c.o, s.Info.MajorOpcode, ssQueryInfo)
	e.u32(uint32(d))
	r, err := s.c.call(ctx, e)
	if err != nil {
		return 0, err
	}
	p := &reader{b: r.Data, o: s.c.o}
	ms := p.u32(16)
	return time.Duration(ms) * time.Millisecond, p.err("ScreenSaverQueryInfo")
}
