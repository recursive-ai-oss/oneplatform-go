//go:build !windows && !(darwin && !ios && (amd64 || arm64))

package share

import "context"

func system(context.Context, Request) (Status, error) {
	return 0, &UnavailableError{Reason: "this system has no share interface"}
}
