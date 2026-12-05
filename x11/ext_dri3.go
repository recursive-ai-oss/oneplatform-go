package x11

import (
	"context"
	"os"
)

// DRI3 is the DRI3 extension: sharing GPU buffers with the server as file
// descriptors (dma-buf), the route for presenting GPU-rendered frames.
type DRI3 struct {
	c    *Conn
	Info ExtInfo
	// Major, Minor is the version the server implements; PixmapFromBuffers
	// and GetSupportedModifiers need 1.2.
	Major, Minor uint32
}

// DRI3 request opcodes.
const (
	dri3QueryVersion          = 0
	dri3Open                  = 1
	dri3PixmapFromBuffer      = 2
	dri3BufferFromPixmap      = 3
	dri3FenceFromFD           = 4
	dri3FDFromFence           = 5
	dri3GetSupportedModifiers = 6
	dri3PixmapFromBuffers     = 7
	dri3BuffersFromPixmap     = 8
	dri3SetDRMDeviceInUse     = 9
)

// InitDRI3 queries DRI3 and negotiates version 1.2.
func InitDRI3(ctx context.Context, c *Conn) (*DRI3, error) {
	info, err := c.initExt(ctx, "DRI3")
	if err != nil {
		return nil, err
	}
	e := newRequest(c.o, info.MajorOpcode, dri3QueryVersion)
	e.u32(1)
	e.u32(2)
	r, err := c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: c.o}
	x := &DRI3{c: c, Info: info, Major: p.u32(8), Minor: p.u32(12)}
	return x, p.err("DRI3QueryVersion")
}

// Open returns a file descriptor for the render node of provider (0 for the
// default) serving drawable. The caller owns it.
func (x *DRI3) Open(ctx context.Context, drawable Drawable, provider uint32) (*os.File, error) {
	e := newRequest(x.c.o, x.Info.MajorOpcode, dri3Open)
	e.u32(uint32(drawable))
	e.u32(provider)
	r, err := x.c.callFD(ctx, e, nil, true)
	if err != nil {
		return nil, err
	}
	return oneFD(r, "DRI3Open")
}

func oneFD(r *Reply, what string) (*os.File, error) {
	if len(r.FDs) != 1 {
		for _, f := range r.FDs {
			f.Close()
		}
		return nil, &ProtocolError{What: what + ": reply carried no file descriptor"}
	}
	return r.FDs[0], nil
}

// PixmapFromBuffer wraps a single-plane linear buffer in a pixmap (DRI3 1.0).
func (x *DRI3) PixmapFromBuffer(pixmap Pixmap, drawable Drawable, size uint32, width, height, stride uint16, depth, bpp uint8, fd *os.File) error {
	e := newRequest(x.c.o, x.Info.MajorOpcode, dri3PixmapFromBuffer)
	e.u32(uint32(pixmap))
	e.u32(uint32(drawable))
	e.u32(size)
	e.u16(width)
	e.u16(height)
	e.u16(stride)
	e.u8(depth)
	e.u8(bpp)
	_, err := x.c.submit(e, []*os.File{fd}, false, false)
	return err
}

// BufferFromPixmap returns a descriptor for a pixmap's buffer (DRI3 1.0)
// with its size, geometry, stride, depth and bits per pixel.
func (x *DRI3) BufferFromPixmap(ctx context.Context, pixmap Pixmap) (fd *os.File, size uint32, width, height, stride uint16, depth, bpp uint8, err error) {
	e := newRequest(x.c.o, x.Info.MajorOpcode, dri3BufferFromPixmap)
	e.u32(uint32(pixmap))
	r, err := x.c.callFD(ctx, e, nil, true)
	if err != nil {
		return
	}
	p := &reader{b: r.Data, o: x.c.o}
	size, width, height, stride, depth, bpp = p.u32(8), p.u16(12), p.u16(14), p.u16(16), p.u8(18), p.u8(19)
	if err = p.err("DRI3BufferFromPixmap"); err != nil {
		return
	}
	fd, err = oneFD(r, "DRI3BufferFromPixmap")
	return
}

// FenceFromFD makes an XSync fence from a descriptor of a sync file or similar.
func (x *DRI3) FenceFromFD(drawable Drawable, fence uint32, initiallyTriggered bool, fd *os.File) error {
	e := newRequest(x.c.o, x.Info.MajorOpcode, dri3FenceFromFD)
	e.u32(uint32(drawable))
	e.u32(fence)
	e.bool(initiallyTriggered)
	e.zero(3)
	_, err := x.c.submit(e, []*os.File{fd}, false, false)
	return err
}

