//go:build !(darwin && !ios && (amd64 || arm64))

package capture

import "context"

func quartzDisplays(context.Context) ([]Display, error) {
	return nil, &UnavailableError{Service: serviceName, Requirement: "macOS, whose backend this system is not"}
}

func quartzCapture(context.Context, int) (*Image, error) {
	return nil, &UnavailableError{Service: serviceName, Requirement: "macOS, whose backend this system is not"}
}
