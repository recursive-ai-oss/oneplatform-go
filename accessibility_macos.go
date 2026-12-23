//go:build darwin && !ios && (amd64 || arm64)

package oneplatform

import (
	"context"

	"recursiveai.org/go/oneplatform/a11y"
)

// cocoaWindow is what a macOS window offers: its own NSAccessibility bridge.
type cocoaWindow interface {
	Accessibility(p a11y.Provider, onActive func()) (a11y.Bridge, error)
}

func attachAccessibility(_ context.Context, w *Window, p a11y.Provider, set a11y.Settings) (a11y.Bridge, error) {
	cw, ok := w.impl.(cocoaWindow)
	if !ok {
		return nil, a11y.ErrUnsupported
	}
	return cw.Accessibility(p, activation(set))
}
