//go:build linux

package wl

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"

	"recursiveai.org/go/oneplatform/placement"
	"recursiveai.org/go/oneplatform/wayland"
)

// GPU presentation over zwp_linux_dmabuf_v1: a renderer exports its images as
// dma-buf descriptors (fourcc, modifier, planes), the window imports each as a
// wl_buffer once and attaches it on every frame. The renderer's completion
// fence is a sync_file descriptor that is waited on before the commit
// (linux-explicit-synchronization is not used), so the compositor never
// samples an unfinished image.

// Bounds on what the compositor's feedback may claim.
const (
	maxFormatTable   = 1 << 20
	maxDmabufFormats = 1 << 16
	maxPlanes        = 4
)

// ErrNoDmabuf is returned when the compositor lacks zwp_linux_dmabuf_v1.
var ErrNoDmabuf = fmt.Errorf("%w: zwp_linux_dmabuf_v1", ErrUnsupported)

// DmabufFormat is a pixel format and layout modifier the compositor can
// import.
type DmabufFormat struct {
	Fourcc   uint32
	Modifier uint64
}

// DmabufPlane is one plane of an exported image. FD stays owned by the
// caller; the compositor gets its own duplicate.
type DmabufPlane struct {
	FD             *os.File
	Offset, Stride uint32
}

// dmabufState holds what the feedback object reported.
type dmabufState struct {
	fb      *wayland.ZwpLinuxDmabufFeedbackV1
	table   []DmabufFormat
	formats []DmabufFormat
	seen    map[DmabufFormat]bool
	device  []byte
}

// initDmabuf subscribes to the compositor's format feedback (version 4) or
// the older per-format events.
func (d *Display) initDmabuf() {
	if d.dmabuf == nil {
		return
	}
	st := &d.dmabufInfo
	st.seen = map[DmabufFormat]bool{}
	add := func(f DmabufFormat) {
		if len(st.formats) < maxDmabufFormats && !st.seen[f] {
			st.seen[f] = true
			st.formats = append(st.formats, f)
		}
	}
	if d.dmabuf.Version() >= 4 {
		fb := d.dmabuf.GetDefaultFeedback()
		st.fb = fb
		fb.OnMainDevice(func(dev []byte) { st.device = append(st.device[:0], dev...) })
		fb.OnFormatTable(func(fd *os.File, size uint32) {
			defer fd.Close()
			st.table = readFormatTable(io.NewSectionReader(fd, 0, int64(size)), size)
		})
		fb.OnTrancheFormats(func(idx []byte) {
			for i := 0; i+2 <= len(idx); i += 2 {
				n := int(binary.LittleEndian.Uint16(idx[i:]))
				if n < len(st.table) {
					add(st.table[n])
				}
			}
		})
		return
	}
	d.dmabuf.OnFormat(func(f uint32) { add(DmabufFormat{Fourcc: f}) })
	d.dmabuf.OnModifier(func(f, hi, lo uint32) { add(DmabufFormat{Fourcc: f, Modifier: uint64(hi)<<32 | uint64(lo)}) })
}

// readFormatTable decodes the compositor's format table: entries of format
// (u32), padding (u32) and modifier (u64), little endian
// (linux-dmabuf-v1, zwp_linux_dmabuf_feedback_v1.format_table). The claimed
// size is checked first, and a short table yields the whole entries it has.
func readFormatTable(r io.Reader, size uint32) []DmabufFormat {
	if size == 0 || size > maxFormatTable {
		return nil
	}
	buf := make([]byte, size)
	n, _ := io.ReadFull(r, buf)
	buf = buf[:n/16*16]
	out := make([]DmabufFormat, 0, len(buf)/16)
	for i := 0; i < len(buf); i += 16 {
		out = append(out, DmabufFormat{
			Fourcc:   binary.LittleEndian.Uint32(buf[i:]),
			Modifier: binary.LittleEndian.Uint64(buf[i+8:]),
		})
	}
	return out
}

// DmabufFormats lists the formats and modifiers the compositor imports, in
// its order of preference (the first tranche first). Empty without the
// protocol.
func (d *Display) DmabufFormats() []DmabufFormat {
	return append([]DmabufFormat(nil), d.dmabufInfo.formats...)
}

// DmabufDevice returns the compositor's preferred render device (dev_t bytes
// as the protocol sends them), nil when unknown.
func (d *Display) DmabufDevice() []byte { return append([]byte(nil), d.dmabufInfo.device...) }

// DmabufBuffer is an imported GPU image.
type DmabufBuffer struct {
	buf           *wayland.Buffer
	Width, Height int
	busy          bool
	dead          bool
	// OnRelease, when set, is called on the loop goroutine each time the
	// compositor stops reading the buffer.
	OnRelease func()
}

// Busy reports whether the compositor still reads the buffer: do not render
// into the image until it is released.
func (b *DmabufBuffer) Busy() bool { return b.busy }

// Destroy releases the wl_buffer; the image itself stays the caller's.
func (b *DmabufBuffer) Destroy() {
	if !b.dead {
		b.dead = true
		b.buf.Destroy()
	}
}

