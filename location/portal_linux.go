//go:build linux && !android

package location

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/portalreq"
)

const (
	locationPortal = "org.freedesktop.portal.Location"
	sessionPortal  = "org.freedesktop.portal.Session"

	// The portal's accuracy levels.
	portalCity  = uint32(2)
	portalExact = uint32(5)
)

// portalWatch asks the XDG location portal, which may first ask the person.
func portalWatch(ctx context.Context, o Options, handler func(Position, error)) (func(), error) {
	addr, err := dbus.SessionAddress()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	conn, err := dbus.Dial(ctx, addr)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	fail := func(err error) (func(), error) {
		conn.Close()
		return nil, refused(err)
	}
	if o.DesktopID != "" {
		conn.SetPortalApp(dbus.PortalApp{ID: o.DesktopID})
		conn.RegisterPortalApp(ctx)
	}
	// The session's path is known before any signal can carry it.
	token := portalreq.Token("oneplatform_location_" + strconv.FormatInt(time.Now().UnixNano(), 36) + "_")
	level := portalCity
	if o.HighAccuracy {
		level = portalExact
	}
	reply, err := conn.Call(ctx, dbus.NewMethodCall(portalreq.Dest, portalreq.Path, locationPortal, "CreateSession",
		map[string]dbus.Variant{"session_handle_token": {Sig: "s", Value: token}, "accuracy": {Sig: "u", Value: level}}))
	if err != nil {
		return fail(err)
	}
	var session dbus.ObjectPath
	if err := reply.Store(&session); err != nil {
		return fail(err)
	}
	fixes := make(chan map[string]dbus.Variant, 16)
	if _, err := conn.Subscribe(ctx, dbus.MatchRule{Path: portalreq.Path, Interface: locationPortal, Member: "LocationUpdated"}, func(m *dbus.Message) {
		var from dbus.ObjectPath
		var all map[string]dbus.Variant
		if m.Store(&from, &all) == nil && from == session {
			select {
			case fixes <- all:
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
		r, err := portalreq.Do(life, conn, locationPortal, "Start", []any{session, ""}, nil)
		switch {
		case life.Err() != nil:
			return
		case err != nil:
			handler(Position{}, refused(err))
			return
		case r.Code == 1:
			handler(Position{}, fmt.Errorf("%w: the location request was declined", ErrPermissionDenied))
			return
		case r.Code != 0:
			handler(Position{}, fmt.Errorf("%w: the portal ended the request (code %d)", ErrUnavailable, r.Code))
			return
		}
		for {
			select {
			case <-life.Done():
				return
			case all := <-fixes:
				pos, err := position(all)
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
			_, _ = conn.Call(ctx, dbus.NewMethodCall(portalreq.Dest, session, sessionPortal, "Close"))
			conn.Close()
		})
	}, nil
}
