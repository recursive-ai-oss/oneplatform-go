//go:build darwin && !ios && (amd64 || arm64)

package location

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"recursiveai.org/go/oneplatform/internal/darwin"
	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// CLAuthorizationStatus and CLError (CoreLocation headers).
const (
	statusNotDetermined = 0
	statusRestricted    = 1
	statusDenied        = 2

	codeLocationUnknown = 0 // transient: the system keeps trying
	codeDenied          = 1
)

type fix struct {
	p   Position
	err error
}

var (
	classOnce sync.Once
	classErr  error

	sinkMu sync.Mutex
	sinks  = map[ns.ID]chan fix{} // by delegate
)

// send hands a fix to a delegate's watcher, dropping the oldest one a slow
// handler has not taken.
func send(delegate ns.ID, f fix) {
	sinkMu.Lock()
	ch := sinks[delegate]
	sinkMu.Unlock()
	if ch == nil {
		return
	}
	for {
		select {
		case ch <- f:
			return
		default:
		}
		select {
		case <-ch:
		default:
		}
	}
}

func codeError(code int) error {
	switch code {
	case codeLocationUnknown:
		return nil
	case codeDenied:
		return ErrPermissionDenied
	}
	return fmt.Errorf("%w: Core Location error %d", ErrUnavailable, code)
}

// positionOf reads a CLLocation; false when it holds no valid place (a
// negative accuracy).
func positionOf(l ns.ID) (Position, bool) {
	accuracy := ns.Float(l, "horizontalAccuracy")
	if accuracy < 0 {
		return Position{}, false
	}
	c := ns.GetPoint(l, "coordinate") // two doubles: latitude, longitude
	p := Position{Latitude: c.X, Longitude: c.Y, Accuracy: accuracy}
	optional := func(v float64, valid bool) *float64 {
		if !valid {
			return nil
		}
		return &v
	}
	vertical := ns.Float(l, "verticalAccuracy")
	p.Altitude = optional(ns.Float(l, "altitude"), vertical > 0)
	p.AltitudeAccuracy = optional(vertical, vertical > 0)
	heading, speed := ns.Float(l, "course"), ns.Float(l, "speed")
	p.Heading = optional(heading, heading >= 0)
	p.Speed = optional(speed, speed >= 0)
	at := ns.Float(ns.Send(l, "timestamp"), "timeIntervalSince1970")
	p.Time = time.UnixMilli(int64(at * 1000))
	return p, true
}

func setup() error {
	classOnce.Do(func() {
		if classErr = ns.LoadFramework("CoreLocation"); classErr != nil {
			return
		}
		_, classErr = ns.NewClass("OnePlatformLocationDelegate", "NSObject", []string{"CLLocationManagerDelegate"}, []ns.Method{
			{Sel: "locationManager:didUpdateLocations:", Types: "v@:@@", Do: func(c *ns.Call) {
				last := ns.Send(c.Int(1), "lastObject")
				if last == 0 {
					return
				}
				if p, ok := positionOf(last); ok {
					send(c.Self, fix{p: p})
				}
			}},
			{Sel: "locationManager:didFailWithError:", Types: "v@:@@", Do: func(c *ns.Call) {
				if err := codeError(int(int64(ns.Send(c.Int(1), "code")))); err != nil {
					send(c.Self, fix{err: err})
				}
			}},
			{Sel: "locationManagerDidChangeAuthorization:", Types: "v@:@", Do: func(c *ns.Call) {
				if s := int(ns.Send(c.Int(0), "authorizationStatus") & 0xffffffff); s == statusDenied || s == statusRestricted {
					send(c.Self, fix{err: ErrPermissionDenied})
				}
			}},
		})
	})
	return classErr
}

// listen makes a delegate whose fixes reach handler, one call at a time, until
// done is called.
func listen(handler func(Position, error)) (delegate ns.ID, done func()) {
	delegate = ns.New("OnePlatformLocationDelegate")
	ch := make(chan fix, 4)
	stop, ended := make(chan struct{}), make(chan struct{})
	sinkMu.Lock()
	sinks[delegate] = ch
	sinkMu.Unlock()
	go func() {
		defer close(ended)
		for {
			select {
			case <-stop:
				return
			case f := <-ch:
				select {
				case <-stop:
					return
				default:
					handler(f.p, f.err)
				}
			}
		}
	}()
	var once sync.Once
	return delegate, func() {
		once.Do(func() {
			sinkMu.Lock()
			delete(sinks, delegate)
			sinkMu.Unlock()
			close(stop)
			<-ended
		})
	}
}

func watch(ctx context.Context, o Options, handler func(Position, error)) (func(), error) {
	if handler == nil {
		return nil, errors.New("location: a handler is required")
	}
	if err := setup(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	var (
		manager, delegate ns.ID
		done              func()
		failed            error
	)
	err := darwin.OnMain(ctx, func() {
		if !ns.Bool(ns.Class("CLLocationManager"), "locationServicesEnabled") {
			failed = fmt.Errorf("%w: Location Services are off", ErrUnavailable)
			return
		}
		manager = ns.New("CLLocationManager")
		if manager == 0 {
			failed = ErrUnavailable
			return
		}
		status := int(ns.Send(manager, "authorizationStatus") & 0xffffffff)
		if status == statusDenied || status == statusRestricted {
			ns.Release(manager)
			failed = ErrPermissionDenied
			return
		}
		delegate, done = listen(handler)
		ns.Send(manager, "setDelegate:", delegate)
		// kCLLocationAccuracyBest is -1; a hundred metres otherwise.
		accuracy := 100.0
		if o.HighAccuracy {
			accuracy = -1
		}
		ns.SendF(manager, "setDesiredAccuracy:", nil, accuracy)
		if status == statusNotDetermined {
			ns.Send(manager, "requestWhenInUseAuthorization")
		}
		ns.Send(manager, "startUpdatingLocation")
	})
	if err != nil {
		return nil, err
	}
	if failed != nil {
		return nil, failed
	}
	return func() {
		done()
		// The manager belongs to the main thread. With nothing turning its run
		// loop it delivers nothing either, so giving up then is harmless.
		limit, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = darwin.OnMain(limit, func() {
			ns.Send(manager, "stopUpdatingLocation")
			ns.Send(manager, "setDelegate:", 0)
			ns.Release(manager)
			ns.Release(delegate)
		})
	}, nil
}
