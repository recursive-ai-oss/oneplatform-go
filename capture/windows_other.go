//go:build !windows

package capture

import "context"

func winDisplays(context.Context) ([]Display, error) {
	return nil, &UnavailableError{Service: serviceName, Requirement: "Windows, whose backend this system is not"}
}

func winCapture(context.Context, int) (*Image, error) {
	return nil, &UnavailableError{Service: serviceName, Requirement: "Windows, whose backend this system is not"}
}
