package oneplatform

import (
	"context"

	"recursiveai.org/go/oneplatform/a11y"
)

// Accessibility connects the window to the platform's accessibility service
// and serves provider's tree through it, so screen readers can read the
// window. The tree is built only when assistive technology is wanted, and the
// provider is called from goroutines of the bridge, not the window's.
//
// The returned bridge raises notifications ([a11y.Notifier.Notify]) and must
// be closed with [a11y.Bridge.Close] before or after the window. It returns an
// error wrapping [a11y.ErrUnavailable] when the session has no accessibility
// service, and [a11y.ErrUnsupported] on platforms without a provider yet.
//
// On Linux the service is AT-SPI2. The window's position and size, which place
// the nodes on screen, follow the window by themselves.
//
// On Windows the service is UI Automation: the window answers WM_GETOBJECT
// with the provider's tree. Of the options it reads the title.
//
// On macOS the service is NSAccessibility: the window's content view stands for
// the root node and every other node is an element made when a client first
// reaches it, identified as "oneplatform-" and the node's ID. Call this on the
// main goroutine; the provider is called there too, while the application pumps
// events, and notifications are posted from there. A second call replaces the
// first bridge, closing the window closes it, and the options are ignored.
// Bounds are points from the top left of the window's content.
func (w *Window) Accessibility(ctx context.Context, provider a11y.Provider, opts ...a11y.Option) (a11y.Bridge, error) {
	b, err := attachAccessibility(ctx, w, provider, a11y.Apply(opts...))
	if err != nil {
		return nil, err
	}
	if p, ok := b.(placedBridge); ok {
		w.placed = p
		w.placeAccessibility()
	}
	return b, nil
}

// placedBridge is a bridge that has to be told where its window is.
type placedBridge interface {
	SetGeometry(x, y, width, height float64)
}

func (w *Window) placeAccessibility() {
	if w.placed == nil {
		return
	}
	x, y := w.Position()
	width, height := w.Size()
	w.placed.SetGeometry(float64(x), float64(y), float64(width), float64(height))
}

// activation adapts [a11y.Settings.OnActivation] for the bridges that only
// ever become active; nil when there is no handler.
func activation(set a11y.Settings) func() {
	if set.OnActivation == nil {
		return nil
	}
	return func() { set.OnActivation(true) }
}
