//go:build !windows && !js && (!linux || android) && !(darwin && !ios && (amd64 || arm64))

package permission

import "context"

func check(context.Context, Kind) (Status, error) { return NotDetermined, ErrUnavailable }

func request(context.Context, Kind) (Status, error) { return NotDetermined, ErrUnavailable }
