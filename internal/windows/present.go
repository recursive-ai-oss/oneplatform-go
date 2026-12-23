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
		len(f.Pix) < f.Stride*(f.Height-1)+f.Width*4 {
		return fmt.Errorf("oneplatform: invalid frame %dx%d stride %d with %d bytes", f.Width, f.Height, f.Stride, len(f.Pix))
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
	if w.layered {
		return w.presentLayered(f)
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
			copy(w.dib.Pixels[y*row+r.X*4:y*row+(r.X+r.Width)*4], f.Pix[y*f.Stride+r.X*4:y*f.Stride+(r.X+r.Width)*4])
		}
		w32.BitBlt(dc, r.X, r.Y, r.Width, r.Height, w.dib.DC, r.X, r.Y)
	}
	return nil
}

// presentLayered hands the system the whole picture. UpdateLayeredWindow gives
// the window the size of the bitmap, so the bitmap is the window's size and the
// frame is placed where the client area is: a maximized window that draws its
// own frame has a client area smaller than itself, and a frame may be late by a
// resize.
func (w *win) presentLayered(f backend.Frame) error {
	if w32.IsIconic(w.hwnd) {
		return nil // no size to give; the picture it had stays
	}
	outer, ok := w32.GetWindowRect(w.hwnd)
	client, ok2 := w32.GetClientRect(w.hwnd)
	if !ok || !ok2 || outer.W() <= 0 || outer.H() <= 0 || outer.W() > 32768 || outer.H() > 32768 {
		return fmt.Errorf("oneplatform: the window has no size to draw at")
	}
	if w.dib == nil || w.dib.Width != outer.W() || w.dib.Height != outer.H() {
		d, err := w32.NewDIB(outer.W(), outer.H())
		if err != nil {
			return err
		}
		if w.dib != nil {
			w.dib.Close()
		}
		w.dib = d
	}
	origin := w32.ClientToScreen(w.hwnd, w32.Point{})
	x, y := max(int(origin.X-outer.Left), 0), max(int(origin.Y-outer.Top), 0)
	width, height := min(f.Width, client.W(), outer.W()-x), min(f.Height, client.H(), outer.H()-y)
	clear(w.dib.Pixels)
	for row := range max(height, 0) {
		at := 4 * ((y+row)*outer.W() + x)
		copy(w.dib.Pixels[at:at+4*max(width, 0)], f.Pix[row*f.Stride:])
	}
	if !w32.UpdateLayered(w.hwnd, w.dib.DC, outer.W(), outer.H()) {
		return fmt.Errorf("oneplatform: the system did not take the window's picture")
	}
	return nil
}

// paint answers WM_PAINT from the bitmap; with no frame yet the class background shows.
func (w *win) paint() {
	var ps w32.PaintStruct
	dc := w32.BeginPaint(w.hwnd, &ps)
	// The system keeps a layered window's picture and draws it itself.
	if dc != 0 && w.dib != nil && !w.layered {
		r := ps.Paint
		x, y := max(int(r.Left), 0), max(int(r.Top), 0)
		ww, hh := min(int(r.Right), w.dib.Width)-x, min(int(r.Bottom), w.dib.Height)-y
		if ww > 0 && hh > 0 {
			w32.BitBlt(dc, x, y, ww, hh, w.dib.DC, x, y)
		}
	}
	w32.EndPaint(w.hwnd, &ps)
}
