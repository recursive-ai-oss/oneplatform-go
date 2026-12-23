package capture

import (
	"context"
	"image"
)

// CaptureRect captures a rectangle of the desktop, which may span displays, in
// the coordinates of [Display.Bounds]: pixels on Windows, points on macOS
// (with the picture at the displays' pixel density). macOS needs the Screen
// Recording permission and macOS 15.2. Windows and macOS only; elsewhere the
// error is an [*UnavailableError].
func CaptureRect(ctx context.Context, r image.Rectangle) (*Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.Empty() {
		return nil, &UnavailableError{Service: serviceName, Requirement: "a rectangle with an area"}
	}
	return captureRect(ctx, r)
}

// WindowOption configures [CaptureWindow].
type WindowOption func(*windowConfig)

type windowConfig struct{ client bool }

// WithClientArea captures only the window's client area, without its frame.
// The default is false: the whole window.
func WithClientArea(client bool) WindowOption {
	return func(c *windowConfig) { c.client = client }
}

// CaptureWindow captures one window, named by its HWND, as the system composes
// it, even when other windows cover it. Windows only; elsewhere the error is
// an [*UnavailableError].
func CaptureWindow(ctx context.Context, hwnd uintptr, opts ...WindowOption) (*Image, error) {
	var cfg windowConfig
	for _, o := range opts {
		o(&cfg)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return captureWindow(hwnd, cfg.client)
}

// CaptureRegion lets the person drag a rectangle over a dimmed copy of the
// desktop and returns those pixels as they were before the overlay appeared.
// Escape, a right click or an empty rectangle is an error matching
// shell.ErrCanceled; ending ctx removes the overlay. Windows only; elsewhere
// the error is an [*UnavailableError] (on Linux, [Capture] with
// [WithInteractive] asks the portal).
func CaptureRegion(ctx context.Context) (*Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return captureRegion(ctx)
}
