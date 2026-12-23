package permission

import "context"

// A page is asked by the browser when it uses a capability, so there is nothing
// to ask for beforehand.
func check(context.Context, Kind) (Status, error) { return Granted, nil }

func request(context.Context, Kind) (Status, error) { return Granted, nil }
