package x11

import "context"

// Render is the part of the RENDER extension that makes a cursor from a
// picture with alpha.
type Render struct {
	c    *Conn
	Info ExtInfo
	// ARGB32 is the picture format of 32-bit premultiplied ARGB.
	ARGB32 uint32
}

const (
	renderQueryVersion     = 0
	renderQueryPictFormats = 1
	renderCreatePicture    = 4
	renderFreePicture      = 7
	renderCreateCursor     = 27

	pictFormatSize = 28
)

// InitRender queries RENDER and finds the ARGB32 picture format.
func InitRender(ctx context.Context, c *Conn) (*Render, error) {
	info, err := c.initExt(ctx, "RENDER")
	if err != nil {
		return nil, err
	}
	e := newRequest(c.o, info.MajorOpcode, renderQueryVersion)
	e.u32(0)
	e.u32(11)
	if _, err := c.call(ctx, e); err != nil {
		return nil, err
	}
	r, err := c.call(ctx, newRequest(c.o, info.MajorOpcode, renderQueryPictFormats))
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: c.o}
	n := int(p.u32(8))
	if err := p.err("RenderQueryPictFormats"); err != nil {
		return nil, err
	}
	if n < 0 || n > (len(r.Data)-32)/pictFormatSize {
		return nil, &ProtocolError{What: "RENDER format count exceeds the reply"}
	}
	for i := range n {
		at := 32 + i*pictFormatSize
		// Direct, depth 32, then red, green, blue and alpha shifts and masks.
		if p.u8(at+4) == 1 && p.u8(at+5) == 32 &&
			p.u16(at+8) == 16 && p.u16(at+10) == 0xff && p.u16(at+12) == 8 && p.u16(at+14) == 0xff &&
			p.u16(at+16) == 0 && p.u16(at+18) == 0xff && p.u16(at+20) == 24 && p.u16(at+22) == 0xff {
			return &Render{c: c, Info: info, ARGB32: p.u32(at)}, nil
		}
	}
	return nil, &ProtocolError{What: "RENDER offers no ARGB32 format"}
}

// CreateCursor makes cursor id from a width x height picture of premultiplied
// ARGB pixels, given as little-endian words, with the hot spot at (x, y).
func (r *Render) CreateCursor(id Cursor, root Window, pix []byte, width, height, x, y uint16) error {
	c := r.c
	if width == 0 || height == 0 || width > 512 || height > 512 || len(pix) != int(width)*int(height)*4 || x > width || y > height {
		return &ProtocolError{What: "cursor picture has a bad size"}
	}
	var ids [3]uint32
	for i := range ids {
		n, err := c.NewID()
		if err != nil {
			return err
		}
		ids[i] = n
	}
	pixmap, gc, picture := Pixmap(ids[0]), GC(ids[1]), ids[2]
	data := make([]byte, len(pix))
	copy(data, pix)
	if c.setup.ImageByteOrder == 1 { // the server reads words most significant first
		for i := 0; i < len(data); i += 4 {
			data[i], data[i+1], data[i+2], data[i+3] = data[i+3], data[i+2], data[i+1], data[i]
		}
	}
	if err := c.CreatePixmap(pixmap, 32, Drawable(root), width, height); err != nil {
		return err
	}
	defer c.FreePixmap(pixmap)
	if err := c.CreateGC(gc, Drawable(pixmap), GCValues{}); err != nil {
		return err
	}
	defer c.FreeGC(gc)
	if err := c.PutImage(2 /* ZPixmap */, Drawable(pixmap), gc, width, height, 0, 0, 0, 32, data); err != nil {
		return err
	}
	e := newRequest(c.o, r.Info.MajorOpcode, renderCreatePicture)
	e.u32(picture)
	e.u32(uint32(pixmap))
	e.u32(r.ARGB32)
	e.u32(0)
	if err := c.send(e); err != nil {
		return err
	}
	e = newRequest(c.o, r.Info.MajorOpcode, renderCreateCursor)
	e.u32(uint32(id))
	e.u32(picture)
	e.u16(x)
	e.u16(y)
	if err := c.send(e); err != nil {
		return err
	}
	e = newRequest(c.o, r.Info.MajorOpcode, renderFreePicture)
	e.u32(picture)
	return c.send(e)
}
