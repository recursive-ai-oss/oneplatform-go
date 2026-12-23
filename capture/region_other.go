//go:build !windows && !(darwin && !ios && (amd64 || arm64))

package capture

import (
	"context"
	"image"
)

func captureRect(context.Context, image.Rectangle) (*Image, error) {
	return nil, &UnavailableError{Service: serviceName, Requirement: "Windows or macOS"}
}
