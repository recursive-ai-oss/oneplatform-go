//go:build windows

package shell

import (
	"context"
	"errors"
	"fmt"
	"image"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
	"recursiveai.org/go/oneplatform/internal/winshell"
)

// bgraToNRGBA copies GDI's BGRX rows into an opaque image.
func bgraToNRGBA(pix []byte, w, h, stride int, crop image.Rectangle) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, crop.Dx(), crop.Dy()))
	for y := 0; y < crop.Dy(); y++ {
		src := pix[(crop.Min.Y+y)*stride+crop.Min.X*4:]
		dst := out.Pix[y*out.Stride:]
		for x := 0; x < crop.Dx(); x++ {
			dst[x*4+0], dst[x*4+1], dst[x*4+2], dst[x*4+3] = src[x*4+2], src[x*4+1], src[x*4], 255
		}
	}
	return out
}

// ScreenshotWindow captures one window as the system composes it, even when
// other windows cover it (PrintWindow with PW_RENDERFULLCONTENT). With
// clientOnly the picture is the client area, otherwise the whole window as
// GetWindowRect measures it, including the frame. Pixels are physical.
func (d *WindowsDesktop) ScreenshotWindow(ctx context.Context, hwnd uintptr, clientOnly bool) (*image.NRGBA, error) {
	if err := d.live(); err != nil {
		return nil, err
	}
	w32.SetPerMonitorDPIAwareV2()
	wr, ok := w32.GetWindowRect(hwnd)
	if !ok || wr.W() <= 0 || wr.H() <= 0 {
		return nil, fmt.Errorf("shell: window %#x is not there", hwnd)
	}
	dib, err := w32.NewDIB(wr.W(), wr.H())
	if err != nil {
		return nil, err
	}
	defer dib.Close()
	const pwRenderFullContent = 2
	if !w32.PrintWindow(hwnd, dib.DC, pwRenderFullContent) {
		return nil, errors.New("shell: PrintWindow failed")
	}
	w32.GdiFlush()
	crop := image.Rect(0, 0, wr.W(), wr.H())
	if clientOnly {
		cr, _ := w32.GetClientRect(hwnd)
		o := w32.ClientToScreen(hwnd, w32.Point{})
		x, y := int(o.X-wr.Left), int(o.Y-wr.Top)
		crop = image.Rect(x, y, x+cr.W(), y+cr.H()).Intersect(crop)
	}
	return bgraToNRGBA(dib.Pixels, dib.Width, dib.Height, dib.Stride, crop), nil
}

// ScreenshotRegion lets the user drag a rectangle over a dimmed copy of the
// desktop and returns the pixels of that rectangle as they were before the
// overlay appeared. Escape or a right click returns [ErrCancelled]; a
// rectangle with no area is [ErrCancelled] too. Cancelling ctx removes the
// overlay.
func (d *WindowsDesktop) ScreenshotRegion(ctx context.Context) (*image.NRGBA, error) {
	if err := d.live(); err != nil {
		return nil, err
	}
	w32.SetPerMonitorDPIAwareV2()
	vx, vy, vw, vh := w32.GetSystemMetrics(76), w32.GetSystemMetrics(77), w32.GetSystemMetrics(78), w32.GetSystemMetrics(79)
	dib, err := w32.NewDIB(vw, vh)
	if err != nil {
		return nil, err
	}
	defer dib.Close()
	screen := w32.GetDC(0)
	ok := w32.BitBltCapture(dib.DC, 0, 0, vw, vh, screen, vx, vy)
	w32.ReleaseDC(0, screen)
	if !ok {
		return nil, &UnavailableError{Service: "Screen capture", Requirement: "an interactive, unlocked desktop"}
	}
	w32.GdiFlush()
	r, err := winshell.SelectRegion(ctx)
	if errors.Is(err, winshell.ErrCancelled) {
		return nil, ErrCancelled
	}
	if err != nil {
		return nil, err
	}
	crop := r.Sub(image.Pt(vx, vy)).Intersect(image.Rect(0, 0, vw, vh))
	if crop.Empty() {
		return nil, ErrCancelled
	}
	return bgraToNRGBA(dib.Pixels, vw, vh, dib.Stride, crop), nil
}
