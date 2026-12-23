//go:build linux

package linux

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"

	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/x11"
	"recursiveai.org/go/oneplatform/placement"
)

// presenter draws CPU frames into a window. With MIT-SHM it keeps one shared
// buffer holding the latest full frame, so an Expose redraws from it and a
// frame with damage copies only the changed rows. Without MIT-SHM it sends
// PutImage requests in slices that fit the server's request limit.
type presenter struct {
	w       *x11Win
	seg     x11.SHMSeg
	file    *os.File
	mem     []byte
	bw, bh  int
	busy    bool
	attach  bool
	pending int
}

const maxFrameBytes = 1 << 28 // 256 MiB: the largest frame the presenter will allocate

func (w *x11Win) Present(f backend.Frame) error {
	if w.closed {
		return backend.ErrClosed
	}
	if f.Width <= 0 || f.Height <= 0 || f.Width > 16384 || f.Height > 16384 || f.Width*f.Height*4 > maxFrameBytes {
		return errors.New("oneplatform: frame size out of range")
	}
	if w.pres == nil {
		w.pres = &presenter{w: w}
	}
	return w.pres.present(f)
}

func (w *x11Win) PresentWouldBlock(strict bool) bool {
	return w.pres != nil && w.pres.busy
}

func (p *presenter) free() {
	b := p.w.b
	if p.attach {
		_ = b.shm.Detach(p.seg)
		p.attach = false
	}
	if p.mem != nil {
		_ = syscall.Munmap(p.mem)
		p.mem = nil
	}
	if p.file != nil {
		p.file.Close()
		p.file = nil
	}
	p.busy = false
}

// alloc makes the shared buffer for a w by h frame; false when MIT-SHM is not usable.
func (p *presenter) alloc(w, h int) bool {
	b := p.w.b
	if b.shm == nil || !b.shm.SupportsFD() {
		return false
	}
	p.free()
	size := w * h * 4
	f, err := os.CreateTemp(shmDir(b), ".oneplatform-shm-")
	if err != nil {
		return false
	}
	os.Remove(f.Name()) // the server holds its own duplicate once attached
	if err := f.Truncate(int64(size)); err != nil {
		f.Close()
		return false
	}
	mem, err := syscall.Mmap(int(f.Fd()), 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		f.Close()
		return false
	}
	id, err := b.c.NewID()
	if err != nil {
		syscall.Munmap(mem)
		f.Close()
		return false
	}
	p.seg = x11.SHMSeg(id)
	if err := b.shm.AttachFd(p.seg, f, true); err != nil {
		syscall.Munmap(mem)
		f.Close()
		return false
	}
	p.file, p.mem, p.bw, p.bh, p.attach = f, mem, w, h, true
	return true
}

func shmDir(b *x11Backend) string {
	if st, err := os.Stat("/dev/shm"); err == nil && st.IsDir() {
		return "/dev/shm"
	}
	if d := b.cfg.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return d
	}
	return os.TempDir()
}

func (p *presenter) present(f backend.Frame) error {
	w := p.w
	b := w.b
	full := f.Damage == nil || p.bw != f.Width || p.bh != f.Height || p.mem == nil
	damage := f.Damage
	if full {
		damage = []placement.Rect{{Width: f.Width, Height: f.Height}}
	}
	if p.mem == nil || p.bw != f.Width || p.bh != f.Height {
		if !p.alloc(f.Width, f.Height) {
			return p.putImage(f, damage)
		}
	}
	if p.busy {
		b.waitFor(2*time.Second, func() bool { return !p.busy })
		p.busy = false
	}
	for _, r := range damage {
		r = r.Intersect(placement.Rect{Width: f.Width, Height: f.Height})
		if r.Empty() {
			continue
		}
		for y := r.Y; y < r.Y+r.Height; y++ {
			copy(p.mem[(y*f.Width+r.X)*4:(y*f.Width+r.X+r.Width)*4], f.Pix[y*f.Stride+r.X*4:y*f.Stride+(r.X+r.Width)*4])
		}
		err := b.shm.PutImage(x11.SHMPutImageParams{Drawable: x11.Drawable(w.xid), GC: w.gc,
			TotalWidth: uint16(f.Width), TotalHeight: uint16(f.Height), SrcX: uint16(r.X), SrcY: uint16(r.Y),
			SrcWidth: uint16(r.Width), SrcHeight: uint16(r.Height), DstX: int16(r.X), DstY: int16(r.Y),
			Depth: w.depth(), Format: 2, SendEvent: true, Seg: p.seg, Offset: 0})
		if err != nil {
			return err
		}
		p.pending++
		p.busy = true
	}
	return nil
}

// putImage is the path without shared memory.
func (p *presenter) putImage(f backend.Frame, damage []placement.Rect) error {
	w := p.w
	b := w.b
	maxRows := (b.c.MaxRequestBytes() - 64) / (f.Width * 4)
	for _, r := range damage {
		r = r.Intersect(placement.Rect{Width: f.Width, Height: f.Height})
		if r.Empty() {
			continue
		}
		rows := max(1, min(r.Height, (b.c.MaxRequestBytes()-64)/(r.Width*4)))
		_ = maxRows
		for y := r.Y; y < r.Y+r.Height; y += rows {
			n := min(rows, r.Y+r.Height-y)
			buf := make([]byte, 0, r.Width*n*4)
			for yy := y; yy < y+n; yy++ {
				buf = append(buf, f.Pix[yy*f.Stride+r.X*4:yy*f.Stride+(r.X+r.Width)*4]...)
			}
			if err := b.c.PutImage(2, x11.Drawable(w.xid), w.gc, uint16(r.Width), uint16(n), int16(r.X), int16(y), 0, w.depth(), buf); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *presenter) completed(seg x11.SHMSeg) {
	if seg != p.seg {
		return
	}
	if p.pending > 0 {
		p.pending--
	}
	if p.pending == 0 {
		p.busy = false
	}
}

// expose redraws an exposed rectangle from the shared buffer.
func (p *presenter) expose(x, y, w, h int) {
	if p.mem == nil || p.w.closed {
		return
	}
	r := placement.Rect{X: x, Y: y, Width: w, Height: h}.Intersect(placement.Rect{Width: p.bw, Height: p.bh})
	if r.Empty() || p.busy {
		return
	}
	b := p.w.b
	if err := b.shm.PutImage(x11.SHMPutImageParams{Drawable: x11.Drawable(p.w.xid), GC: p.w.gc,
		TotalWidth: uint16(p.bw), TotalHeight: uint16(p.bh), SrcX: uint16(r.X), SrcY: uint16(r.Y),
		SrcWidth: uint16(r.Width), SrcHeight: uint16(r.Height), DstX: int16(r.X), DstY: int16(r.Y),
		Depth: p.w.depth(), Format: 2, SendEvent: true, Seg: p.seg}); err == nil {
		p.pending++
		p.busy = true
	}
}

func (p *presenter) resized(w, h int) {}

var _ = context.Background
