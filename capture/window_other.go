//go:build !windows

package capture

import "context"

func captureWindow(uintptr, bool) (*Image, error) {
	return nil, &UnavailableError{Service: serviceName, Requirement: "Windows"}
}

func captureRegion(context.Context) (*Image, error) {
	return nil, &UnavailableError{Service: serviceName, Requirement: "Windows"}
}
