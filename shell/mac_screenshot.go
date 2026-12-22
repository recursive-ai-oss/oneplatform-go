//go:build darwin && !ios && (amd64 || arm64)

package shell

import (
	"context"
	"image"

	"recursiveai.org/go/oneplatform/internal/macscreen"
)

// ScreenshotRect returns the pixels of a rectangle of the desktop (points,
// origin at the top left of the primary display) at the display's pixel
// density. It needs the Screen Recording permission, which it does not ask
// for, and macOS 15.2; without them the error matches [ErrUnavailable]. The
// capture package takes whole displays.
func (d *MacDesktop) ScreenshotRect(ctx context.Context, r image.Rectangle) (*image.NRGBA, error) {
	if err := d.live(); err != nil {
		return nil, err
	}
	w, h, pix, err := macscreen.Capture(ctx, r.Min.X, r.Min.Y, r.Dx(), r.Dy())
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, macUnavailable("macOS screenshot", err.Error(), err)
	}
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i+3 < len(pix); i += 4 {
		out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = pix[i+2], pix[i+1], pix[i], 255
	}
	return out, nil
}
