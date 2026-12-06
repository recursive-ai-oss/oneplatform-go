package oneplatform

import (
	"context"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/a11y/atspi"
)

// Accessibility connects the window to the platform's accessibility service
// and serves provider's tree through it, so screen readers can read the
// window. The tree is built only when assistive technology is wanted, and the
// provider is called from goroutines of the bridge, not the window's.
//
// The returned bridge raises notifications ([a11y.Notifier.Notify]) and must
// be closed with [atspi.Bridge.Close] before or after the window. It returns an
// error wrapping [a11y.ErrUnavailable] when the session has no accessibility
// service, and [a11y.ErrUnsupported] on platforms without a provider yet.
//
// On Linux the service is AT-SPI2; the window's title names the frame and its
// position and size at the time of the call place the nodes on screen. Call
// [atspi.Bridge.SetGeometry] when the window moves or resizes, from the
// goroutine that handles the event.
func (w *Window) Accessibility(ctx context.Context, provider a11y.Provider, opts ...atspi.Option) (*atspi.Bridge, error) {
	return attachAccessibility(ctx, w, provider, opts)
}
