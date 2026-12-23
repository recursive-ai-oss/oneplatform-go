//go:build windows

package capture

import (
	"context"
	"fmt"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
	"recursiveai.org/go/oneplatform/placement"
)

func winDisplays(ctx context.Context) ([]Display, error) {
	w32.SetPerMonitorDPIAwareV2() // physical pixels; fails harmlessly when already set
	ms := w32.Monitors()
	if len(ms) == 0 {
		return nil, &UnavailableError{Service: serviceName, Requirement: "a desktop with a display"}
	}
	out := make([]Display, len(ms))
	for i, m := range ms {
		out[i] = Display{ID: i, Name: m.Name, Bounds: placement.Rect{X: int(m.Bounds.Left), Y: int(m.Bounds.Top), Width: m.Bounds.W(), Height: m.Bounds.H()},
			Scale: float64(m.DPI) / 96, Primary: m.Primary}
	}
	return out, nil
}

// winCapture copies the display's pixels from the screen with SRCCOPY|CAPTUREBLT,
// which includes layered windows
// (https://learn.microsoft.com/windows/win32/api/wingdi/nf-wingdi-bitblt, CAPTUREBLT).
func winCapture(ctx context.Context, display int) (*Image, error) {
	ds, err := winDisplays(ctx)
	if err != nil {
		return nil, err
	}
	if display < 0 || display >= len(ds) {
		return nil, fmt.Errorf("%w: %d", ErrNoSuchDisplay, display)
	}
	b := ds[display].Bounds
	w, h := b.Width, b.Height
	dib, err := w32.NewDIB(w, h)
	if err != nil {
		return nil, err
	}
	defer dib.Close()
	screen := w32.GetDC(0)
	defer w32.ReleaseDC(0, screen)
	if !w32.BitBltCapture(dib.DC, 0, 0, w, h, screen, b.X, b.Y) {
		return nil, &PermissionError{Permission: "Screen capture", Detail: "BitBlt from the screen failed: the desktop is locked or not interactive"}
	}
	w32.GdiFlush()
	pix := append([]byte(nil), dib.Pixels...)
	for i := 3; i < len(pix); i += 4 {
		pix[i] = 255
	}
	return &Image{Width: w, Height: h, Pix: pix}, nil
}
