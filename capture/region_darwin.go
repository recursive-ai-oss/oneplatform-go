//go:build darwin && !ios && (amd64 || arm64)

package capture

import (
	"context"
	"image"

	"recursiveai.org/go/oneplatform/internal/macscreen"
)

func captureRect(ctx context.Context, r image.Rectangle) (*Image, error) {
	w, h, pix, err := macscreen.Capture(ctx, r.Min.X, r.Min.Y, r.Dx(), r.Dy())
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, public(err)
	}
	return &Image{Width: w, Height: h, Pix: pix}, nil
}
