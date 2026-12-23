//go:build !(linux && !android) && !(darwin && !ios && (amd64 || arm64))

package location

import "context"

func watch(context.Context, Options, func(Position, error)) (func(), error) {
	return nil, ErrUnavailable
}
