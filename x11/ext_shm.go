package x11

import (
	"context"
	"os"
)

// SHM is the MIT-SHM extension: images exchanged through shared memory.
// Segments are shared by passing a file descriptor (version 1.2), so the
// client maps a file with syscall.Mmap and hands the descriptor over; no
// System V shared memory is involved.
type SHM struct {
	c    *Conn
	Info ExtInfo
	// Major, Minor is the version the server implements.
	Major, Minor uint16
	// SharedPixmaps reports whether CreatePixmap is supported.
	SharedPixmaps bool
	// PixmapFormat is the ZPixmap format server pixmaps use for shared images.
	PixmapFormat uint8
}

const (
	shmQueryVersion = 0
	shmAttach       = 1
	shmDetach       = 2
	shmPutImage     = 3
	shmGetImage     = 4
	shmCreatePixmap = 5
	shmAttachFd     = 6
	shmCreateSeg    = 7
)

// SHMSeg is a shared memory segment id.
type SHMSeg uint32

// InitSHM queries MIT-SHM and returns it, or an error wrapping ErrNoExtension.
func InitSHM(ctx context.Context, c *Conn) (*SHM, error) {
	info, err := c.initExt(ctx, "MIT-SHM")
	if err != nil {
		return nil, err
	}
	e := newRequest(c.o, info.MajorOpcode, shmQueryVersion)
	r, err := c.call(ctx, e)
	if err != nil {
		return nil, err
	}
	p := &reader{b: r.Data, o: c.o}
	s := &SHM{c: c, Info: info, SharedPixmaps: p.u8(1) != 0, Major: p.u16(8), Minor: p.u16(10), PixmapFormat: p.u8(16)}
	if err := p.err("ShmQueryVersion"); err != nil {
		return nil, err
	}
	c.registerExt(&extEvents{name: "MIT-SHM", major: info.MajorOpcode, first: info.FirstEvent, count: 1,
		firstError: info.FirstError, errCount: 1, decode: decodeSHMEvent})
	return s, nil
}

// SupportsFD reports whether AttachFd and CreateSegment are available (version 1.2).
func (s *SHM) SupportsFD() bool { return s.Major > 1 || (s.Major == 1 && s.Minor >= 2) }

// Attach attaches a System V segment by id. Prefer AttachFd.
func (s *SHM) Attach(seg SHMSeg, shmid uint32, readOnly bool) error {
	e := newRequest(s.c.o, s.Info.MajorOpcode, shmAttach)
	e.u32(uint32(seg))
	e.u32(shmid)
	e.bool(readOnly)
	e.zero(3)
	return s.c.send(e)
}

// AttachFd attaches the memory behind f as segment seg. The server maps the
// file itself, so f must be a shareable file (a memfd or an unlinked file in
// /dev/shm) at least as large as the images used. f stays open and owned by
// the caller; the server holds its own duplicate.
func (s *SHM) AttachFd(seg SHMSeg, f *os.File, readOnly bool) error {
	e := newRequest(s.c.o, s.Info.MajorOpcode, shmAttachFd)
	e.u32(uint32(seg))
	e.bool(readOnly)
	e.zero(3)
	_, err := s.c.submit(e, []*os.File{f}, false, false)
	return err
}

// Detach detaches a segment.
func (s *SHM) Detach(seg SHMSeg) error {
	e := newRequest(s.c.o, s.Info.MajorOpcode, shmDetach)
	e.u32(uint32(seg))
	return s.c.send(e)
}

// SHMPutImageParams are the arguments of SHM PutImage. The image lies in the
// segment at Offset with rows TotalWidth pixels wide and TotalHeight high;
// the SrcX..SrcHeight rectangle of it is drawn at (DstX, DstY). With
// SendEvent set the server answers with an SHMCompletionEvent when it has
// finished reading the memory, after which the buffer may be reused.
type SHMPutImageParams struct {
	Drawable                        Drawable
	GC                              GC
	TotalWidth, TotalHeight         uint16
	SrcX, SrcY, SrcWidth, SrcHeight uint16
	DstX, DstY                      int16
	Depth, Format                   uint8
	SendEvent                       bool
	Seg                             SHMSeg
	Offset                          uint32
}

