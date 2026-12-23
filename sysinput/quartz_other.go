//go:build !(darwin && !ios && (amd64 || arm64))

package sysinput

import "context"

func openQuartz(context.Context, config) (backend, error) {
	return nil, unavailableX("macOS, whose backend this system is not")
}