// ImportDmabuf makes a wl_buffer from an exported image with
// zwp_linux_buffer_params_v1.create_immed. A format the compositor rejects is
// a protocol error that ends the connection, so the format is checked against
// DmabufFormats first.
func (d *Display) ImportDmabuf(width, height int, fourcc uint32, modifier uint64, planes []DmabufPlane) (*DmabufBuffer, error) {
	if d.dmabuf == nil {
		return nil, ErrNoDmabuf
	}
	if width <= 0 || height <= 0 || width > 1<<16 || height > 1<<16 {
		return nil, fmt.Errorf("wl: dmabuf size %dx%d", width, height)
	}
	if len(planes) == 0 || len(planes) > maxPlanes {
		return nil, fmt.Errorf("wl: dmabuf with %d planes", len(planes))
	}
	if d.dmabuf.Version() < 3 {
		return nil, errors.New("wl: the compositor's linux-dmabuf version has no create_immed")
	}
	if !d.dmabufOffers(fourcc, modifier) {
		return nil, fmt.Errorf("wl: the compositor does not import format %#x with modifier %#x", fourcc, modifier)
	}
	p := d.dmabuf.CreateParams()
	for i, pl := range planes {
		p.Add(pl.FD, uint32(i), pl.Offset, pl.Stride, uint32(modifier>>32), uint32(modifier))
	}
	b := &DmabufBuffer{Width: width, Height: height}
	b.buf = p.CreateImmed(int32(width), int32(height), fourcc, 0)
	b.buf.OnRelease(func() {
		b.busy = false
		if b.OnRelease != nil {
			b.OnRelease()
		}
	})
	p.Destroy()
	return b, nil
}

func (d *Display) dmabufOffers(fourcc uint32, mod uint64) bool {
	if len(d.dmabufInfo.formats) == 0 {
		return true // nothing reported: let the compositor judge
	}
	return d.dmabufInfo.seen[DmabufFormat{Fourcc: fourcc, Modifier: mod}]
}

// WaitSync waits until the sync_file descriptor is signalled (its fence
// completed), ctx ends or 2 s pass. The descriptor is not closed.
func WaitSync(ctx context.Context, fd *os.File) error {
	if fd == nil {
		return nil
	}
	n := int(fd.Fd())
	if n < 0 || n >= 1024 {
		return errors.New("wl: sync file descriptor out of select range")
	}
	// A sync_file is readable once signalled. select(2) is used rather than the
	// runtime poller (an edge-triggered epoll registration of an already
	// signalled fence can miss its wake-up) and needs no pointers; it runs in
	// short slices so ctx is honoured.
	deadline := time.Now().Add(2 * time.Second)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		left := time.Until(deadline)
		if left <= 0 {
			return os.ErrDeadlineExceeded
		}
		var set syscall.FdSet
		set.Bits[n/64] |= 1 << (uint(n) % 64)
		tv := syscall.NsecToTimeval(int64(min(left, 20*time.Millisecond)))
		r, err := syscall.Select(n+1, &set, nil, nil, &tv)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		if r > 0 {
			return nil
		}
	}
}

// PresentDmabuf attaches an imported image to the window and commits it. ready
// is the renderer's completion fence (nil when the image is already complete);
// it is waited for before the commit. damage is in buffer pixels, none meaning
// the whole image. The buffer must not be rendered into again until Busy
// reports false.
func (w *Window) PresentDmabuf(ctx context.Context, b *DmabufBuffer, ready *os.File, damage ...placement.Rect) error {
	if w.closed {
		return ErrClosed
	}
	if !w.configured {
		return ErrNotConfigured
	}
	if b.dead {
		return errors.New("wl: dmabuf buffer destroyed")
	}
	if b.busy {
		return ErrBusy
	}
	if err := WaitSync(ctx, ready); err != nil {
		return fmt.Errorf("wl: waiting for the render fence: %w", err)
	}
	if lt, tp, rt, bt := w.Frame(); lt+tp+rt+bt > 0 {
		return fmt.Errorf("%w: GPU frames cannot be drawn into a client-side frame", ErrUnsupported)
	}
	integer := w.vp == nil || (!w.fracScale && w.scale == float64(int(w.scale)))
	if integer {
		sc := int(w.scale)
		if b.Width%sc != 0 || b.Height%sc != 0 {
			return fmt.Errorf("wl: image %dx%d is not a multiple of the scale %d", b.Width, b.Height, sc)
		}
		if int32(sc) != w.bufScale {
			w.surf.SetBufferScale(int32(sc))
			w.bufScale = int32(sc)
		}
	} else {
		w.vp.SetDestination(int32(w.cw), int32(w.ch))
	}
	w.surf.Attach(b.buf, 0, 0)
	b.busy = true
	if len(damage) == 0 {
		w.surf.DamageBuffer(0, 0, int32(b.Width), int32(b.Height))
	}
	for _, r := range damage {
		r = clampRect(r, b.Width, b.Height)
		if r.Width > 0 && r.Height > 0 {
			w.surf.DamageBuffer(int32(r.X), int32(r.Y), int32(r.Width), int32(r.Height))
		}
	}
	cb := w.surf.Frame()
	w.frameCB = cb
	w.framePending = true
	cb.OnDone(func(t uint32) {
		if w.frameCB == cb {
			w.framePending = false
			w.emit(FrameEvent{Time: t})
		}
	})
	w.surf.Commit()
	return nil
}
