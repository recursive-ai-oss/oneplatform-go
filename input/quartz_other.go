//go:build !(darwin && !ios && arm64)

package input

import "context"

func openQuartz(context.Context, config) (backend, error) {
	return nil, unavailableX("macOS, whose backend this system is not")
}
