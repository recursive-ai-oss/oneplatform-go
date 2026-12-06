//go:build windows

package windows

import (
	"fmt"

	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/placement"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// Present copies the frame's damaged rectangles into the window's bitmap and
// blits them to the screen. Pixels are BGRA, the layout of a 32-bit DIB.
func (w *win) Present(f backend.Frame) error {
	if f.Width <= 0 || f.Height <= 0 || f.Width > 32768 || f.Height > 32768 || f.Stride < f.Width*4 ||
		len(f.Pixels) < f.Stride*(f.Height-1)+f.Width*4 {
		return fmt.Errorf("oneplatform: invalid frame %dx%d stride %d with %d bytes", f.Width, f.Height, f.Stride, len(f.Pixels))
	}
	var err error
	if !w.b.do(func() { err = w.present(f) }) {
		return backend.ErrClosed
	}
	return err
}

func (w *win) present(f backend.Frame) error {
	if w.closed {
		return backend.ErrClosed
	}
	damage := f.Damage
	if w.dib == nil || w.dib.Width != f.Width || w.dib.Height != f.Height {
		d, err := w32.NewDIB(f.Width, f.Height)
		if err != nil {
			return err
		}
		if w.dib != nil {
			w.dib.Close()
		}
		w.dib = d
		damage = nil
	}
	full := placement.Rect{Width: f.Width, Height: f.Height}
	if len(damage) == 0 {
		damage = []placement.Rect{full}
	}
	dc := w32.GetDC(w.hwnd)
	if dc == 0 {
		return fmt.Errorf("oneplatform: no device context for the window")
	}
	defer w32.ReleaseDC(w.hwnd, dc)
	row := f.Width * 4
	for _, r := range damage {
		r = r.Intersect(full)
		if r.Empty() {
			continue
		}
		for y := r.Y; y < r.Y+r.Height; y++ {
			copy(w.dib.Pixels[y*row+r.X*4:y*row+(r.X+r.Width)*4], f.Pixels[y*f.Stride+r.X*4:y*f.Stride+(r.X+r.Width)*4])
		}
		w32.BitBlt(dc, r.X, r.Y, r.Width, r.Height, w.dib.DC, r.X, r.Y)
	}
	return nil
}

// paint answers WM_PAINT from the bitmap; with no frame yet the class background shows.
func (w *win) paint() {
	var ps w32.PaintStruct
	dc := w32.BeginPaint(w.hwnd, &ps)
	if dc != 0 && w.dib != nil {
		r := ps.Paint
		x, y := max(int(r.Left), 0), max(int(r.Top), 0)
		ww, hh := min(int(r.Right), w.dib.Width)-x, min(int(r.Bottom), w.dib.Height)-y
		if ww > 0 && hh > 0 {
			w32.BitBlt(dc, x, y, ww, hh, w.dib.DC, x, y)
		}
	}
	w32.EndPaint(w.hwnd, &ps)
}
