# Power, location and network

## Sleep, lock, idle and battery

```go
package app

import (
	"context"

	"recursiveai.org/go/oneplatform/power"
)

// record keeps the machine awake until release is called, and saves before the
// machine sleeps.
func record(ctx context.Context, save func()) (release func() error, m *power.Monitor, err error) {
	m, err = power.Watch(ctx, func(e power.Event) {
		if e.Kind == power.Suspending {
			save()
		}
	})
	if err != nil {
		return nil, nil, err
	}
	release, err = m.Inhibit(ctx, power.Sleep, "Recording a meeting")
	return release, m, err
}
```

The handler runs on the monitor's goroutine. `SetIdleThreshold` turns on idle events (`ErrUnavailable` where idleness cannot be told), `IdleTime` says how long there has been no input (not on a Wayland session without a screen saver service), and `Capabilities` lists what this system reports. Linux asks logind, the screen saver service and UPower; Windows and macOS their own notifications; other systems report nothing. `power.Simulated` feeds events in tests.

## Location

```go
package app

import (
	"context"

	"recursiveai.org/go/oneplatform/location"
)

func whereAmI(ctx context.Context) (location.Position, error) {
	return location.Current(ctx, location.Options{DesktopID: "org.example.Maps"})
}
```

Linux uses GeoClue or the location portal, macOS Core Location (the bundle needs `NSLocationUsageDescription`; call it off the main goroutine). Windows and browsers answer `location.ErrUnavailable`.

## Network

```go
package app

import (
	"net/http"

	"recursiveai.org/go/oneplatform/network"
)

var client *http.Client = network.NewClient(network.Options{})
```

An ordinary `http.Client` with the same redirect rules on every system: never from https to http, no `Authorization` or `Cookie` to another host, no cookie jar. In a browser the page's `fetch` decides redirects. There is no API that reports whether the machine is online.
