package oneplatform

import (
	"context"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/a11y/atspi"
)

func attachAccessibility(ctx context.Context, w *Window, p a11y.Provider, opts []atspi.Option) (*atspi.Bridge, error) {
	b, err := atspi.Attach(ctx, p, append([]atspi.Option{atspi.WithTitle(w.Title())}, opts...)...)
	if err != nil {
		return nil, err
	}
	x, y := w.Position()
	cw, ch := w.Size()
	b.SetGeometry(float64(x), float64(y), float64(cw), float64(ch))
	return b, nil
}
