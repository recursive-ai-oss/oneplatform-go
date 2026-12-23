package oneplatform

import (
	"context"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/a11y/atspi"
)

func attachAccessibility(ctx context.Context, w *Window, p a11y.Provider, set a11y.Settings) (a11y.Bridge, error) {
	if set.Title == "" {
		set.Title = w.Title()
	}
	b, err := atspi.Attach(ctx, windowProvider{p, w}, atspi.With(func(s *a11y.Settings) { *s = set }))
	if err != nil {
		return nil, err
	}
	return b, nil
}

// windowProvider adds to a provider what the AT-SPI2 bridge needs of the
// window: its clipboard and whether it is the active one.
type windowProvider struct {
	a11y.Provider
	w *Window
}

// CopyToClipboard may be called from any goroutine.
func (p windowProvider) CopyToClipboard(text string, done func(bool)) {
	p.w.app.Post(func() { done(p.w.app.Clipboard().SetText(text) == nil) })
}

// PasteFromClipboard may be called from any goroutine.
func (p windowProvider) PasteFromClipboard(done func(string, bool)) {
	p.w.app.Post(func() {
		text, err := p.w.app.Clipboard().Text()
		done(text, err == nil)
	})
}

// WatchWindowActive is called on the app's goroutine.
func (p windowProvider) WatchWindowActive(f func(bool)) {
	p.w.activation = f
	f(p.w.Focused())
}
