//go:build !linux && !windows && !(darwin && !ios && (amd64 || arm64))

package oneplatform

import (
	"context"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/a11y/atspi"
)

func attachAccessibility(context.Context, *Window, a11y.Provider, []atspi.Option) (a11y.Bridge, error) {
	return nil, a11y.ErrUnsupported
}
