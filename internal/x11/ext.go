package x11

import (
	"context"
	"fmt"
)

// ExtInfo describes an extension as the server reports it.
type ExtInfo struct {
	Name    string
	Present bool
	// MajorOpcode is the first byte of every request of the extension.
	MajorOpcode uint8
	// FirstEvent and FirstError are the codes of the extension's first event and error.
	FirstEvent, FirstError uint8
}

// extEvents tells the reader how to decode an extension's events and errors.
type extEvents struct {
	name       string
	major      uint8
	first      uint8 // first event code
	count      int
	firstError uint8
	errCount   int
	decode     func(rel uint8, raw []byte, o byteOrder) Event // numbered events
	ge         func(raw []byte, o byteOrder) Event            // generic events
}

func (c *Conn) registerExt(x *extEvents) {
	c.mu.Lock()
	defer c.mu.Unlock()
	next := make([]*extEvents, 0, len(c.extEvs)+1)
	for _, e := range c.extEvs {
		if e.name != x.name {
			next = append(next, e)
		}
	}
	c.extEvs = append(next, x)
}

// QueryExtension asks whether the server has an extension. Successful answers
// are cached for the life of the connection.
func (c *Conn) QueryExtension(ctx context.Context, name string) (ExtInfo, error) {
	c.mu.Lock()
	if x, ok := c.exts[name]; ok {
		c.mu.Unlock()
		return *x, nil
	}
	c.mu.Unlock()
	if len(name) > 0xffff {
		return ExtInfo{}, fmt.Errorf("x11: extension name too long")
	}
	e := newRequest(c.o, opQueryExtension, 0)
	e.u16(uint16(len(name)))
	e.u16(0)
	e.raw([]byte(name))
	r, err := c.call(ctx, e)
	if err != nil {
		return ExtInfo{}, err
	}
	rd := &reader{b: r.Data, o: c.o}
	info := ExtInfo{Name: name, Present: rd.u8(8) != 0, MajorOpcode: rd.u8(9), FirstEvent: rd.u8(10), FirstError: rd.u8(11)}
	if err := rd.err("QueryExtension"); err != nil {
		return ExtInfo{}, err
	}
	c.mu.Lock()
	c.exts[name] = &info
	c.mu.Unlock()
	return info, nil
}

// initExt looks the extension up and fails with ErrNoExtension when absent.
func (c *Conn) initExt(ctx context.Context, name string) (ExtInfo, error) {
	info, err := c.QueryExtension(ctx, name)
	if err != nil {
		return info, err
	}
	if !info.Present {
		return info, fmt.Errorf("%w: %s", ErrNoExtension, name)
	}
	return info, nil
}

// enableBigRequests turns on BIG-REQUESTS when the server has it, so a
// request may exceed 256 KiB (PutImage of a large frame). It is best effort.
func (c *Conn) enableBigRequests(ctx context.Context) {
	info, err := c.QueryExtension(ctx, "BIG-REQUESTS")
	if err != nil || !info.Present {
		return
	}
	e := newRequest(c.o, info.MajorOpcode, 0) // BigReqEnable
	r, err := c.call(ctx, e)
	if err != nil {
		return
	}
	rd := &reader{b: r.Data, o: c.o}
	if n := rd.u32(8); n > 0 && !rd.bad {
		c.maxReq = n
		c.bigReq.Store(true)
	}
}

// MaxRequestBytes returns the longest request the connection will send, in
// bytes, taking BIG-REQUESTS into account.
func (c *Conn) MaxRequestBytes() int { return int(c.maxReq) * 4 }
