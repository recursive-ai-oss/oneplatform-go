//go:build darwin && !ios && (amd64 || arm64)

package capture

import (
	"context"
	"fmt"
	"image"

	"recursiveai.org/go/oneplatform/internal/macscreen"
)

// quartzDisplays lists the displays with bounds in desktop points.
func quartzDisplays(context.Context) ([]Display, error) {
	ds, err := macscreen.Displays()
	if err != nil {
		return nil, err
	}
	out := make([]Display, len(ds))
	for i, d := range ds {
		out[i] = Display{ID: i, Name: d.Name, Bounds: image.Rect(d.X, d.Y, d.X+d.Width, d.Y+d.Height), Scale: d.Scale, Primary: d.Primary}
	}
	return out, nil
}

func quartzCapture(ctx context.Context, display int) (*Image, error) {
	ds, err := quartzDisplays(ctx)
	if err != nil {
		return nil, err
	}
	if display < 0 || display >= len(ds) {
		return nil, fmt.Errorf("%w: %d", ErrNoSuchDisplay, display)
	}
	b := ds[display].Bounds
	w, h, pix, err := macscreen.Capture(ctx, b.Min.X, b.Min.Y, b.Dx(), b.Dy())
	if err != nil {
		return nil, err
	}
	return &Image{Width: w, Height: h, Pix: pix}, nil
}
