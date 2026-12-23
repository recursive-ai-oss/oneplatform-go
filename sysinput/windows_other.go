//go:build !windows

package sysinput

import "context"

func openWindows(context.Context, config) (backend, error) {
	return nil, unavailableX("Windows, whose backend this system is not")
}
