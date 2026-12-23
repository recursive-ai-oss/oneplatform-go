//go:build linux && !android

package location

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"sync"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
)

const (
	service    = "org.freedesktop.GeoClue2"
	manager    = dbus.ObjectPath("/org/freedesktop/GeoClue2/Manager")
	clientIf   = "org.freedesktop.GeoClue2.Client"
	locationIf = "org.freedesktop.GeoClue2.Location"
	props      = "org.freedesktop.DBus.Properties"

	// GClueAccuracyLevel.
	accuracyCity  = uint32(4)
	accuracyExact = uint32(8)
)

func refused(err error) error {
	var de *dbus.Error
	if errors.As(err, &de) && de.Name == "org.freedesktop.DBus.Error.AccessDenied" {
		return fmt.Errorf("%w: %w", ErrPermissionDenied, err)
	}
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}

// sandboxed reports a Flatpak or Snap sandbox, whose way to a position is the
// desktop portal: the system bus is out of reach there.
func sandboxed() bool {
	_, err := os.Stat("/.flatpak-info")
	return err == nil || os.Getenv("SNAP") != ""
}

// watch asks GeoClue, or the location portal in a sandbox, and the other one
// when the first cannot be reached. A refusal is final.
func watch(ctx context.Context, o Options, handler func(Position, error)) (func(), error) {
	type source struct {
		name string
		open func(context.Context, Options, func(Position, error)) (func(), error)
	}
	sources := []source{{"GeoClue (org.freedesktop.GeoClue2 on the system bus)", geoclueWatch},
		{"the location portal (org.freedesktop.portal.Location on the session bus)", portalWatch}}
	if sandboxed() {
		sources[0], sources[1] = sources[1], sources[0]
	}
	var missing []string
	for _, s := range sources {
		stop, err := s.open(ctx, o, handler)
		if err == nil || !errors.Is(err, ErrUnavailable) || ctx.Err() != nil {
			return stop, err
		}
		missing = append(missing, s.name+": "+strings.TrimPrefix(err.Error(), ErrUnavailable.Error()+": "))
	}
	return nil, fmt.Errorf("%w: neither %s", ErrUnavailable, strings.Join(missing, "; nor "))
}

func geoclueWatch(ctx context.Context, o Options, handler func(Position, error)) (func(), error) {
	conn, err := dbus.DialSystem(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	fail := func(err error) (func(), error) {
		conn.Close()
		return nil, refused(err)
	}
	reply, err := conn.Object(service, manager).Call(ctx, service+".Manager.GetClient")
	if err != nil {
		return fail(err)
	}
	var path dbus.ObjectPath
	if err := reply.Store(&path); err != nil {
		return fail(err)
	}
	client := conn.Object(service, path)
	level := accuracyCity
	if o.HighAccuracy {
		level = accuracyExact
	}
	for name, v := range map[string]dbus.Variant{"DesktopId": {Sig: "s", Value: o.DesktopID}, "RequestedAccuracyLevel": {Sig: "u", Value: level}} {
		if _, err := client.Call(ctx, props+".Set", clientIf, name, v); err != nil {
			return fail(err)
		}
	}
	// The signal handler runs on the reading goroutine, which must stay free
	// for the replies of the calls that read a location.
	paths := make(chan dbus.ObjectPath, 16)
	if _, err := conn.Subscribe(ctx, dbus.MatchRule{Sender: service, Path: path, Interface: clientIf, Member: "LocationUpdated"}, func(m *dbus.Message) {
		var from, to dbus.ObjectPath
		if m.Store(&from, &to) == nil {
			select {
			case paths <- to:
			default:
			}
		}
	}); err != nil {
		return fail(err)
	}
	life, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := client.Call(life, clientIf+".Start"); err != nil {
			if life.Err() == nil {
				handler(Position{}, refused(err))
			}
			return
		}
		for {
			select {
			case <-life.Done():
				return
			case p := <-paths:
				pos, err := read(life, conn, p)
				if life.Err() == nil {
					handler(pos, err)
				}
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			wg.Wait()
			ctx, done := context.WithTimeout(context.Background(), 2*time.Second)
			defer done()
			_, _ = client.Call(ctx, clientIf+".Stop")
			conn.Close()
		})
	}, nil
}

func read(ctx context.Context, conn *dbus.Conn, path dbus.ObjectPath) (Position, error) {
	reply, err := conn.Object(service, path).Call(ctx, props+".GetAll", locationIf)
	if err != nil {
		return Position{}, refused(err)
	}
	var all map[string]dbus.Variant
	if err := reply.Store(&all); err != nil {
		return Position{}, refused(err)
	}
	return position(all)
}

// position reads a Location object's properties. Unknown altitude is the most
// negative double and unknown speed and heading are -1.
func position(all map[string]dbus.Variant) (Position, error) {
	num := func(name string) (float64, bool) {
		f, ok := all[name].Value.(float64)
		return f, ok && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	lat, ok1 := num("Latitude")
	lon, ok2 := num("Longitude")
	acc, ok3 := num("Accuracy")
	if !ok1 || !ok2 || !ok3 || math.Abs(lat) > 90 || math.Abs(lon) > 180 || acc < 0 {
		return Position{}, fmt.Errorf("%w: the service sent no usable position", ErrUnavailable)
	}
	p := Position{Latitude: lat, Longitude: lon, Accuracy: acc, Time: time.Now()}
	if v, ok := num("Altitude"); ok && v > -math.MaxFloat64 {
		p.Altitude = &v
	}
	if v, ok := num("Speed"); ok && v >= 0 {
		p.Speed = &v
	}
	if v, ok := num("Heading"); ok && v >= 0 {
		p.Heading = &v
	}
	if ts, ok := all["Timestamp"].Value.(dbus.Struct); ok && len(ts) == 2 {
		s, a := ts[0].(uint64)
		us, b := ts[1].(uint64)
		if a && b && s < 1<<40 && us < 1e6 {
			p.Time = time.Unix(int64(s), int64(us)*1000)
		}
	}
	return p, nil
}
