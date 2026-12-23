//go:build darwin && !ios && (amd64 || arm64)

package darwin

import (
	"context"

	"recursiveai.org/go/oneplatform/internal/macmain"
)

// OnMain is [macmain.OnMain].
func OnMain(ctx context.Context, fn func()) error { return macmain.OnMain(ctx, fn) }
