//go:build linux

package linux

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"time"

	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/x11"
)

// DRM fourcc codes the DRI3 path accepts: both are 32 bits per pixel and the
// server treats the window's depth-24 visual as having no alpha.
const (
	fourccXRGB8888 = 0x34325258 // 'XR24'
	fourccARGB8888 = 0x34325241 // 'AR24'
)

type dmaKey struct {
	key      uint64
	w, h     int
	fourcc   uint32
	modifier uint64
}

type dmaEntry struct {
	pix x11.Pixmap
}

// dmaPresenter imports exported GPU buffers as DRI3 pixmaps, one per buffer,
// and shows them with Present. A pixmap stays imported until the window closes.
type dmaPresenter struct {
	w       *x11Win
	eid     uint32
	pix     map[dmaKey]*dmaEntry
	serial  uint32
	release map[uint32]func()
}

// DMABufFormats asks DRI3 1.2 which modifiers the server takes for the
// window's depth 24 (XRGB8888) and depth 32 (ARGB8888) pixmaps. Window
// modifiers come first, then the screen's.
func (w *x11Win) DMABufFormats() ([]backend.DMABufFormat, error) {
	if w.closed {
		return nil, backend.ErrClosed
	}
	if !w.CanPresentDMABuf() {
		return nil, backend.ErrDMABufUnsupported
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var out []backend.DMABufFormat
	for _, f := range []struct {
		depth  uint8
		fourcc uint32
	}{{24, fourccXRGB8888}, {32, fourccARGB8888}} {
		m, err := w.b.dri3.GetSupportedModifiers(ctx, x11.Window(w.xid), f.depth, 32)
		if err != nil {
			var xe *x11.Error
			if errors.As(err, &xe) { // Match or similar: this depth is unavailable
				continue
			}
			return nil, err
		}
		if mods := mergeModifiers(m.Window, m.Screen); len(mods) > 0 {
			out = append(out, backend.DMABufFormat{Fourcc: f.fourcc, Modifiers: mods})
		}
	}
	if len(out) == 0 {
		return nil, backend.ErrDMABufUnsupported
	}
	return out, nil
}

// mergeModifiers joins the window's and the screen's modifiers without
// duplicates, window first.
func mergeModifiers(win, screen []uint64) []uint64 {
	var out []uint64
	seen := map[uint64]bool{}
	for _, l := range [][]uint64{win, screen} {
		for _, m := range l {
			if !seen[m] {
				seen[m] = true
				out = append(out, m)
			}
		}
	}
	return out
}

func (w *x11Win) CanPresentDMABuf() bool {
	b := w.b
	return b.dri3 != nil && b.pres != nil && b.dri3.Major >= 1 && (b.dri3.Major > 1 || b.dri3.Minor >= 2) && b.pres.Major >= 1
}

// PresentDMABuf follows DRI3 1.2 PixmapFromBuffers and Present 1.0 PresentPixmap.
// The sync_file is waited on in this process rather than handed to the server,
// because Present's fences are xshmfence objects, not sync files.
func (w *x11Win) PresentDMABuf(f backend.DMABufFrame) error {
	if w.closed {
		return backend.ErrClosed
	}
	if !w.CanPresentDMABuf() {
		return backend.ErrUnsupported
	}
	if f.Width <= 0 || f.Height <= 0 || f.Width > 16384 || f.Height > 16384 {
		return errors.New("oneplatform: frame size out of range")
	}
	if f.Fourcc != fourccXRGB8888 && f.Fourcc != fourccARGB8888 {
		return fmt.Errorf("oneplatform: dma-buf format %#x is not 32-bit RGB: %w", f.Fourcc, backend.ErrUnsupported)
	}
	if n := len(f.Planes); n < 1 || n > 4 {
		return errors.New("oneplatform: dma-buf frame needs one to four planes")
	}
	if w.dma == nil {
		w.dma = &dmaPresenter{w: w, pix: map[dmaKey]*dmaEntry{}, release: map[uint32]func(){}}
		eid, err := w.b.c.NewID()
		if err != nil {
			return err
		}
		w.dma.eid = eid
		if err := w.b.pres.SelectInput(eid, x11.Window(w.xid), x11.PresentIdleNotifyMask); err != nil {
			return err
		}
	}
	return w.dma.present(f)
}

func (p *dmaPresenter) present(f backend.DMABufFrame) error {
	b := p.w.b
	k := dmaKey{f.Key, f.Width, f.Height, f.Fourcc, f.Modifier}
	e := p.pix[k]
	if e == nil {
		id, err := b.c.NewPixmapID()
		if err != nil {
			return err
		}
		planes := make([]x11.Plane, len(f.Planes))
		for i, pl := range f.Planes {
			planes[i] = x11.Plane{FD: pl.FD, Offset: pl.Offset, Stride: pl.Stride}
		}
		if err := b.dri3.PixmapFromBuffers(id, x11.Window(p.w.xid), uint16(f.Width), uint16(f.Height), planes, 24, 32, f.Modifier); err != nil {
			return err
		}
		e = &dmaEntry{pix: id}
		p.pix[k] = e
	}
	if f.Ready != nil {
		if err := waitSyncFile(f.Ready, 2*time.Second); err != nil {
			return err
		}
	}
	p.serial++
	if f.Release != nil {
		p.release[p.serial] = f.Release
	}
	return b.pres.Pixmap(x11.PresentPixmapParams{Window: x11.Window(p.w.xid), Pixmap: e.pix, Serial: p.serial,
		Options: x11.PresentOptionAsync | x11.PresentOptionCopy})
}

func (p *dmaPresenter) idle(serial uint32) {
	if fn := p.release[serial]; fn != nil {
		delete(p.release, serial)
		fn()
	}
}

func (p *dmaPresenter) free() {
	for k, e := range p.pix {
		_ = p.w.b.c.FreePixmap(e.pix)
		delete(p.pix, k)
	}
	for s, fn := range p.release {
		delete(p.release, s)
		fn()
	}
}

// waitSyncFile blocks until a sync_file signals (it becomes readable) or the
// timeout passes. select(2) is used because it needs no pointers; descriptors
// at 1024 and above cannot be waited on and are reported as an error.
func waitSyncFile(f interface{ Fd() uintptr }, d time.Duration) error {
	fd := int(f.Fd())
	if fd < 0 || fd >= 1024 {
		return errors.New("oneplatform: sync file descriptor out of select range")
	}
	var set syscall.FdSet
	set.Bits[fd/64] |= 1 << (uint(fd) % 64)
	tv := syscall.NsecToTimeval(int64(d))
	for {
		n, err := syscall.Select(fd+1, &set, nil, nil, &tv)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return errors.New("oneplatform: timed out waiting for the GPU")
		}
		return nil
	}
}
