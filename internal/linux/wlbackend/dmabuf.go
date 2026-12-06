//go:build linux

package wlbackend

import (
	"context"
	"errors"
	"time"

	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/linux/wl"
)

// dmaKey identifies one exported GPU buffer; frames sharing it share one
// wl_buffer import.
type dmaKey struct {
	key           uint64
	width, height int
	fourcc        uint32
	modifier      uint64
}

// CanPresentDMABuf reports whether the compositor imports dma-bufs and the
// window is an ordinary surface (a client-side frame cannot hold GPU frames).
func (w *wlWindow) CanPresentDMABuf() bool {
	if w.closed || w.b.d.DmabufDevice() == nil && len(w.b.d.DmabufFormats()) == 0 {
		return false
	}
	l, t, r, b := w.win.Frame()
	return l+t+r+b == 0
}

// PresentDMABuf imports the frame once per buffer (zwp_linux_dmabuf_v1
// create_immed) and attaches it, after waiting for the render fence.
// Release runs when the compositor stops reading the buffer.
func (w *wlWindow) PresentDMABuf(f backend.DMABufFrame) error {
	if w.closed {
		return backend.ErrClosed
	}
	if !w.CanPresentDMABuf() {
		return backend.ErrUnsupported
	}
	if f.Width <= 0 || f.Height <= 0 || f.Width > 16384 || f.Height > 16384 {
		return errors.New("oneplatform: frame size out of range")
	}
	if n := len(f.Planes); n < 1 || n > 4 {
		return errors.New("oneplatform: dma-buf frame needs one to four planes")
	}
	k := dmaKey{f.Key, f.Width, f.Height, f.Fourcc, f.Modifier}
	b := w.dma[k]
	if b == nil {
		planes := make([]wl.DmabufPlane, len(f.Planes))
		for i, p := range f.Planes {
			planes[i] = wl.DmabufPlane{FD: p.FD, Offset: p.Offset, Stride: p.Stride}
		}
		var err error
		if b, err = w.b.d.ImportDmabuf(f.Width, f.Height, f.Fourcc, f.Modifier, planes); err != nil {
			return err
		}
		if w.dma == nil {
			w.dma = map[dmaKey]*wl.DmabufBuffer{}
		}
		w.dma[k] = b
	}
	release := f.Release
	b.OnRelease = func() {
		if release != nil {
			release()
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return w.win.PresentDmabuf(ctx, b, f.Ready)
}

// DMABufFormats reports what the window's surface feedback lists for the
// compositor's main device, grouped by format.
func (w *wlWindow) DMABufFormats() ([]backend.DMABufFormat, error) {
	if w.closed {
		return nil, backend.ErrClosed
	}
	fb := w.win.DmabufFeedback()
	flat := fb.MainDeviceFormats()
	if len(flat) == 0 {
		return nil, backend.ErrDMABufUnsupported
	}
	return GroupFormats(flat), nil
}

// GroupFormats gathers modifiers under their format, keeping the order of
// first appearance for both.
func GroupFormats(flat []wl.DmabufFormat) []backend.DMABufFormat {
	var out []backend.DMABufFormat
	at := map[uint32]int{}
	for _, e := range flat {
		i, ok := at[e.Fourcc]
		if !ok {
			i = len(out)
			at[e.Fourcc] = i
			out = append(out, backend.DMABufFormat{Fourcc: e.Fourcc})
		}
		out[i].Modifiers = append(out[i].Modifiers, e.Modifier)
	}
	return out
}