// PutImage draws an image that lives in a shared segment.
func (s *SHM) PutImage(p SHMPutImageParams) error {
	e := newRequest(s.c.o, s.Info.MajorOpcode, shmPutImage)
	e.u32(uint32(p.Drawable))
	e.u32(uint32(p.GC))
	e.u16(p.TotalWidth)
	e.u16(p.TotalHeight)
	e.u16(p.SrcX)
	e.u16(p.SrcY)
	e.u16(p.SrcWidth)
	e.u16(p.SrcHeight)
	e.i16(p.DstX)
	e.i16(p.DstY)
	e.u8(p.Depth)
	e.u8(p.Format)
	e.bool(p.SendEvent)
	e.u8(0)
	e.u32(uint32(p.Seg))
	e.u32(p.Offset)
	return s.c.send(e)
}

// GetImage reads a drawable's pixels into a shared segment and returns the
// visual and the byte size written.
func (s *SHM) GetImage(ctx context.Context, d Drawable, x, y int16, width, height uint16, planeMask uint32, format uint8, seg SHMSeg, offset uint32) (VisualID, uint32, error) {
	e := newRequest(s.c.o, s.Info.MajorOpcode, shmGetImage)
	e.u32(uint32(d))
	e.i16(x)
	e.i16(y)
	e.u16(width)
	e.u16(height)
	e.u32(planeMask)
	e.u8(format)
	e.zero(3)
	e.u32(uint32(seg))
	e.u32(offset)
	r, err := s.c.call(ctx, e)
	if err != nil {
		return 0, 0, err
	}
	p := &reader{b: r.Data, o: s.c.o}
	return VisualID(p.u32(8)), p.u32(12), p.err("ShmGetImage")
}

// CreatePixmap creates a pixmap whose pixels live in a shared segment.
func (s *SHM) CreatePixmap(pid Pixmap, d Drawable, width, height uint16, depth uint8, seg SHMSeg, offset uint32) error {
	e := newRequest(s.c.o, s.Info.MajorOpcode, shmCreatePixmap)
	e.u32(uint32(pid))
	e.u32(uint32(d))
	e.u16(width)
	e.u16(height)
	e.u8(depth)
	e.zero(3)
	e.u32(uint32(seg))
	e.u32(offset)
	return s.c.send(e)
}

// CreateSegment asks the server to create a segment of size bytes and
// returns its file descriptor, which the caller owns and maps.
func (s *SHM) CreateSegment(ctx context.Context, seg SHMSeg, size uint32, readOnly bool) (*os.File, error) {
	e := newRequest(s.c.o, s.Info.MajorOpcode, shmCreateSeg)
	e.u32(uint32(seg))
	e.u32(size)
	e.bool(readOnly)
	e.zero(3)
	r, err := s.c.callFD(ctx, e, nil, true)
	if err != nil {
		return nil, err
	}
	if len(r.FDs) != 1 {
		for _, f := range r.FDs {
			f.Close()
		}
		return nil, &ProtocolError{What: "ShmCreateSegment: reply carried no file descriptor"}
	}
	return r.FDs[0], nil
}

// SHMCompletionEvent reports that the server finished a SHM PutImage that asked for it.
type SHMCompletionEvent struct {
	Sequence   uint16
	Drawable   Drawable
	MinorEvent uint16
	MajorEvent uint8
	Seg        SHMSeg
	Offset     uint32
}

func (*SHMCompletionEvent) isEvent() {}

func decodeSHMEvent(rel uint8, raw []byte, o byteOrder) Event {
	if rel != 0 {
		return nil
	}
	r := &reader{b: raw, o: o}
	return &SHMCompletionEvent{Sequence: r.u16(2), Drawable: Drawable(r.u32(4)), MinorEvent: r.u16(8),
		MajorEvent: r.u8(10), Seg: SHMSeg(r.u32(12)), Offset: r.u32(16)}
}
