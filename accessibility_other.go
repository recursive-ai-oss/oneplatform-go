//go:build !linux && !windows && !(darwin && !ios && (amd64 || arm64))

package oneplatform

import (
	"context"

	"recursiveai.org/go/oneplatform/a11y"
)

func attachAccessibility(context.Context, *Window, a11y.Provider, a11y.Settings) (a11y.Bridge, error) {
	return nil, a11y.ErrUnsupported
}
