package capture

import (
	"context"
	"errors"
	"fmt"
	"image"

	"recursiveai.org/go/oneplatform/internal/errs"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
	"recursiveai.org/go/oneplatform/internal/winshell"
)

// fromBGRX copies a crop of GDI's BGRX rows into an opaque image.
func fromBGRX(pix []byte, stride int, crop image.Rectangle) *Image {
	m := &Image{Width: crop.Dx(), Height: crop.Dy(), Pix: make([]byte, crop.Dx()*crop.Dy()*4)}
	for y := range m.Height {
		copy(m.Pix[y*m.Width*4:(y+1)*m.Width*4], pix[(crop.Min.Y+y)*stride+crop.Min.X*4:])
	}
	for i := 3; i < len(m.Pix); i += 4 {
		m.Pix[i] = 255
	}
	return m
}

func captureWindow(hwnd uintptr, client bool) (*Image, error) {
	w32.SetPerMonitorDPIAwareV2()
	wr, ok := w32.GetWindowRect(hwnd)
	if !ok || wr.W() <= 0 || wr.H() <= 0 {
		return nil, fmt.Errorf("capture: window %#x is not there", hwnd)
	}
	dib, err := w32.NewDIB(wr.W(), wr.H())
	if err != nil {
		return nil, err
	}
	defer dib.Close()
	const pwRenderFullContent = 2
	if !w32.PrintWindow(hwnd, dib.DC, pwRenderFullContent) {
		return nil, errors.New("capture: PrintWindow failed")
	}
	w32.GdiFlush()
	crop := image.Rect(0, 0, wr.W(), wr.H())
	if client {
		cr, _ := w32.GetClientRect(hwnd)
		o := w32.ClientToScreen(hwnd, w32.Point{})
		x, y := int(o.X-wr.Left), int(o.Y-wr.Top)
		crop = image.Rect(x, y, x+cr.W(), y+cr.H()).Intersect(crop)
	}
	return fromBGRX(dib.Pixels, dib.Stride, crop), nil
}

// virtualScreen is the rectangle of all displays together.
func virtualScreen() image.Rectangle {
	w32.SetPerMonitorDPIAwareV2()
	// SM_XVIRTUALSCREEN, SM_YVIRTUALSCREEN, SM_CXVIRTUALSCREEN, SM_CYVIRTUALSCREEN.
	x, y := int(w32.GetSystemMetrics(76)), int(w32.GetSystemMetrics(77))
	return image.Rect(x, y, x+int(w32.GetSystemMetrics(78)), y+int(w32.GetSystemMetrics(79)))
}

func captureRect(_ context.Context, r image.Rectangle) (*Image, error) {
	r = r.Intersect(virtualScreen())
	if r.Empty() {
		return nil, &UnavailableError{Service: serviceName, Requirement: "a rectangle on the desktop"}
	}
	dib, err := w32.NewDIB(r.Dx(), r.Dy())
	if err != nil {
		return nil, err
	}
	defer dib.Close()
	screen := w32.GetDC(0)
	ok := w32.BitBltCapture(dib.DC, 0, 0, r.Dx(), r.Dy(), screen, r.Min.X, r.Min.Y)
	w32.ReleaseDC(0, screen)
	if !ok {
		return nil, &UnavailableError{Service: serviceName, Requirement: "an interactive, unlocked desktop"}
	}
	w32.GdiFlush()
	return fromBGRX(dib.Pixels, dib.Stride, image.Rect(0, 0, r.Dx(), r.Dy())), nil
}

func captureRegion(ctx context.Context) (*Image, error) {
	vs := virtualScreen()
	desk, err := captureRect(ctx, vs)
	if err != nil {
		return nil, err
	}
	r, err := winshell.SelectRegion(ctx)
	if errors.Is(err, winshell.ErrCancelled) {
		return nil, errs.ErrCanceled
	}
	if err != nil {
		return nil, err
	}
	crop := r.Sub(vs.Min).Intersect(image.Rect(0, 0, desk.Width, desk.Height))
	if crop.Empty() {
		return nil, errs.ErrCanceled
	}
	return fromBGRX(desk.Pix, desk.Width*4, crop), nil
}
