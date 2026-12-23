// Package location asks the system where the machine is. On Linux it is a
// client of GeoClue (org.freedesktop.GeoClue2) on the system bus, or of the
// XDG location portal inside a Flatpak or Snap sandbox and where GeoClue cannot
// be reached; on macOS of Core Location. Other systems answer [ErrUnavailable].
//
// On macOS the positions arrive on the main thread's run loop (App.Events or App.Wait), so
// call [Current] and [Watch] from another goroutine. The system asks the person
// the first time, and only for a bundle whose Info.plist says why
// (NSLocationUsageDescription).
//
//	p, err := location.Current(ctx, location.Options{DesktopID: "org.example.Maps"})
package location

import (
	"recursiveai.org/go/oneplatform/internal/errs"

	"context"
	"errors"
	"time"
)

var (
	// ErrUnavailable means there is no location service to ask.
	ErrUnavailable = errs.Unsupported("location: no location service")
	// ErrPermissionDenied means the system or the user refused the program.
	ErrPermissionDenied = errors.New("location: permission denied")
)

// DefaultTimeout bounds [Current] when [Options.Timeout] is zero.
const DefaultTimeout = 30 * time.Second

// Options says what is asked.
type Options struct {
	// DesktopID is the program's desktop file name without ".desktop"; the
	// service decides by it who may ask.
	DesktopID string
	// HighAccuracy asks for the most exact position the system has, at the
	// cost of power.
	HighAccuracy bool
	// Timeout bounds the wait for the first position of [Current]; 0 means
	// [DefaultTimeout].
	Timeout time.Duration
}

// Position is one fix. The optional values are nil where the system does not
// know them.
type Position struct {
	// Latitude and Longitude are in degrees; Accuracy is the radius in metres.
	Latitude, Longitude, Accuracy float64
	// Altitude and AltitudeAccuracy are metres, Heading degrees clockwise from
	// north and Speed metres per second.
	Altitude, AltitudeAccuracy, Heading, Speed *float64
	// Time is when the position was taken.
	Time time.Time
}

// Current returns one position. It fails with [context.DeadlineExceeded] when
// none arrives in time.
func Current(ctx context.Context, o Options) (Position, error) {
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	type fix struct {
		p   Position
		err error
	}
	ch := make(chan fix, 1)
	w, err := Watch(ctx, o, func(p Position, err error) {
		select {
		case ch <- fix{p, err}:
		default:
		}
	})
	if err != nil {
		return Position{}, err
	}
	defer w.Close()
	select {
	case f := <-ch:
		return f.p, f.err
	case <-ctx.Done():
		return Position{}, ctx.Err()
	}
}

// Watcher delivers positions until it is closed.
type Watcher struct{ stop func() }

// Close stops watching. After it returns the handler is not called again. It
// must not be called from the handler.
func (w *Watcher) Close() error {
	w.stop()
	return nil
}

// Watch calls handler, on a goroutine of the watcher and one call at a time,
// with each new position. A refusal that comes after the start arrives as an
// error. ctx bounds the setup only.
func Watch(ctx context.Context, o Options, handler func(Position, error)) (*Watcher, error) {
	stop, err := watch(ctx, o, handler)
	if err != nil {
		return nil, err
	}
	return &Watcher{stop}, nil
}
