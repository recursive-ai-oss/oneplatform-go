//go:build !linux && !windows && !(darwin && !ios && (amd64 || arm64))

package power

import "context"

func open(context.Context, *Monitor) (backend, error) { return nil, nil }
