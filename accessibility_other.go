//go:build !linux

package oneplatform

import (
	"context"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/a11y/atspi"
)

func attachAccessibility(context.Context, *Window, a11y.Provider, []atspi.Option) (*atspi.Bridge, error) {
	return nil, a11y.ErrUnsupported
}
