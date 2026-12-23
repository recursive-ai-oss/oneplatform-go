//go:build darwin && !ios && (amd64 || arm64)

package capture

import (
	"context"
	"errors"
	"fmt"

	"recursiveai.org/go/oneplatform/internal/macscreen"
	"recursiveai.org/go/oneplatform/internal/sysdesk"
	"recursiveai.org/go/oneplatform/placement"
)

// quartzDisplays lists the displays with bounds in desktop points.
func quartzDisplays(context.Context) ([]Display, error) {
	ds, err := macscreen.Displays()
	if err != nil {
		return nil, public(err)
	}
	out := make([]Display, len(ds))
	for i, d := range ds {
		out[i] = Display{ID: i, Name: d.Name, Bounds: placement.Rect{X: d.X, Y: d.Y, Width: d.Width, Height: d.Height}, Scale: d.Scale, Primary: d.Primary}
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
	w, h, pix, err := macscreen.Capture(ctx, b.X, b.Y, b.Width, b.Height)
	if err != nil {
		return nil, public(err)
	}
	return &Image{Width: w, Height: h, Pix: pix}, nil
}

// public gives the errors of the capture service this package's types.
func public(err error) error {
	var missing *sysdesk.UnavailableError
	var refused *sysdesk.PermissionError
	switch {
	case errors.As(err, &refused):
		return &PermissionError{refused.Permission, refused.Detail}
	case errors.As(err, &missing):
		return &UnavailableError{Service: missing.Service, Requirement: missing.Requirement}
	}
	return err
}