// FDFromFence returns a descriptor for an XSync fence.
func (x *DRI3) FDFromFence(ctx context.Context, drawable Drawable, fence uint32) (*os.File, error) {
	e := newRequest(x.c.o, x.Info.MajorOpcode, dri3FDFromFence)
	e.u32(uint32(drawable))
	e.u32(fence)
	r, err := x.c.callFD(ctx, e, nil, true)
	if err != nil {
		return nil, err
	}
	return oneFD(r, "DRI3FDFromFence")
}

// Modifiers are the DRM format modifiers a server accepts for a depth and bpp.
type Modifiers struct{ Window, Screen []uint64 }

// GetSupportedModifiers lists the DRM format modifiers for a window (DRI3 1.2).
func (x *DRI3) GetSupportedModifiers(ctx context.Context, w Window, depth, bpp uint8) (*Modifiers, error) {
	e := newRequest(x.c.o, x.Info.MajorOpcode, dri3GetSupportedModifiers)
	e.u32(uint32(w))
	e.u8(depth)
	e.u8(bpp)
	e.zero(2)
	r, err := x.c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: x.c.o}
	nw, ns := int(p.u32(8)), int(p.u32(12))
	m := &Modifiers{Window: p.u64s(32, nw)}
	m.Screen = p.u64s(32+8*nw, ns)
	return m, p.err("DRI3GetSupportedModifiers")
}

// Plane is one plane of a multi-plane buffer.
type Plane struct {
	FD     *os.File
	Offset uint32
	Stride uint32
}

// PixmapFromBuffers wraps up to four dma-buf planes in a pixmap (DRI3 1.2).
// The planes' descriptors stay owned by the caller.
func (x *DRI3) PixmapFromBuffers(pixmap Pixmap, w Window, width, height uint16, planes []Plane, depth, bpp uint8, modifier uint64) error {
	if len(planes) < 1 || len(planes) > 4 {
		return &ProtocolError{What: "DRI3PixmapFromBuffers takes one to four planes"}
	}
	e := newRequest(x.c.o, x.Info.MajorOpcode, dri3PixmapFromBuffers)
	e.u32(uint32(pixmap))
	e.u32(uint32(w))
	e.u8(uint8(len(planes)))
	e.zero(3)
	e.u16(width)
	e.u16(height)
	fds := make([]*os.File, 0, len(planes))
	for i := range 4 {
		var st, off uint32
		if i < len(planes) {
			st, off = planes[i].Stride, planes[i].Offset
			fds = append(fds, planes[i].FD)
		}
		e.u32(st)
		e.u32(off)
	}
	e.u8(depth)
	e.u8(bpp)
	e.zero(2)
	e.u64(modifier)
	_, err := x.c.submit(e, fds, false, false)
	return err
}

// PixmapBuffers is the reply of BuffersFromPixmap: one descriptor per plane.
type PixmapBuffers struct {
	Width, Height uint16
	Modifier      uint64
	Depth, BPP    uint8
	Planes        []Plane
}

// BuffersFromPixmap exports a pixmap as dma-buf planes (DRI3 1.2). The
// caller owns the returned descriptors.
func (x *DRI3) BuffersFromPixmap(ctx context.Context, pixmap Pixmap) (*PixmapBuffers, error) {
	e := newRequest(x.c.o, x.Info.MajorOpcode, dri3BuffersFromPixmap)
	e.u32(uint32(pixmap))
	r, err := x.c.callFD(ctx, e, nil, true)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: x.c.o}
	n := int(r.Data[1])
	b := &PixmapBuffers{Width: p.u16(8), Height: p.u16(10), Modifier: p.u64(16), Depth: p.u8(24), BPP: p.u8(25)}
	strides, offsets := p.u32s(32, n), p.u32s(32+4*n, n)
	if err := p.err("DRI3BuffersFromPixmap"); err != nil || len(r.FDs) != n {
		for _, f := range r.FDs {
			f.Close()
		}
		if err == nil {
			err = &ProtocolError{What: "DRI3BuffersFromPixmap: descriptor count differs from the plane count"}
		}
		return nil, err
	}
	for i := range n {
		b.Planes = append(b.Planes, Plane{FD: r.FDs[i], Stride: strides[i], Offset: offsets[i]})
	}
	return b, nil
}

// SetDRMDeviceInUse tells the server which DRM device (major, minor) renders for a window (DRI3 1.4).
func (x *DRI3) SetDRMDeviceInUse(w Window, major, minor uint32) error {
	e := newRequest(x.c.o, x.Info.MajorOpcode, dri3SetDRMDeviceInUse)
	e.u32(uint32(w))
	e.u32(major)
	e.u32(minor)
	return x.c.send(e)
}
